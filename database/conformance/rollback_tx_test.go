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
