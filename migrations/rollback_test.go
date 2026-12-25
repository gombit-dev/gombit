package migrations

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/internal/sqlscan"
)

func TestTransactionControl(t *testing.T) {
	for _, c := range []struct {
		sql  string
		want string
	}{
		{"BEGIN", "BEGIN"},
		{"begin immediate", "BEGIN IMMEDIATE"},
		{"-- it's\n/* a */ Commit/**/Work", "COMMIT WORK"},
		{"END", "END"},
		{"ABORT", "ABORT"},
		{"START TRANSACTION READ ONLY", "START TRANSACTION READ ONLY"},
		{"PREPARE TRANSACTION 'x'", "PREPARE TRANSACTION 'X'"},
		{"ROLLBACK", "ROLLBACK"},
		{"ROLLBACK AND CHAIN", "ROLLBACK AND CHAIN"},
		// What a file with its own delimiter gives.
		{"DROP TABLE a;\nCOMMIT;\nDROP TABLE b;", "COMMIT"},

		{"SAVEPOINT a", ""},
		{"ROLLBACK TO SAVEPOINT a", ""},
		{"ROLLBACK TRANSACTION TO a", ""},
		{"RELEASE a", ""},
		{"PREPARE p AS SELECT 1", ""},
		{"DROP TABLE commit", ""},
		{"INSERT INTO a VALUES ('; COMMIT;') -- ; COMMIT;", ""},
		{"CREATE TRIGGER x AFTER INSERT ON a BEGIN SELECT 1; END", ""},
	} {
		if got := transactionControl(sqlscan.SQLite, c.sql); got != c.want {
			t.Errorf("%q: %q, want %q", c.sql, got, c.want)
		}
	}
	if got := transactionControl(sqlscan.Postgres, "CREATE FUNCTION f() RETURNS void LANGUAGE plpgsql AS $$ BEGIN; COMMIT; END; $$"); got != "" {
		t.Errorf("a function's body: %q", got)
	}
}

// rollbackPair migrates a and b in one batch, whose down files are downA and
// downB. b's runs first.
func rollbackPair(t *testing.T, downA, downB string) (*database.DB, error) {
	t.Helper()
	workDir := t.TempDir()
	dir := filepath.Join(workDir, "migrations")
	writeFile(t, filepath.Join(dir, "20260101000000_a.sql"), "CREATE TABLE a (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(dir, "20260102000000_b.sql"), "CREATE TABLE b (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(dir, "downs", "20260101000000_a.down.sql"), downA)
	writeFile(t, filepath.Join(dir, "downs", "20260102000000_b.down.sql"), downB)
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: dir,
		Database:     config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + filepath.Join(workDir, "app.db") + "?_fk=1"},
		Stdout:       io.Discard,
		runner:       &applyFakeAtlas{t: t},
	}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	err := Rollback(context.Background(), opts)
	db, openErr := database.Open(opts.Database)
	if openErr != nil {
		t.Fatal(openErr)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, err
}

// TestRollbackLeavesAllOnFailure: whatever stops a rollback, both tables and
// both records are still there, as the error says.
func TestRollbackLeavesAllOnFailure(t *testing.T) {
	for _, c := range []struct {
		name, downA, downB string
		want               []string
	}{
		{"transaction in the first", "DROP TABLE nope;", "BEGIN;\nDROP TABLE b;\nCOMMIT;",
			[]string{"statement 1 of 20260102000000_b.down.sql is BEGIN", "nothing was rolled back"}},
		{"COMMIT in the last", "DROP TABLE a;\nCOMMIT;", "DROP TABLE b;",
			[]string{"statement 2 of 20260101000000_a.down.sql is COMMIT", "nothing was rolled back"}},
		{"the last is empty", "-- nothing", "DROP TABLE b;",
			[]string{"20260101000000_a.down.sql has no executable statements", "nothing was rolled back"}},
		{"transaction in a file without one", "DROP TABLE a;", "-- atlas:txmode none\nDROP TABLE b;\nBEGIN;",
			[]string{"statement 2 of 20260102000000_b.down.sql is BEGIN", "atlas:txmode", "nothing was rolled back"}},
		{"unknown txmode", "-- atlas:txmode off\n\nDROP TABLE a;", "DROP TABLE b;",
			[]string{`20260101000000_a.down.sql has atlas:txmode "off"`, "nothing was rolled back"}},
		{"failed statement", "DROP TABLE nope;", "SAVEPOINT s;\nDROP TABLE b;\nROLLBACK TO s;\nDROP TABLE b;",
			[]string{"execute statement 1 of 20260101000000_a.down.sql", "rollback transaction aborted and framework_migrations unchanged"}},
		// SQLite aborts the transaction itself here.
		{"OR ROLLBACK", "INSERT INTO a VALUES (1);\nINSERT OR ROLLBACK INTO a VALUES (1);", "DROP TABLE b;",
			[]string{"execute statement 2 of 20260101000000_a.down.sql", "rollback transaction aborted and framework_migrations unchanged"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, err := rollbackPair(t, c.downA, c.downB)
			if err == nil {
				t.Fatal("Rollback() error = nil")
			}
			for _, want := range c.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Rollback() error = %q, want it to contain %q", err, want)
				}
			}
			var recorded int64
			if err := db.Table("framework_migrations").Count(&recorded).Error; err != nil {
				t.Fatal(err)
			}
			if !db.Migrator().HasTable("a") || !db.Migrator().HasTable("b") || recorded != 2 {
				t.Errorf("a: %t, b: %t, recorded: %d, want all as before", db.Migrator().HasTable("a"), db.Migrator().HasTable("b"), recorded)
			}
		})
	}
}

func TestTxMode(t *testing.T) {
	for sql, want := range map[string]string{
		"-- atlas:txmode none\n\nDROP TABLE a;":                            "none",
		"-- atlas:txmode none\nDROP TABLE a;":                              "none",
		"-- atlas:txmode none\r\n\r\nDROP TABLE a;":                        "none",
		"-- undoes a\n\n-- atlas:nolint\n--atlas:txmode  file \nSELECT 1;": "file",
		"-- atlas:txmode\nDROP TABLE a;":                                   "",
		"DROP TABLE a;\n-- atlas:txmode none\nDROP TABLE b;":               "",
		"-- not atlas:txmode none\nDROP TABLE a;":                          "",
	} {
		if got := txMode(sql); got != want {
			t.Errorf("txMode(%q) = %q, want %q", sql, got, want)
		}
	}
}

func TestDisablesForeignKeys(t *testing.T) {
	for sql, want := range map[string]bool{
		"PRAGMA foreign_keys = off":               true,
		"/* rebuild */ pragma foreign_keys=0":     true,
		"PRAGMA foreign_keys(FALSE)":              true,
		"PRAGMA main.foreign_keys = no":           true,
		"PRAGMA foreign_keys = 'off'":             true,
		"PRAGMA foreign_keys = ON":                false,
		"PRAGMA foreign_keys(1)":                  false,
		"PRAGMA foreign_keys":                     false,
		"PRAGMA defer_foreign_keys = on":          false,
		"SELECT 'PRAGMA foreign_keys = off'":      false,
		"DROP TABLE a -- PRAGMA foreign_keys=off": false,
	} {
		if got := disablesForeignKeys(downFile{statements: []string{sql}}); got != want {
			t.Errorf("disablesForeignKeys(%q) = %t, want %t", sql, got, want)
		}
	}
}
