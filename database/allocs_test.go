package database

import (
	"path/filepath"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"gorm.io/gorm"
)

// wantNoWriteAllocs fails when the check registered as callback adds an
// allocation to one of writes, comparing a database that has it with one that
// does not.
//
// The writes are dry runs outside a transaction: GORM runs every callback and
// builds the statement, and database/sql is never called. It starts a goroutine
// for each transaction and result set, which allocates or not depending on when
// it is scheduled, so the count of a write that reaches it varies by itself.
func wantNoWriteAllocs(t *testing.T, callback string, writes map[string]func(tx *gorm.DB) error) {
	t.Helper()
	measure := func(withCheck bool) map[string]float64 {
		db, err := Open(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + filepath.Join(t.TempDir(), "allocs.db")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if db.Callback().Create().Get(callback) == nil || db.Callback().Update().Get(callback) == nil {
			t.Fatalf("no create and update callback %q to measure", callback)
		}
		if !withCheck {
			_ = db.Callback().Create().Remove(callback)
			_ = db.Callback().Update().Remove(callback)
		}
		tx := db.Session(&gorm.Session{NewDB: true, DryRun: true, SkipDefaultTransaction: true})
		allocs := map[string]float64{}
		for op, write := range writes {
			if err := write(tx); err != nil {
				t.Fatalf("%s: %v", op, err)
			}
			// AllocsPerRun rounds down, so the odd refill of a sync.Pool
			// in 100 runs does not show, and one allocation per write does.
			allocs[op] = testing.AllocsPerRun(100, func() { _ = write(tx) })
		}
		return allocs
	}
	without, with := measure(false), measure(true)
	for op, base := range without {
		if with[op] > base {
			t.Errorf("%s: %.0f allocs with %s, %.0f without", op, with[op], callback, base)
		}
	}
}
