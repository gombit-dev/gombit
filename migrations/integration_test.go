//go:build integration

package migrations

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
)

var (
	postgresDSN = flag.String("migrations.postgres-dsn", "", "PostgreSQL DSN for migration integration tests")
	mysqlDSN    = flag.String("migrations.mysql-dsn", "", "MySQL DSN for migration integration tests")
)

func TestMigrateRollbackStatusPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -migrations.postgres-dsn to run Postgres migration integration tests")
	}
	runDriverRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}, `
CREATE TABLE IF NOT EXISTS widgets (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL
);`,
		"ALTER TABLE widgets DROP COLUMN name;\nDROP TABLE IF EXISTS widgets;")
}

func TestMigrateRollbackStatusMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -migrations.mysql-dsn to run MySQL migration integration tests")
	}
	runDriverRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}, `
CREATE TABLE IF NOT EXISTS widgets (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(255) NOT NULL
);`,
		"ALTER TABLE widgets DROP COLUMN name;\nDROP TABLE IF EXISTS widgets;")
}

func TestSeedResetPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -migrations.postgres-dsn to run Postgres migration integration tests")
	}
	runSeedResetRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}, `
CREATE TABLE IF NOT EXISTS widgets (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL
);`, `INSERT INTO widgets (id, name) VALUES (1, 'seeded');`)
}

func TestSeedResetMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -migrations.mysql-dsn to run MySQL migration integration tests")
	}
	runSeedResetRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}, `
CREATE TABLE IF NOT EXISTS widgets (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(255) NOT NULL
);`, `INSERT INTO widgets (id, name) VALUES (1, 'seeded');`)
}

// Migrations that create a stored function, a procedure or an event run again
// after a reset (#710).
func TestDropSchemaMySQLRoutines(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -migrations.mysql-dsn to run MySQL migration integration tests")
	}
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverMySQL, DSN: *mysqlDSN}
	cleanupDriverDB(t, cfg)
	t.Cleanup(func() { cleanupDriverDB(t, cfg) })
	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for round := range 2 {
		for _, stmt := range []string{
			"CREATE TABLE widgets (id BIGINT PRIMARY KEY)",
			"CREATE PROCEDURE `add ``one`() INSERT INTO widgets VALUES (1)",
			"CREATE PROCEDURE same_name() SELECT 1",
			"CREATE EVENT add_later ON SCHEDULE EVERY 1 DAY DO INSERT INTO widgets VALUES (2)",
			"CREATE FUNCTION same_name(x INT) RETURNS INT DETERMINISTIC RETURN x + 1",
		} {
			err := db.Exec(stmt).Error
			if err != nil && strings.Contains(err.Error(), "Error 1419") {
				t.Logf("without a function: %v", err) // needs SUPER with the binary log on
				continue
			}
			if err != nil {
				t.Fatalf("round %d: %s: %v", round+1, stmt, err)
			}
		}
		cleanupDriverDB(t, cfg)
	}
}

func runDriverRoundTrip(t *testing.T, cfg config.DatabaseConfig, upSQL string, downSQL string) {
	t.Helper()

	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"), upSQL)
	writeFile(t, filepath.Join(migrationDir, "downs", "20260101000000_create_widgets.down.sql"), downSQL)

	cleanupDriverDB(t, cfg)
	t.Cleanup(func() { cleanupDriverDB(t, cfg) })

	runner := &sqlApplyRunner{t: t, cfg: cfg}
	stdout := new(bytes.Buffer)
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: "database/migrations",
		Database:     cfg,
		Stdout:       stdout,
		Stderr:       io.Discard,
		runner:       runner,
		now:          func() time.Time { return time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC) },
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	wantPending := func(when string, want int) {
		t.Helper()
		if files, err := Pending(context.Background(), db, migrationDir); err != nil || len(files) != want {
			t.Errorf("Pending() %s = %v, %v; want %d", when, files, err, want)
		}
	}
	wantPending("before migrate", 1)
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	wantPending("after migrate", 0)
	if !db.Migrator().HasTable("widgets") {
		t.Fatal("expected widgets table after migrate")
	}

	stdout.Reset()
	if err := Status(context.Background(), opts); err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if !strings.Contains(stdout.String(), "applied") {
		t.Fatalf("status = %q", stdout.String())
	}

	stdout.Reset()
	if err := Rollback(context.Background(), opts); err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	if db.Migrator().HasTable("widgets") {
		t.Fatal("widgets table should be gone after rollback")
	}
	wantPending("after rollback", 1)
}

func runSeedResetRoundTrip(t *testing.T, cfg config.DatabaseConfig, upSQL string, seedSQL string) {
	t.Helper()

	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	seedDir := filepath.Join(workDir, "database", "seeds")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir migrations: %v", err)
	}
	if err := os.MkdirAll(seedDir, 0o750); err != nil {
		t.Fatalf("mkdir seeds: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"), upSQL)
	writeFile(t, filepath.Join(seedDir, "01_widgets.sql"), seedSQL)

	cleanupDriverDB(t, cfg)
	t.Cleanup(func() { cleanupDriverDB(t, cfg) })

	runner := &sqlApplyRunner{t: t, cfg: cfg}
	stdout := new(bytes.Buffer)
	opts := ResetOptions{
		ApplyOptions: ApplyOptions{
			WorkDir:      workDir,
			MigrationDir: "database/migrations",
			Database:     cfg,
			Stdout:       stdout,
			Stderr:       io.Discard,
			runner:       runner,
			now:          func() time.Time { return time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC) },
		},
		SeedDir: "database/seeds",
	}

	if err := Reset(context.Background(), opts); err != nil {
		t.Fatalf("Reset() error = %v", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	if !db.Migrator().HasTable("widgets") {
		t.Fatal("expected widgets after reset")
	}
	var name string
	if err := db.Raw("SELECT name FROM widgets WHERE id = 1").Scan(&name).Error; err != nil {
		t.Fatalf("select seeded row: %v", err)
	}
	if name != "seeded" {
		t.Fatalf("name = %q, want seeded", name)
	}

	stdout.Reset()
	if err := Reset(context.Background(), opts); err != nil {
		t.Fatalf("Reset() second error = %v", err)
	}
	var count int64
	if err := db.Table("widgets").Count(&count).Error; err != nil {
		t.Fatalf("count widgets: %v", err)
	}
	if count != 1 {
		t.Fatalf("widgets count = %d, want 1 after re-seed", count)
	}
}

// TestEnsureRevisionsTableConcurrently is issue #703: several gombit db migrate
// start on an empty database, as when a deploy starts several replicas.
func TestEnsureRevisionsTableConcurrently(t *testing.T) {
	for driver, dsn := range map[config.DatabaseDriver]string{
		config.DatabaseDriverPostgres: *postgresDSN,
		config.DatabaseDriverMySQL:    *mysqlDSN,
	} {
		t.Run(string(driver), func(t *testing.T) {
			if dsn == "" {
				t.Skipf("set the DSN flag of %s to run its migration integration tests", driver)
			}
			cfg := config.DatabaseConfig{Driver: driver, DSN: dsn}
			cleanupDriverDB(t, cfg)
			t.Cleanup(func() { cleanupDriverDB(t, cfg) })
			dbs := make([]*database.DB, 6)
			for i := range dbs {
				db, err := database.Open(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				dbs[i] = db
			}
			for range 5 {
				if err := dbs[0].Migrator().DropTable(&Revision{}); err != nil {
					t.Fatal(err)
				}
				errs := make([]error, len(dbs))
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i, db := range dbs {
					wg.Go(func() {
						<-start
						errs[i] = ensureRevisionsTable(db.DB)
					})
				}
				close(start)
				wg.Wait()
				if err := errors.Join(errs...); err != nil {
					t.Fatalf("ensureRevisionsTable() from %d connections: %v", len(dbs), err)
				}
			}
		})
	}
}

func cleanupDriverDB(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	if err := DropSchema(context.Background(), ApplyOptions{
		Database: cfg,
		Stdout:   io.Discard,
		Stderr:   io.Discard,
	}); err != nil {
		t.Fatalf("cleanup DropSchema: %v", err)
	}
}

type sqlApplyRunner struct {
	t   *testing.T
	cfg config.DatabaseConfig
}

func (r *sqlApplyRunner) Run(ctx context.Context, dir string, name string, args []string, stdout io.Writer, stderr io.Writer) error {
	r.t.Helper()
	if len(args) < 2 || args[0] != "migrate" {
		return fmt.Errorf("unexpected atlas args: %v", args)
	}
	switch args[1] {
	case "status":
		_, _ = io.WriteString(stdout, "fake atlas status\n")
		return nil
	case "apply":
		return r.apply(dir, args, stdout)
	default:
		return fmt.Errorf("unexpected atlas args: %v", args)
	}
}

func (r *sqlApplyRunner) apply(workDir string, args []string, stdout io.Writer) error {
	_, dirURL, err := parseAtlasURLAndDir(args)
	if err != nil {
		return err
	}
	migrationDir := strings.TrimPrefix(dirURL, "file://")
	if !filepath.IsAbs(migrationDir) {
		migrationDir = filepath.Join(workDir, migrationDir)
	}

	db, err := database.Open(r.cfg)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec(`
CREATE TABLE IF NOT EXISTS atlas_schema_revisions (
  version varchar(255) PRIMARY KEY,
  description text,
  type bigint NOT NULL,
  applied bigint NOT NULL,
  total bigint NOT NULL,
  partial_hashes json
)`).Error; err != nil {
		return err
	}

	files, err := ListMigrationFiles(migrationDir)
	if err != nil {
		return err
	}
	var existing []string
	if err := db.Table(atlasRevisionsTable).Select("version").Find(&existing).Error; err != nil {
		return err
	}
	applied := make(map[string]struct{}, len(existing))
	for _, version := range existing {
		applied[version] = struct{}{}
	}
	for _, file := range files {
		if _, ok := applied[file.Version]; ok {
			continue
		}
		sqlBytes, err := os.ReadFile(file.UpPath)
		if err != nil {
			return err
		}
		if err := db.Exec(string(sqlBytes)).Error; err != nil {
			return err
		}
		if err := db.Exec(
			"INSERT INTO atlas_schema_revisions (version, description, type, applied, total) VALUES (?, ?, 2, 1, 1)",
			file.Version,
			file.Name,
		).Error; err != nil {
			return err
		}
	}
	_, _ = io.WriteString(stdout, "fake atlas apply ok\n")
	return nil
}

func TestRenamePreservesDataPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -migrations.postgres-dsn to run Postgres migration integration tests")
	}
	runRenameRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}, `
CREATE TABLE IF NOT EXISTS guilds (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL
);`)
}

func TestRenamePreservesDataMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -migrations.mysql-dsn to run MySQL migration integration tests")
	}
	runRenameRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}, `
CREATE TABLE IF NOT EXISTS guilds (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(255) NOT NULL
);`)
}

// runRenameRoundTrip is the #299 regression on a real driver: create a table with
// a row, rename the column via gombit's native RENAME COLUMN migration, apply it,
// and assert the row survives under the new column.
func runRenameRoundTrip(t *testing.T, cfg config.DatabaseConfig, createSQL string) {
	t.Helper()

	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_guilds.sql"), createSQL)

	cleanupDriverDB(t, cfg)
	t.Cleanup(func() { cleanupDriverDB(t, cfg) })

	applyOpts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: "database/migrations",
		Database:     cfg,
		Stdout:       io.Discard,
		Stderr:       io.Discard,
		runner:       &sqlApplyRunner{t: t, cfg: cfg},
		now:          func() time.Time { return time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC) },
	}

	if err := Migrate(context.Background(), applyOpts); err != nil {
		t.Fatalf("Migrate(create) error = %v", err)
	}
	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	if err := db.Exec("INSERT INTO guilds (name) VALUES ('Alpha')").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	_ = db.Close()

	if err := MakeMigrations(context.Background(), Options{
		WorkDir:      workDir,
		Name:         "rename_guild_title",
		Driver:       cfg.Driver,
		MigrationDir: "database/migrations",
		AtlasBinary:  "atlas-test",
		Renames:      []Rename{{Table: "guilds", OldColumn: "name", NewColumn: "title"}},
		Stdout:       io.Discard,
		runner:       &hashRecordingRunner{},
	}); err != nil {
		t.Fatalf("MakeMigrations(rename) error = %v", err)
	}

	if err := Migrate(context.Background(), applyOpts); err != nil {
		t.Fatalf("Migrate(rename) error = %v", err)
	}

	db, err = database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	var title string
	if err := db.Raw("SELECT title FROM guilds").Scan(&title).Error; err != nil {
		t.Fatalf("select title after rename: %v", err)
	}
	if title != "Alpha" {
		t.Fatalf("title = %q after rename, want the row preserved as \"Alpha\" (data loss = #299)", title)
	}
}
