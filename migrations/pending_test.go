package migrations

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestPending(t *testing.T) {
	open := func(t *testing.T, dsn string) *database.DB {
		t.Helper()
		db, err := database.Open(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "20260101000000_bootstrap.sql"), "CREATE TABLE a (id int);")
	writeFile(t, filepath.Join(dir, "20260102000000_books.sql"), "CREATE TABLE b (id int);")
	writeFile(t, filepath.Join(dir, "notes.sql"), "-- not a migration's name")
	versions := func(t *testing.T, db *database.DB, dir string) []string {
		t.Helper()
		files, err := Pending(ctx, db, dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range files {
			out = append(out, f.Version)
		}
		return out
	}

	db := open(t, filepath.Join(t.TempDir(), "app.db"))
	if got := versions(t, db, dir); len(got) != 2 || got[0] != "20260101000000" || got[1] != "20260102000000" {
		t.Errorf("a new database has %v pending, want both migrations in order", got)
	}
	if db.Migrator().HasTable(revisionsTable) {
		t.Error("Pending created the ledger; it only reads")
	}
	if got := versions(t, db, filepath.Join(dir, "missing")); got != nil {
		t.Errorf("no directory: %v pending, want none", got)
	}

	if err := ensureRevisionsTable(db.DB); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{1, 0} {
		files, err := ListMigrationFiles(dirWithout(t, dir, "notes.sql"))
		if err != nil {
			t.Fatal(err)
		}
		if err := insertBatch(db.DB, i+1, files[i:i+1], time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := versions(t, db, dir); len(got) != want {
			t.Errorf("after %d applied: %v pending, want %d", i+1, got, want)
		}
	}

	// No gombit db migrate can reach these.
	for _, dsn := range []string{":memory:", "file::memory:?cache=shared", "file:pending?mode=memory&cache=shared"} {
		if got := versions(t, open(t, dsn), dir); got != nil {
			t.Errorf("%s: %v pending, want none", dsn, got)
		}
	}

	if _, err := Pending(ctx, nil, dir); err == nil {
		t.Error("a nil db gave no error")
	}
	_ = db.Close()
	if _, err := Pending(ctx, db, dir); err == nil {
		t.Error("a closed db gave no error: pending is then unknown, not none")
	}
}

// dirWithout is a copy of dir's migrations that ListMigrationFiles accepts.
func dirWithout(t *testing.T, dir, name string) string {
	t.Helper()
	files, _, err := ListMigrationFilesWithSkipped(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	for _, f := range files {
		if base := filepath.Base(f.UpPath); base != name {
			writeFile(t, filepath.Join(out, base), "")
		}
	}
	return out
}

// TestAutoMigrateOnlyWithoutMigrations is issue #738. That a migration is
// pending is not the question: gombit make resource writes the model, a
// reloading server starts with it, and the migration comes after that.
func TestAutoMigrateOnlyWithoutMigrations(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "20260101000000_bootstrap.sql"), "CREATE TABLE a (id int);")
	files, err := ListMigrationFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	onlyRegistry := t.TempDir() // gombit make resource --skip-migrations
	writeFile(t, filepath.Join(onlyRegistry, "models.json"), "{}")

	for _, tc := range []struct {
		name, dsn, dir string
		applied        bool
		create, warn   bool
	}{
		{name: "pending", dir: dir, warn: true},
		{name: "all applied", dir: dir, applied: true},
		{name: "no directory", dir: filepath.Join(dir, "missing"), create: true},
		{name: "no migration in it", dir: onlyRegistry, create: true},
		{name: "in memory", dsn: ":memory:", dir: dir, create: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := tc.dsn
			if dsn == "" {
				dsn = filepath.Join(t.TempDir(), "app.db")
			}
			db, err := database.Open(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if tc.applied {
				if err := ensureRevisionsTable(db.DB); err != nil {
					t.Fatal(err)
				}
				if err := insertBatch(db.DB, 1, files, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			core, logs := observer.New(zap.WarnLevel)
			err = AutoMigrate(ctx, db, tc.dir, zap.New(core), func(db *database.DB) error {
				return db.Exec("CREATE TABLE shelves (id int)").Error
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := db.Migrator().HasTable("shelves"); got != tc.create {
				t.Errorf("table created = %v, want %v", got, tc.create)
			}
			if got := logs.Len() > 0; got != tc.warn {
				t.Errorf("warned = %v, want %v", got, tc.warn)
			}
		})
	}
}
