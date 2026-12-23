package sqlitedsn_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/internal/sqlitedsn"
)

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		dsn  string
		want sqlitedsn.DSN
	}{
		{"app.db", sqlitedsn.DSN{Path: "app.db"}},
		{"my app.db?_fk=1&cache=shared&mode=memory&vfs=unix", sqlitedsn.DSN{Path: "my app.db", Params: "_fk=1&vfs=unix"}},
		{"/c#/100%/a%20b.db", sqlitedsn.DSN{Path: "/c#/100%/a%20b.db"}},
		{":memory:?_fk=1", sqlitedsn.DSN{Path: ":memory:", Memory: true, Params: "_fk=1"}},

		{"file:my%20app.db?cache=shared&_fk=1", sqlitedsn.DSN{Path: "my app.db", Params: "cache=shared&_fk=1"}},
		{"file:/a/c#-apps/app.db?_fk=1", sqlitedsn.DSN{Path: "/a/c", Params: "_fk=1"}},
		{"file:/a/100%/b%2.db%", sqlitedsn.DSN{Path: "/a/100%/b%2.db%"}},
		{"file:///a/%C3%A9%3f%2F.db", sqlitedsn.DSN{Path: "/a/é?/.db"}},
		{"file://localhost/a.db", sqlitedsn.DSN{Path: "/a.db"}},
		{"file::memory:", sqlitedsn.DSN{Path: ":memory:", Memory: true}},
		{"file:x?mode=memory&_fk=1", sqlitedsn.DSN{Path: "x", Memory: true, Params: "mode=memory&_fk=1"}},
		{"file:", sqlitedsn.DSN{}},
	} {
		if got, err := sqlitedsn.Parse(tt.dsn); err != nil || got != tt.want {
			t.Errorf("Parse(%q) = %+v, %v, want %+v", tt.dsn, got, err, tt.want)
		}
	}
	if got, err := sqlitedsn.Parse("file://data/app.db"); err == nil {
		t.Errorf("Parse of a URI with a host = %+v, want an error", got)
	}
}

// The driver is the reference: Parse says which file it opens, and FileURI
// makes it open the one it is given.
func TestPathIsTheFileTheDriverOpens(t *testing.T) {
	names := []string{"plain", "a b", "c#d", "100%", "a%20b", "%zz", "é", "a&b=c+d;e", "{x}[y]", "it's", "a,b@c"}
	if runtime.GOOS != "windows" {
		names = append(names, "q?x", `back\slash`, "co:lon", `quo"te`, "tab\tx")
	}
	for _, name := range names {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".db")
		if got := opened(t, sqlitedsn.FileURI(path)+"?_fk=1"); got != path {
			t.Errorf("FileURI(%q) opens %q", path, got)
		}
		for _, dsn := range []string{path, "file:" + path, sqlitedsn.FileURI(path)} {
			db, err := sqlitedsn.Parse(dsn)
			if err != nil {
				t.Errorf("Parse(%q): %v", dsn, err)
				continue
			}
			if got := opened(t, dsn); got != filepath.Clean(db.Path) {
				t.Errorf("Parse(%q).Path = %q, and the driver opens %q", dsn, db.Path, got)
			}
		}
	}
}

func opened(t *testing.T, dsn string) string {
	t.Helper()
	db, err := database.Open(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn})
	if err != nil {
		t.Fatalf("open %q: %v", dsn, err)
	}
	defer func() { _ = db.Close() }()
	var file string
	if err := db.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file).Error; err != nil {
		t.Fatalf("open %q: %v", dsn, err)
	}
	return file
}
