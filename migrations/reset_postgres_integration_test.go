//go:build integration

package migrations

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
)

// resetFixture is a PostgreSQL database with only what a test puts in it, and an
// app whose DSN has searchPath (none when empty).
type resetFixture struct {
	t              *testing.T
	admin          *database.DB
	dir            string
	opts           ResetOptions
	stdout, stderr bytes.Buffer
}

func newResetFixture(t *testing.T, searchPath string, schemas ...string) *resetFixture {
	t.Helper()
	if *postgresDSN == "" {
		t.Skip("set -migrations.postgres-dsn to run Postgres migration integration tests")
	}
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: *postgresDSN}
	admin, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	base := cfg // without the search_path cfg gets below
	f := &resetFixture{t: t, admin: admin, dir: t.TempDir()}
	clean := func() {
		cleanupDriverDB(t, base)
		for _, schema := range append(schemas, "audit", "shared", "unrelated") {
			f.exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE")
		}
	}
	clean()
	t.Cleanup(func() { clean(); _ = admin.Close() })
	for _, schema := range schemas {
		f.exec("CREATE SCHEMA " + schema)
	}
	if searchPath != "" {
		sep := "?"
		if strings.Contains(cfg.DSN, "?") {
			sep = "&"
		}
		cfg.DSN += sep + "search_path=" + searchPath
	}
	f.opts = ResetOptions{ApplyOptions: ApplyOptions{
		WorkDir: f.dir, Database: cfg, Stdout: &f.stdout, Stderr: &f.stderr, runner: &sqlApplyRunner{t: t, cfg: cfg},
		now: func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) },
	}}
	return f
}

func (f *resetFixture) exec(stmt string) {
	f.t.Helper()
	if err := f.admin.Exec(stmt).Error; err != nil {
		f.t.Fatalf("%s: %v", stmt, err)
	}
}

func (f *resetFixture) migration(name, sql string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.dir, "database", "migrations", name), sql)
}

func (f *resetFixture) reset() {
	f.t.Helper()
	f.stdout.Reset()
	f.stderr.Reset()
	if err := Reset(context.Background(), f.opts); err != nil {
		f.t.Fatalf("Reset() = %v", err)
	}
}

func (f *resetFixture) want(table string, exists bool) {
	f.t.Helper()
	if got := f.admin.Migrator().HasTable(table); got != exists {
		f.t.Errorf("table %s exists = %v, want %v", table, got, exists)
	}
}

func (f *resetFixture) text(query string) string {
	f.t.Helper()
	var out string
	if err := f.admin.Raw(query).Scan(&out).Error; err != nil {
		f.t.Fatal(err)
	}
	return out
}

// TestResetPostgresCurrentSchema is issue #702: with a search_path, reset drops
// the schema of the app and nothing of the others. The Atlas table that an
// earlier Gombit left in public (#482) does not stop the migrations.
func TestResetPostgresCurrentSchema(t *testing.T) {
	f := newResetFixture(t, "tenant1", "tenant1", "unrelated", "atlas_schema_revisions")
	f.exec("CREATE TABLE public.billing_invoices (id int PRIMARY KEY)")
	f.exec("INSERT INTO public.billing_invoices VALUES (1)")
	f.exec("CREATE TABLE public.atlas_schema_revisions (version varchar PRIMARY KEY)")
	f.exec("INSERT INTO public.atlas_schema_revisions VALUES ('20260101000000')")
	f.exec("CREATE TABLE unrelated.kept (id int)")
	f.exec("CREATE TABLE atlas_schema_revisions.atlas_schema_revisions (version varchar)")
	f.exec("CREATE TABLE tenant1.stale (id int)")
	f.migration("20260101000000_init.sql", "CREATE TABLE widgets (id bigserial PRIMARY KEY);")

	for range 2 {
		f.reset()
		f.want("tenant1.widgets", true)
		f.want("tenant1.framework_migrations", true)
		f.want("tenant1.stale", false)
		f.want("public.widgets", false)
		f.want("unrelated.kept", true)
		f.want("atlas_schema_revisions.atlas_schema_revisions", true)
		if n := f.text("SELECT count(*)::text FROM public.billing_invoices"); n != "1" {
			t.Errorf("public.billing_invoices has %s rows, want its 1", n)
		}
	}
	if !strings.Contains(f.stdout.String(), "Reset schema tenant1.") {
		t.Errorf("stdout = %q, want the schema named", f.stdout.String())
	}
}

// TestResetPostgresCreatedSchemas: a schema that an applied migration created
// goes too, so the migration runs again. One that no applied migration certainly
// created stays, with a warning if a migration may have.
func TestResetPostgresCreatedSchemas(t *testing.T) {
	f := newResetFixture(t, "", "unrelated")
	f.exec("CREATE TABLE unrelated.kept (id int)")
	f.migration("20260101000000_init.sql", `CREATE SCHEMA audit;
CREATE TABLE audit.log (id bigserial PRIMARY KEY);
CREATE SCHEMA IF NOT EXISTS shared;
CREATE TABLE IF NOT EXISTS shared.settings (id bigserial PRIMARY KEY);`)
	if err := Migrate(context.Background(), f.opts.ApplyOptions); err != nil {
		t.Fatal(err)
	}
	f.exec("INSERT INTO audit.log DEFAULT VALUES")
	f.exec("INSERT INTO shared.settings DEFAULT VALUES")

	f.reset()
	if n := f.text("SELECT count(*)::text FROM audit.log"); n != "0" {
		t.Errorf("audit.log has %s rows after a reset, want 0", n)
	}
	if n := f.text("SELECT count(*)::text FROM shared.settings"); n != "1" {
		t.Errorf("shared.settings has %s rows, want its 1", n)
	}
	f.want("unrelated.kept", true)
	if out := f.stderr.String(); !strings.Contains(out, "kept schema shared") || strings.Contains(out, "unrelated") {
		t.Errorf("stderr = %q, want a warning about shared only", out)
	}
	if out := f.stdout.String(); !strings.Contains(out, "Dropped schema audit") {
		t.Errorf("stdout = %q, want audit named", out)
	}

	// Not applied: the schema there now is somebody else's.
	f.exec("DROP SCHEMA audit CASCADE")
	f.exec("DELETE FROM framework_migrations")
	f.exec("CREATE SCHEMA audit")
	f.exec("CREATE TABLE audit.foreign_data (id int)")
	if err := DropSchema(context.Background(), f.opts.ApplyOptions); err != nil {
		t.Fatal(err)
	}
	f.want("audit.foreign_data", true)
}

// TestResetPostgresKeepsOwnerAndGrants: the schema comes back as it was, and not
// with CREATE for everybody, which PostgreSQL 15 stopped granting.
func TestResetPostgresKeepsOwnerAndGrants(t *testing.T) {
	f := newResetFixture(t, "tenant1", "tenant1")
	dropRoles := func() {
		for _, role := range []string{"gombit_702_owner", `"gombit 702 reader"`} {
			if f.text("SELECT count(*)::text FROM pg_roles WHERE rolname = '"+strings.Trim(role, `"`)+"'") == "1" {
				f.exec("DROP OWNED BY " + role + " CASCADE")
				f.exec("DROP ROLE " + role)
			}
		}
	}
	dropRoles()
	t.Cleanup(dropRoles)
	f.exec("CREATE ROLE gombit_702_owner")
	f.exec(`CREATE ROLE "gombit 702 reader"`)
	f.exec("ALTER SCHEMA tenant1 OWNER TO gombit_702_owner")
	f.exec(`GRANT USAGE ON SCHEMA tenant1 TO "gombit 702 reader" WITH GRANT OPTION`)
	f.exec("GRANT USAGE ON SCHEMA tenant1 TO PUBLIC")
	const state = "SELECT nspowner::regrole::text || (SELECT string_agg(a::text, ' ' ORDER BY a::text) FROM unnest(nspacl) a) FROM pg_namespace WHERE nspname = 'tenant1'"
	before := f.text(state)
	f.migration("20260101000000_init.sql", "CREATE TABLE widgets (id bigserial PRIMARY KEY);")
	f.opts.Stdout = io.Discard
	f.reset()
	if after := f.text(state); after != before {
		t.Errorf("owner and grants = %s, want %s", after, before)
	}
	if f.stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", f.stderr.String())
	}
}

// TestResetPostgresOwnerThroughAMember: the role of the connection keeps its own
// grant when the schema belongs to a role it is a member of, and the owner keeps
// its access when the schema cannot be given back to it.
func TestResetPostgresOwnerThroughAMember(t *testing.T) {
	const state = "SELECT nspowner::regrole::text || ' ' || (SELECT string_agg(a::text, ' ' ORDER BY a::text) FROM unnest(nspacl) a) FROM pg_namespace WHERE nspname = 'tenant1'"
	for name, tc := range map[string]struct {
		membership, want string
		notes            int
	}{
		"may give it back": {"", "gombit_702_owner gombit_702_app=UC/gombit_702_owner gombit_702_owner=UC/gombit_702_owner", 0},
		"may not":          {" WITH INHERIT TRUE, SET FALSE", "gombit_702_app gombit_702_app=UC/gombit_702_app gombit_702_owner=UC/gombit_702_app", 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture(t, "", "tenant1")
			if tc.membership != "" && f.text("SELECT (current_setting('server_version_num')::int >= 160000)::text") != "true" {
				t.Skip("a member that may not set the role needs PostgreSQL 16")
			}
			dropRoles := func() {
				for _, role := range []string{"gombit_702_app", "gombit_702_owner"} {
					if f.text("SELECT count(*)::text FROM pg_roles WHERE rolname = '"+role+"'") == "1" {
						f.exec("DROP OWNED BY " + role + " CASCADE")
						f.exec("DROP ROLE " + role)
					}
				}
			}
			dropRoles()
			t.Cleanup(dropRoles)
			f.exec("CREATE ROLE gombit_702_owner")
			f.exec("CREATE ROLE gombit_702_app")
			f.exec("GRANT gombit_702_owner TO gombit_702_app" + tc.membership)
			f.exec("GRANT CREATE ON DATABASE " + quoteIdent(f.text("SELECT current_database()")) + " TO gombit_702_app")
			f.exec("ALTER SCHEMA tenant1 OWNER TO gombit_702_owner")
			f.exec("GRANT ALL ON SCHEMA tenant1 TO gombit_702_app")

			var notes []string
			err := f.admin.Transaction(func(tx *gorm.DB) (err error) {
				exec := func(stmt string) error { return tx.Exec(stmt).Error }
				if err := exec("SET LOCAL ROLE gombit_702_app"); err != nil {
					return err
				}
				notes, err = recreateSchema(tx, "tenant1", exec)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := f.text(state); got != tc.want {
				t.Errorf("owner and grants = %s, want %s", got, tc.want)
			}
			if len(notes) != tc.notes {
				t.Errorf("notes = %q, want %d", notes, tc.notes)
			}
		})
	}
}

// TestResetPostgresRefusesASearchPathAtlasDoesNotFind: PostgreSQL picks a schema
// from these, but Atlas would not find it after the drop.
func TestResetPostgresRefusesASearchPathAtlasDoesNotFind(t *testing.T) {
	for _, path := range []string{"missing,public", "tenant1,public", "%22Tenant2%22", "TENANT1"} {
		t.Run(path, func(t *testing.T) {
			f := newResetFixture(t, path, "tenant1", `"Tenant2"`)
			for _, schema := range []string{"public", "tenant1", `"Tenant2"`} {
				f.exec("CREATE TABLE " + schema + ".kept (id int)")
			}
			f.migration("20260101000000_init.sql", "CREATE TABLE widgets (id bigserial PRIMARY KEY);")
			err := Reset(context.Background(), f.opts)
			if err == nil || !strings.Contains(err.Error(), "nothing was dropped") {
				t.Errorf("Reset() = %v, want it refused", err)
			}
			if n := f.text("SELECT count(*)::text FROM pg_tables WHERE tablename = 'kept'"); n != "3" {
				t.Errorf("%s of the 3 tables are left", n)
			}
		})
	}
}

// TestResetPostgresWithoutASchema: nothing is dropped when the search_path names
// a schema that does not exist.
func TestResetPostgresWithoutASchema(t *testing.T) {
	f := newResetFixture(t, "missing_tenant")
	f.exec("CREATE TABLE public.kept (id int)")
	f.migration("20260101000000_init.sql", "CREATE TABLE widgets (id bigserial PRIMARY KEY);")
	err := Reset(context.Background(), f.opts)
	if err == nil || !strings.Contains(err.Error(), "no schema to work in") {
		t.Errorf("Reset() = %v, want an error about the missing schema", err)
	}
	f.want("public.kept", true)
}

// TestDropSchemaPostgresWithoutAMigrationDir: a test helper of an app may call
// it with a DSN only.
func TestDropSchemaPostgresWithoutAMigrationDir(t *testing.T) {
	f := newResetFixture(t, "")
	f.exec("CREATE TABLE public.stale (id int)")
	if err := DropSchema(context.Background(), f.opts.ApplyOptions); err != nil {
		t.Fatalf("DropSchema() = %v", err)
	}
	f.want("public.stale", false)
}
