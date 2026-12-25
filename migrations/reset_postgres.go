package migrations

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/internal/sqlscan"
)

// dropPostgresSchema drops the schema the connection creates tables in, the one
// the migrations run in, and recreates it empty with the owner and grants it
// had. It also drops the schemas that the applied migrations of files created.
// Other schemas may hold another app's data and are left alone (issue #702). It
// is one transaction: an error leaves everything as it was.
func dropPostgresSchema(db *gorm.DB, cfg config.DatabaseConfig, files []MigrationFile, stdout, stderr io.Writer) error {
	schema, err := ledgerSchema(db, config.DatabaseDriverPostgres)
	if err != nil {
		return err
	}
	if err := checkAtlasFinds(cfg, schema); err != nil {
		return err
	}
	created, conditional, err := createdSchemas(db, schema, files)
	if err != nil {
		return err
	}

	var notes []string
	err = db.Transaction(func(tx *gorm.DB) error {
		exec := func(stmt string) error {
			if err := tx.Exec(stmt).Error; err != nil {
				return fmt.Errorf("migrations: postgres schema wipe (%s): %w", stmt, err)
			}
			return nil
		}
		for _, name := range created {
			if err := exec("DROP SCHEMA IF EXISTS " + quoteIdent(name) + " CASCADE"); err != nil {
				return err
			}
		}
		if schema == "public" {
			// Where Atlas kept its revisions before Gombit put them next to its own.
			if err := exec("DROP SCHEMA IF EXISTS " + atlasRevisionsTable + " CASCADE"); err != nil {
				return err
			}
		}
		notes, err = recreateSchema(tx, schema, exec)
		return err
	})
	if err != nil {
		return err
	}
	for _, note := range notes {
		_, _ = fmt.Fprintln(stderr, "migrations: warning: "+note)
	}
	for _, name := range conditional {
		_, _ = fmt.Fprintf(stderr, "migrations: warning: kept schema %s: a migration creates it only if it does not exist, so it may hold data that is not this app's. If the migrations fail because its tables exist, drop it yourself and reset again.\n", name)
	}
	_, _ = fmt.Fprintf(stdout, "Reset schema %s.\n", schema)
	for _, name := range created {
		_, _ = fmt.Fprintf(stdout, "Dropped schema %s, which a migration creates.\n", name)
	}
	return nil
}

// checkAtlasFinds returns an error if the search_path of the DSN is not just
// schema. PostgreSQL takes a list and goes on to the next name when one does not
// exist, so schema may not be the one that was meant. Atlas takes the value as
// the name of one schema, and would only say so once the data is gone.
func checkAtlasFinds(cfg config.DatabaseConfig, schema string) error {
	atlasURL, err := AtlasURL(cfg)
	if err != nil {
		return err
	}
	u, err := url.Parse(atlasURL)
	if err != nil {
		return errPostgresDSN
	}
	if path := u.Query().Get("search_path"); path != "" && path != schema {
		return fmt.Errorf("migrations: the search_path of the DSN is %q, which PostgreSQL resolves to schema %s and Atlas takes as the name of one schema: set it to the schema of the app, a single name that needs no quotes; nothing was dropped", path, schema)
	}
	return nil
}

// recreateSchema drops schema and creates it again with the same owner and
// grants. CREATE SCHEMA alone would give it to the current role and let only that
// one use it. It returns what it could not restore.
func recreateSchema(tx *gorm.DB, schema string, exec func(string) error) (notes []string, err error) {
	var owner struct {
		Name    string
		Current bool
	}
	if err := tx.Raw(`
SELECT r.rolname AS name, r.rolname = current_user AS current
FROM pg_namespace n JOIN pg_roles r ON r.oid = n.nspowner
WHERE n.nspname = ?`, schema).Scan(&owner).Error; err != nil {
		return nil, fmt.Errorf("migrations: read the owner of schema %s: %w", schema, err)
	}
	var grants []struct {
		Grantee   string // empty for PUBLIC
		Privilege string
		Grantable bool
		Owner     bool // whether Grantee is the owner
	}
	if err := tx.Raw(`
SELECT COALESCE(r.rolname, '') AS grantee, a.privilege_type AS privilege, a.is_grantable AS grantable,
	a.grantee = n.nspowner AS owner
FROM pg_namespace n
CROSS JOIN LATERAL aclexplode(COALESCE(n.nspacl, acldefault('n', n.nspowner))) a
LEFT JOIN pg_roles r ON r.oid = a.grantee
WHERE n.nspname = ?
ORDER BY 1, 2`, schema).Scan(&grants).Error; err != nil {
		return nil, fmt.Errorf("migrations: read the grants of schema %s: %w", schema, err)
	}

	name := quoteIdent(schema)
	if err := exec("DROP SCHEMA " + name + " CASCADE"); err != nil {
		return nil, err
	}
	if err := exec("CREATE SCHEMA " + name); err != nil {
		return nil, err
	}
	// The owner comes before the grants: one to the current role, while it owns
	// the schema, would go to the new owner with the rest of what it has.
	restored := owner.Current
	if !restored {
		// A role may drop a schema it could not give away: keep it then, as the
		// tables in it will be its own too.
		stmt := "ALTER SCHEMA " + name + " OWNER TO " + quoteIdent(owner.Name)
		if err := tx.Transaction(func(sp *gorm.DB) error { return sp.Exec(stmt).Error }); err != nil {
			notes = append(notes, fmt.Sprintf("schema %s now belongs to the role of the connection and not to %s, which can still use it: %v", schema, owner.Name, err))
		} else {
			restored = true
		}
	}
	for _, g := range grants {
		if g.Owner && restored {
			continue // CREATE SCHEMA gave it these
		}
		stmt := "GRANT " + g.Privilege + " ON SCHEMA " + name + " TO "
		if g.Grantee == "" {
			stmt += "PUBLIC"
		} else {
			stmt += quoteIdent(g.Grantee)
		}
		if g.Grantable {
			stmt += " WITH GRANT OPTION"
		}
		if err := exec(stmt); err != nil {
			return nil, err
		}
	}
	return notes, nil
}

// createdSchemas returns the schemas the migrations of files that ran in schema
// created, and which exist only because of them: a plain CREATE SCHEMA fails on
// one that is there. A CREATE SCHEMA IF NOT EXISTS says nothing about who made
// it, so those that exist are returned apart.
func createdSchemas(db *gorm.DB, schema string, files []MigrationFile) (created, conditional []string, err error) {
	ledger := quoteIdent(schema) + "." + revisionsTable
	var migrated bool
	if err := db.Raw("SELECT to_regclass(?) IS NOT NULL", ledger).Scan(&migrated).Error; err != nil {
		return nil, nil, fmt.Errorf("migrations: look for %s: %w", ledger, err)
	}
	if !migrated {
		return nil, nil, nil
	}
	var applied []string
	if err := db.Raw("SELECT version FROM " + ledger).Scan(&applied).Error; err != nil {
		return nil, nil, fmt.Errorf("migrations: list revisions: %w", err)
	}
	var sqls []string
	for _, file := range files {
		if !slices.Contains(applied, file.Version) {
			continue
		}
		sql, err := os.ReadFile(file.UpPath)
		if err != nil {
			return nil, nil, fmt.Errorf("migrations: read %s: %w", file.UpPath, err)
		}
		sqls = append(sqls, string(sql))
	}
	for name, sure := range schemasLeftBy(sqls) {
		if name == schema {
			continue
		}
		if sure {
			created = append(created, name)
			continue
		}
		var exists bool
		if err := db.Raw("SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = ?)", name).Scan(&exists).Error; err != nil {
			return nil, nil, fmt.Errorf("migrations: look for schema %s: %w", name, err)
		}
		if exists {
			conditional = append(conditional, name)
		}
	}
	slices.Sort(created)
	slices.Sort(conditional)
	return created, conditional, nil
}

const (
	pgIdent    = `("(?:[^"]|"")+"|[\pL_][\pL\pN_$]*)`
	pgIfExists = `(?:IF\s+EXISTS\s+)?`
)

var (
	createSchemaRE = regexp.MustCompile(`(?is)^CREATE\s+SCHEMA\s+(IF\s+NOT\s+EXISTS\s+)?` + pgIdent + `(?:\s+` + pgIdent + `)?`)
	dropSchemaRE   = regexp.MustCompile(`(?is)^DROP\s+SCHEMA\s+` + pgIfExists + `(.+?)(?:\s+(?:CASCADE|RESTRICT))?$`)
	renameSchemaRE = regexp.MustCompile(`(?is)^ALTER\s+SCHEMA\s+` + pgIdent + `\s+RENAME\s+TO\s+` + pgIdent)
)

// schemasLeftBy returns the schemas that migrations create and do not drop
// again. The value is false for one created with IF NOT EXISTS.
func schemasLeftBy(migrations []string) map[string]bool {
	left := map[string]bool{}
	for _, sql := range migrations {
		for _, stmt := range sqlscan.Statements(sqlscan.Postgres, sql) {
			if m := createSchemaRE.FindStringSubmatch(stmt); m != nil {
				name := m[2]
				if strings.EqualFold(name, "AUTHORIZATION") {
					// Without a name, the schema has the role's. A role such as
					// CURRENT_USER does not say which.
					name = m[3]
					if name == "" || strings.HasPrefix(strings.ToUpper(name), "CURRENT_") || strings.EqualFold(name, "SESSION_USER") {
						continue
					}
				}
				if _, known := left[foldIdent(name)]; !known {
					left[foldIdent(name)] = m[1] == ""
				}
			} else if m := dropSchemaRE.FindStringSubmatch(stmt); m != nil {
				for _, name := range sqlscan.Actions(sqlscan.Postgres, m[1]) {
					delete(left, foldIdent(name))
				}
			} else if m := renameSchemaRE.FindStringSubmatch(stmt); m != nil {
				if sure, known := left[foldIdent(m[1])]; known {
					delete(left, foldIdent(m[1]))
					left[foldIdent(m[2])] = sure
				}
			}
		}
	}
	return left
}

// foldIdent is the name an identifier in SQL stands for in PostgreSQL.
func foldIdent(ident string) string {
	if quoted, ok := strings.CutPrefix(ident, `"`); ok {
		return strings.ReplaceAll(strings.TrimSuffix(quoted, `"`), `""`, `"`)
	}
	return strings.ToLower(ident)
}
