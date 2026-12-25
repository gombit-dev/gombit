package resourcegen

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// sqliteKeywords is https://www.sqlite.org/lang_keywords.html; SQLite has no
// table of them.
const sqliteKeywords = `
	abort action add after all alter always analyze and as asc attach
	autoincrement before begin between by cascade case cast check collate
	column commit conflict constraint create cross current current_date
	current_time current_timestamp database default deferrable deferred delete
	desc detach distinct do drop each else end escape except exclude exclusive
	exists explain fail filter first following for foreign from full generated
	glob group groups having if ignore immediate in index indexed initially
	inner insert instead intersect into is isnull join key last left like
	limit match materialized natural no not nothing notnull null nulls of
	offset on or order others outer over partition plan pragma preceding
	primary query raise range recursive references regexp reindex release
	rename replace restrict returning right rollback row rows savepoint select
	set table temp temporary then ties to transaction trigger unbounded union
	unique update using vacuum values view virtual when where window with
	without true false rowid
`

func TestCheckNamesSQLiteAccepts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "names.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	assertCheckNames(t, db, strings.Fields(sqliteKeywords))
}

// assertCheckNames makes a table with a bounded column for each keyword that
// make resource accepts as the name of one, and holds the database to the
// bounds of every column.
func assertCheckNames(t *testing.T, db *gorm.DB, keywords []string) {
	t.Helper()
	const table = "resourcegen_check_names"
	quote := func(name string) string { return db.Statement.Quote(name) }
	var names, columns []string
	for _, word := range keywords {
		fields, err := parseFields([]string{word + ":int:min=1,max=100"}, "player")
		if err != nil {
			continue
		}
		names = append(names, word)
		columns = append(columns, fmt.Sprintf("%s bigint DEFAULT 5 CONSTRAINT chk_%s CHECK (%s)", quote(word), word, sqlCheck(fields[0])))
	}
	if len(names) < 20 {
		t.Fatalf("only %d of %d keywords are accepted: %v", len(names), len(keywords), names)
	}
	db.Exec("DROP TABLE IF EXISTS " + table)
	t.Cleanup(func() { db.Exec("DROP TABLE IF EXISTS " + table) })
	if err := db.Exec("CREATE TABLE " + table + " (pk bigint PRIMARY KEY, " + strings.Join(columns, ", ") + ")").Error; err != nil {
		if len(err.Error()) > 400 {
			err = fmt.Errorf("%s…", err.Error()[:400])
		}
		t.Fatalf("a check names a word the database reserves; add it to sqlCheckReserved: %v", err)
	}
	if err := db.Exec("INSERT INTO " + table + " (pk) VALUES (1)").Error; err != nil {
		t.Fatalf("5 is inside every bound: %v", err)
	}
	for _, name := range names {
		if err := db.Exec("INSERT INTO " + table + " (pk, " + quote(name) + ") VALUES (2, 101)").Error; err == nil {
			t.Fatalf("the check on %s does not hold its column", name)
		}
	}
}
