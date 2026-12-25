package migrations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
)

// ResetOptions configures gombit db reset (drop + migrate + seed).
type ResetOptions struct {
	ApplyOptions
	SeedDir     string
	Force       bool
	Environment config.Environment
}

// DropSchema removes all user tables and views from the configured database.
//
// Driver wipe strategy:
//   - SQLite: DROP every non-sqlite_* table/view from sqlite_master
//   - Postgres: DROP SCHEMA CASCADE and CREATE SCHEMA of the connection's
//     current schema (public, unless a search_path says otherwise), keeping its
//     owner and grants; DROP SCHEMA CASCADE of the schemas that the applied
//     migrations in opts.MigrationDir created
//   - MySQL: disable FK checks, DROP every base table and view, re-enable checks
//
// The SQLite database file is not deleted so in-memory and shared-cache DSNs work.
func DropSchema(ctx context.Context, opts ApplyOptions) error {
	if ctx == nil {
		return errors.New("migrations: nil context")
	}
	opts = withApplyDefaults(opts)
	if err := config.ValidateDatabase(opts.Database); err != nil {
		return err
	}

	db, err := openConfiguredDB(opts)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	switch opts.Database.Driver {
	case config.DatabaseDriverSQLite:
		if err := dropSQLiteSchema(db); err != nil {
			return err
		}
	case config.DatabaseDriverPostgres:
		migrationDir, err := resolveMigrationDir(opts)
		if err != nil {
			return err
		}
		files, _, err := ListMigrationFilesWithSkipped(migrationDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) { // without one, no migration created a schema
			return err
		}
		if err := dropPostgresSchema(db.DB, opts.Database, files, opts.Stdout, opts.Stderr); err != nil {
			return err
		}
	case config.DatabaseDriverMySQL:
		if err := dropMySQLSchema(db); err != nil {
			return err
		}
	default:
		return fmt.Errorf("migrations: unsupported driver %q", opts.Database.Driver)
	}
	_, _ = fmt.Fprintln(opts.Stdout, "Dropped database schema.")
	return nil
}

// Reset drops the database schema, applies migrations, then runs seeders.
//
// When Environment is production, Force must be true.
func Reset(ctx context.Context, opts ResetOptions) error {
	if ctx == nil {
		return errors.New("migrations: nil context")
	}
	if opts.Environment == config.EnvironmentProduction && !opts.Force {
		return errors.New("migrations: refuse reset in production without --force")
	}

	applyOpts := withApplyDefaults(opts.ApplyOptions)
	// Migrate refuses such a directory too, and a DSN that Atlas cannot use, but
	// by then the data is gone.
	migrationDir, err := resolveMigrationDir(applyOpts)
	if err != nil {
		return err
	}
	if _, err := ListMigrationFiles(migrationDir); err != nil {
		return err
	}
	if _, err := AtlasURL(applyOpts.Database); err != nil {
		return err
	}
	if err := DropSchema(ctx, applyOpts); err != nil {
		return err
	}
	applyOpts.afterDrop = true
	if err := Migrate(ctx, applyOpts); err != nil {
		return err
	}
	return Seed(ctx, SeedOptions{
		WorkDir:  applyOpts.WorkDir,
		SeedDir:  opts.SeedDir,
		Database: applyOpts.Database,
		Stdout:   applyOpts.Stdout,
		Stderr:   applyOpts.Stderr,
		openDB:   applyOpts.openDB,
	})
}

func dropSQLiteSchema(db *database.DB) error {
	if err := db.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
		return fmt.Errorf("migrations: disable sqlite foreign keys: %w", err)
	}
	type object struct {
		Type string
		Name string
	}
	var objects []object
	if err := db.Raw(`
SELECT type, name FROM sqlite_master
WHERE type IN ('table', 'view')
  AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
ORDER BY type DESC, name`).Scan(&objects).Error; err != nil {
		return fmt.Errorf("migrations: list sqlite objects: %w", err)
	}
	for _, obj := range objects {
		stmt := fmt.Sprintf("DROP %s IF EXISTS %s", strings.ToUpper(obj.Type), quoteIdent(obj.Name))
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("migrations: drop sqlite %s %s: %w", obj.Type, obj.Name, err)
		}
	}
	if err := db.Exec("PRAGMA foreign_keys = ON").Error; err != nil {
		return fmt.Errorf("migrations: enable sqlite foreign keys: %w", err)
	}
	return nil
}

func dropMySQLSchema(db *database.DB) error {
	if err := db.Exec("SET FOREIGN_KEY_CHECKS = 0").Error; err != nil {
		return fmt.Errorf("migrations: disable mysql foreign keys: %w", err)
	}

	var dbName string
	if err := db.Raw("SELECT DATABASE()").Scan(&dbName).Error; err != nil {
		return fmt.Errorf("migrations: resolve mysql database: %w", err)
	}
	if dbName == "" {
		return errors.New("migrations: mysql DATABASE() is empty")
	}

	type object struct {
		Name string
		Type string
	}
	var objects []object
	if err := db.Raw(`
SELECT table_name AS name, table_type AS type
FROM information_schema.tables
WHERE table_schema = ?
ORDER BY table_type DESC, table_name`, dbName).Scan(&objects).Error; err != nil {
		return fmt.Errorf("migrations: list mysql objects: %w", err)
	}
	for _, obj := range objects {
		kind := "TABLE"
		if strings.EqualFold(obj.Type, "VIEW") {
			kind = "VIEW"
		}
		stmt := fmt.Sprintf("DROP %s IF EXISTS `%s`", kind, strings.ReplaceAll(obj.Name, "`", "``"))
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("migrations: drop mysql %s %s: %w", kind, obj.Name, err)
		}
	}

	if err := db.Exec("SET FOREIGN_KEY_CHECKS = 1").Error; err != nil {
		return fmt.Errorf("migrations: enable mysql foreign keys: %w", err)
	}
	return nil
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
