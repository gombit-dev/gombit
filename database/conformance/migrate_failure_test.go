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
	h := newFailedMigrate(t, directive, "INSERT INTO failed_nope (id) VALUES (1);\n")
	if partial {
		if err := migrations.Rollback(h.ctx, h.opts); err == nil || !strings.Contains(err.Error(), "20260103000000 failed after 1 statement(s)") {
			t.Fatalf("Rollback() error = %v, want a refusal", err)
		}
		// Atlas runs the rest of c even after this, so it is not applied.
		atlasMigrateSet(t, h.opts, "20260103000000")
		h.migrateFails()
		h.wantRecorded("a b")
	} else {
		h.rollback()
		h.wantRecorded("a")
		if h.db.Migrator().HasTable("failed_b") || !h.db.Migrator().HasTable("failed_a") {
			t.Fatal("want only b's table gone after the rollback")
		}
	}

	h.write(map[string]string{"20260103000000_c.sql": h.c("INSERT INTO failed_c (id) VALUES (1);\n")})
	h.migrate()
	h.wantRecorded("a b c")
	h.rollback()
	h.migrate()
	h.wantRecorded("a b c")
}

// TestRepairedMigration: a migration that is applied in part can be repaired
// with more or fewer statements. Atlas keeps the total of the file it first
// saw, and goes wrong on the next apply unless that is corrected.
func TestRepairedMigration(t *testing.T) {
	const (
		bad  = "INSERT INTO failed_nope (id) VALUES (1);\n"
		one  = "INSERT INTO failed_c (id) VALUES (1);\n"
		two  = "INSERT INTO failed_c (id) VALUES (2);\n"
		next = "20260104000000_d.sql"
		d    = "CREATE TABLE failed_d (id integer PRIMARY KEY);\n"
	)
	for name, tc := range map[string]struct {
		// failing are the repairs that fail again, and last the one that works.
		failing []string
		last    string
		rows    int64
	}{
		"statement removed":              {last: "", rows: 0},
		"statements added":               {last: one + two, rows: 2},
		"added, and failed at the count": {failing: []string{one + bad + two}, last: one + two + "INSERT INTO failed_c (id) VALUES (3);\n", rows: 3},
	} {
		for _, laterFails := range []bool{false, true} {
			label := name
			if laterFails {
				label += ", then a later one fails"
			}
			t.Run(label, func(t *testing.T) {
				h := newFailedMigrate(t, "-- atlas:txmode none\n\n", bad)
				for _, rest := range tc.failing {
					h.write(map[string]string{"20260103000000_c.sql": h.c(rest)})
					h.migrateFails()
					h.wantRecorded("a b")
				}
				h.write(map[string]string{"20260103000000_c.sql": h.c(tc.last), "downs/20260104000000_d.down.sql": "DROP TABLE failed_d;\n"})
				if laterFails {
					h.write(map[string]string{next: bad})
					h.migrateFails()
				} else {
					h.migrate()
				}
				h.wantRecorded("a b c")
				var rows int64
				if err := h.db.Table("failed_c").Count(&rows).Error; err != nil || rows != tc.rows {
					t.Fatalf("failed_c has %d rows, %v, want %d: every statement of c has run", rows, err, tc.rows)
				}
				h.write(map[string]string{next: d})
				h.migrate()
				h.wantRecorded("a b c d")
				h.rollback()
				h.rollback()
				h.wantRecorded("a b")
				h.migrate()
				h.wantRecorded("a b c d")
			})
		}
	}
}

// failedMigrate is an app where migration a is applied as batch 1, b as batch
// 2, and c failed at its second statement.
type failedMigrate struct {
	t         *testing.T
	ctx       context.Context
	opts      migrations.ApplyOptions
	db        *database.DB
	output    *bytes.Buffer
	directive string
}

// newMigrate is an empty database and migration directory.
func newMigrate(t *testing.T) *failedMigrate {
	t.Helper()
	cfg := databaseConfig(t)
	output := new(bytes.Buffer)
	cleanupSchema(t, cfg)
	t.Cleanup(func() { cleanupSchema(t, cfg) })
	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &failedMigrate{t: t, ctx: context.Background(), db: db, output: output, opts: migrations.ApplyOptions{
		WorkDir:      t.TempDir(),
		MigrationDir: "database/migrations",
		AtlasBinary:  findAtlas(t),
		Database:     cfg,
		Stdout:       output,
		Stderr:       output,
	}}
}

func newFailedMigrate(t *testing.T, directive, bad string) *failedMigrate {
	t.Helper()
	h := newMigrate(t)
	h.directive = directive
	h.write(map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE failed_a (id integer PRIMARY KEY);\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE failed_a;\n",
	})
	h.migrate()
	h.write(map[string]string{
		"20260102000000_b.sql":            "CREATE TABLE failed_b (id integer PRIMARY KEY, a_id integer REFERENCES failed_a (id));\n",
		"downs/20260102000000_b.down.sql": "DROP TABLE failed_b;\n",
		"20260103000000_c.sql":            h.c(bad),
		"downs/20260103000000_c.down.sql": "DROP TABLE failed_c;\n",
	})
	h.migrateFails()
	h.wantRecorded("a b")
	return h
}

// c is migration c: it creates its table, then does rest.
func (h *failedMigrate) c(rest string) string {
	return h.directive + "CREATE TABLE failed_c (id integer PRIMARY KEY);\n" + rest
}

func (h *failedMigrate) write(files map[string]string) {
	h.t.Helper()
	for name, sql := range files {
		path := filepath.Join(h.opts.WorkDir, "database", "migrations", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			h.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sql), 0o600); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := migrations.Hash(h.ctx, h.opts); err != nil {
		h.t.Fatal(err)
	}
}

func (h *failedMigrate) wantRecorded(want string) {
	h.t.Helper()
	var names []string
	if err := h.db.Table("framework_migrations").Order("version").Pluck("name", &names).Error; err != nil {
		h.t.Fatal(err)
	}
	if got := strings.Join(names, " "); got != want {
		h.t.Fatalf("recorded = %q, want %q\n%s", got, want, h.output)
	}
}

func (h *failedMigrate) migrate() {
	h.t.Helper()
	if err := migrations.Migrate(h.ctx, h.opts); err != nil {
		h.t.Fatalf("Migrate() error = %v\n%s", err, h.output)
	}
}

func (h *failedMigrate) migrateFails() {
	h.t.Helper()
	if err := migrations.Migrate(h.ctx, h.opts); err == nil || !strings.Contains(err.Error(), "atlas migrate apply") {
		h.t.Fatalf("Migrate() error = %v, want the failed apply", err)
	}
}

func (h *failedMigrate) rollback() {
	h.t.Helper()
	if err := migrations.Rollback(h.ctx, h.opts); err != nil {
		h.t.Fatalf("Rollback() error = %v", err)
	}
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
