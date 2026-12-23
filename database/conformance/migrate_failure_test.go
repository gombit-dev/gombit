//go:build conformance

package conformance_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/migrations"
)

// TestFailedMigrate: what a failed gombit db migrate applied is recorded, and
// the database can be rolled back and migrated on from there, with the rows
// Atlas really writes on each database (#481). A migration that fails outside
// a transaction stays applied in part, as all do on MySQL.
func TestFailedMigrate(t *testing.T) {
	for name, tc := range map[string]struct {
		directive string
		partial   bool
	}{
		"default":     {partial: databaseConfig(t).Driver == config.DatabaseDriverMySQL},
		"txmode none": {directive: "-- atlas:txmode none\n\n", partial: true},
	} {
		t.Run(name, func(t *testing.T) { testFailedMigrate(t, tc.directive, tc.partial) })
	}
}

func testFailedMigrate(t *testing.T, directive string, partial bool) {
	cfg := databaseConfig(t)
	workDir := t.TempDir()
	output := new(bytes.Buffer)
	opts := migrations.ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: "database/migrations",
		AtlasBinary:  findAtlas(t),
		Database:     cfg,
		Stdout:       output,
		Stderr:       output,
	}
	cleanupSchema(t, cfg)
	t.Cleanup(func() { cleanupSchema(t, cfg) })
	ctx := context.Background()

	write := func(files map[string]string) {
		t.Helper()
		for name, sql := range files {
			path := filepath.Join(workDir, "database", "migrations", name)
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(sql), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := migrations.Hash(ctx, opts); err != nil {
			t.Fatal(err)
		}
	}
	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	wantRecorded := func(want string) {
		t.Helper()
		var names []string
		if err := db.Table("framework_migrations").Order("version").Pluck("name", &names).Error; err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(names, " "); got != want {
			t.Fatalf("recorded = %q, want %q\n%s", got, want, output)
		}
	}
	migrateFails := func() {
		t.Helper()
		if err := migrations.Migrate(ctx, opts); err == nil || !strings.Contains(err.Error(), "atlas migrate apply") {
			t.Fatalf("Migrate() error = %v, want the failed apply", err)
		}
	}
	migrate := func() {
		t.Helper()
		if err := migrations.Migrate(ctx, opts); err != nil {
			t.Fatalf("Migrate() error = %v\n%s", err, output)
		}
	}
	rollback := func() {
		t.Helper()
		if err := migrations.Rollback(ctx, opts); err != nil {
			t.Fatalf("Rollback() error = %v", err)
		}
	}

	write(map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE failed_a (id integer PRIMARY KEY);\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE failed_a;\n",
	})
	migrate()
	const c = "CREATE TABLE failed_c (id integer PRIMARY KEY);\n"
	write(map[string]string{
		"20260102000000_b.sql":            "CREATE TABLE failed_b (id integer PRIMARY KEY, a_id integer REFERENCES failed_a (id));\n",
		"downs/20260102000000_b.down.sql": "DROP TABLE failed_b;\n",
		"20260103000000_c.sql":            directive + c + "INSERT INTO failed_nope (id) VALUES (1);\n",
		"downs/20260103000000_c.down.sql": "DROP TABLE failed_c;\n",
	})
	migrateFails()
	wantRecorded("a b")

	if partial {
		if err := migrations.Rollback(ctx, opts); err == nil || !strings.Contains(err.Error(), "20260103000000 failed after 1 of its 2 statements") {
			t.Fatalf("Rollback() error = %v, want a refusal", err)
		}
		// Atlas runs the rest of c even after this, so it is not applied.
		atlasMigrateSet(t, opts, "20260103000000")
		migrateFails()
		wantRecorded("a b")
	} else {
		rollback()
		wantRecorded("a")
		if db.Migrator().HasTable("failed_b") || !db.Migrator().HasTable("failed_a") {
			t.Fatal("want only b's table gone after the rollback")
		}
	}

	write(map[string]string{"20260103000000_c.sql": directive + c + "INSERT INTO failed_c (id) VALUES (1);\n"})
	migrate()
	wantRecorded("a b c")
	rollback()
	migrate()
	wantRecorded("a b c")
}

func atlasMigrateSet(t *testing.T, opts migrations.ApplyOptions, version string) {
	t.Helper()
	url, err := migrations.AtlasURL(opts.Database)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"migrate", "set", version, "--url", url, "--dir", "file://" + filepath.ToSlash(filepath.Join(opts.WorkDir, opts.MigrationDir))}
	if opts.Database.Driver == config.DatabaseDriverPostgres {
		args = append(args, "--revisions-schema", "public")
	}
	if out, err := exec.Command(opts.AtlasBinary, args...).CombinedOutput(); err != nil { // #nosec G204 -- the test's own arguments
		t.Fatalf("atlas migrate set: %v\n%s", err, out)
	}
}
