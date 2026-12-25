//go:build conformance

package conformance_test

import (
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/migrations"
)

// TestRollbackTransactionStatements: a down file with its own transaction
// would commit the rollback's, so nothing runs (#489). MySQL has none to
// commit.
func TestRollbackTransactionStatements(t *testing.T) {
	h := newRollback(t)
	if h.opts.Database.Driver == config.DatabaseDriverMySQL {
		h.write(map[string]string{"downs/20260102000000_b.down.sql": "BEGIN;\nDROP TABLE tx_b;\nCOMMIT;\n"})
		h.rollback()
		h.wantRecorded("")
		return
	}
	for _, down := range []string{
		"BEGIN;\nDROP TABLE tx_b;\nCOMMIT;\n",
		"-- atlas:delimiter \\n\\n\nDROP TABLE tx_b;\nCOMMIT;\n",
	} {
		h.write(map[string]string{"downs/20260102000000_b.down.sql": down})
		if err := migrations.Rollback(h.ctx, h.opts); err == nil || !strings.Contains(err.Error(), "nothing was rolled back") {
			t.Fatalf("Rollback() error = %v, want a refusal", err)
		}
		h.wantRecorded("a b")
	}
	if h.opts.Database.Driver == config.DatabaseDriverPostgres {
		// PostgreSQL refuses a COMMIT that Gombit cannot see.
		h.write(map[string]string{"downs/20260102000000_b.down.sql": "DROP TABLE tx_b;\nDO $$ BEGIN COMMIT; END $$;\n"})
		if err := migrations.Rollback(h.ctx, h.opts); err == nil || !strings.Contains(err.Error(), "rollback transaction aborted") {
			t.Fatalf("Rollback() error = %v, want the DO block's", err)
		}
		h.wantRecorded("a b")
	}
	if !h.db.Migrator().HasTable("tx_b") {
		t.Fatal("a refused rollback dropped tx_b")
	}
	h.write(map[string]string{"downs/20260102000000_b.down.sql": "SAVEPOINT s;\nDROP TABLE tx_b;\nRELEASE SAVEPOINT s;\n"})
	h.rollback()
	h.wantRecorded("")
}

// newRollback migrates tx_a and tx_b in one batch.
func newRollback(t *testing.T) *failedMigrate {
	t.Helper()
	h := newMigrate(t)
	h.write(map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE tx_a (id integer PRIMARY KEY);\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE tx_a;\n",
		"20260102000000_b.sql":            "CREATE TABLE tx_b (id integer PRIMARY KEY);\n",
	})
	h.migrate()
	h.wantRecorded("a b")
	return h
}

// TestRollbackWithoutTransaction: a down file with atlas:txmode none runs
// outside a transaction, and what is rolled back is no longer recorded when a
// later file fails (#709).
func TestRollbackWithoutTransaction(t *testing.T) {
	h := newMigrate(t)
	concurrently := ""
	switch h.opts.Database.Driver {
	case config.DatabaseDriverMySQL:
		t.Skip("MySQL has no rollback transaction to leave")
	case config.DatabaseDriverPostgres:
		concurrently = "CONCURRENTLY "
	}
	const none = "-- atlas:txmode none\n\n"
	h.write(map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE tx_a (id integer PRIMARY KEY, name text);\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE tx_a;\n",
		"20260102000000_b.sql":            none + "CREATE INDEX " + concurrently + "tx_name ON tx_a (name);\nCREATE INDEX " + concurrently + "tx_both ON tx_a (id, name);\n",
		"20260103000000_c.sql":            "CREATE TABLE tx_c (id integer PRIMARY KEY);\n",
		"downs/20260103000000_c.down.sql": "DROP TABLE tx_c;\n",
	})
	h.migrate()
	h.wantRecorded("a b c")

	fails := func(down string, want ...string) {
		t.Helper()
		h.write(map[string]string{"downs/20260102000000_b.down.sql": down})
		err := migrations.Rollback(h.ctx, h.opts)
		for _, w := range want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Fatalf("Rollback() error = %v, want it to contain %q", err, w)
			}
		}
	}
	drop := "DROP INDEX " + concurrently + "tx_name;\n"
	if concurrently != "" {
		fails(drop, "SQLSTATE 25001", "atlas:txmode none", "rollback transaction aborted")
		h.wantRecorded("a b c")
	}
	fails(none+drop+"DROP INDEX "+concurrently+"tx_nope;\n",
		"execute statement 2 of 20260102000000_b.down.sql", "the statements before it are not undone", "except a PRAGMA or a SET", "no longer recorded: 20260103000000")
	h.wantRecorded("a b")
	if h.db.Migrator().HasTable("tx_c") || h.db.Migrator().HasIndex("tx_a", "tx_name") || !h.db.Migrator().HasIndex("tx_a", "tx_both") {
		t.Fatal("want tx_c and tx_name gone, and tx_both there")
	}
	// Migrating again brings c back, as a batch of its own.
	h.migrate()
	h.rollback()
	h.wantRecorded("a b")
	h.write(map[string]string{"downs/20260102000000_b.down.sql": none + "DROP INDEX " + concurrently + "tx_both;\n"})
	h.rollback()
	h.wantRecorded("")
}

// TestRollbackForeignKeysOff: PRAGMA foreign_keys = off works in a down file, so
// that a table which others reference can be rebuilt (#709). It does nothing in
// a transaction: DROP TABLE failed, or deleted the rows that cascade.
func TestRollbackForeignKeysOff(t *testing.T) {
	h := newMigrate(t)
	if h.opts.Database.Driver != config.DatabaseDriverSQLite {
		t.Skip("the pragma is SQLite's")
	}
	h.write(map[string]string{"20260101000000_a.sql": `CREATE TABLE fk_users (id integer PRIMARY KEY, name text);
CREATE TABLE fk_posts (id integer PRIMARY KEY, user_id integer NOT NULL REFERENCES fk_users (id));
CREATE TABLE fk_likes (id integer PRIMARY KEY, user_id integer NOT NULL REFERENCES fk_users (id) ON DELETE CASCADE);
INSERT INTO fk_users VALUES (1, 'a');
INSERT INTO fk_posts VALUES (1, 1);
INSERT INTO fk_likes VALUES (1, 1);
`})
	h.migrate()
	rebuild := func(columns string) string {
		return `PRAGMA foreign_keys = off;
CREATE TABLE new_fk_users (id integer PRIMARY KEY, name text` + columns + `);
INSERT INTO new_fk_users (id, name) SELECT id, name FROM fk_users;
DROP TABLE fk_users;
ALTER TABLE new_fk_users RENAME TO fk_users;
PRAGMA foreign_keys = on;
`
	}
	h.write(map[string]string{
		"20260102000000_b.sql":            rebuild(", email text NOT NULL DEFAULT ''"),
		"downs/20260102000000_b.down.sql": rebuild("") + "DELETE FROM fk_users;\n",
	})
	h.migrate()
	wantRows := func() {
		t.Helper()
		for _, table := range []string{"fk_users", "fk_posts", "fk_likes"} {
			var rows int64
			if err := h.db.Table(table).Count(&rows).Error; err != nil || rows != 1 {
				t.Errorf("%s has %d rows, %v, want 1", table, rows, err)
			}
		}
	}
	err := migrations.Rollback(h.ctx, h.opts)
	if err == nil || !strings.Contains(err.Error(), "broken foreign key: fk_") || !strings.Contains(err.Error(), "rollback transaction aborted") {
		t.Fatalf("Rollback() error = %v, want the broken references", err)
	}
	h.wantRecorded("a b")
	wantRows()

	h.write(map[string]string{"downs/20260102000000_b.down.sql": rebuild("")})
	h.rollback()
	h.wantRecorded("a")
	wantRows()
	if h.db.Migrator().HasColumn("fk_users", "email") {
		t.Error("fk_users still has the column email")
	}
}
