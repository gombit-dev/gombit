//go:build conformance

package conformance_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/migrations"
)

// TestFailedMigrate: what a failed gombit db migrate applied is recorded, with
// the rows Atlas really writes on each database (#481). MySQL keeps one for
// the migration that failed partway too, which is not applied.
func TestFailedMigrate(t *testing.T) {
	cfg := databaseConfig(t)
	workDir := t.TempDir()
	stdout := new(bytes.Buffer)
	opts := migrations.ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: "database/migrations",
		AtlasBinary:  findAtlas(t),
		Database:     cfg,
		Stdout:       stdout,
		Stderr:       new(bytes.Buffer),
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
	write(map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE failed_a (id integer PRIMARY KEY);\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE failed_a;\n",
	})
	if err := migrations.Migrate(ctx, opts); err != nil {
		t.Fatal(err)
	}
	write(map[string]string{
		"20260102000000_b.sql":            "CREATE TABLE failed_b (id integer PRIMARY KEY, a_id integer REFERENCES failed_a (id));\n",
		"downs/20260102000000_b.down.sql": "DROP TABLE failed_b;\n",
		"20260103000000_c.sql":            "CREATE TABLE failed_c (id integer PRIMARY KEY);\nINSERT INTO failed_nope (id) VALUES (1);\n",
	})
	if err := migrations.Migrate(ctx, opts); err == nil || !strings.Contains(err.Error(), "atlas migrate apply") {
		t.Fatalf("Migrate() error = %v, want the failed apply", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	recorded := func() string {
		t.Helper()
		var names []string
		if err := db.Table("framework_migrations").Order("version").Pluck("name", &names).Error; err != nil {
			t.Fatal(err)
		}
		return strings.Join(names, " ")
	}
	if got := recorded(); got != "a b" {
		t.Fatalf("recorded = %q, want a b\n%s", got, stdout)
	}

	if err := migrations.Rollback(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if got := recorded(); got != "a" || db.Migrator().HasTable("failed_b") || !db.Migrator().HasTable("failed_a") {
		t.Fatalf("after rollback: recorded = %q, want a with its table, and b's table gone", got)
	}
}
