package migrations

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/internal/sqlitedsn"
)

// specialNames have what a URL cannot, or gives another meaning (#490).
func specialNames() []string {
	names := []string{"My Projects", "c#-apps", "100%", "a%20b", "é&=+;", "${x}%{y}[z]", "it's"}
	if runtime.GOOS != "windows" {
		names = append(names, "q?x", `back\slash`, "co:lon", `quo"te`)
	}
	return names
}

func TestSQLiteAtlasURLOfASpecialPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the paths are not absolute on Windows")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for dsn, want := range map[string]string{
		"/My Projects/app.db":              "sqlite://file:///My%20Projects/app.db",
		"/c#-apps/app.db?_fk=1":            "sqlite://file:///c%23-apps/app.db?_fk=1",
		"/100%/app.db":                     "sqlite://file:///100%25/app.db",
		"file:/a%20b/app.db":               "sqlite://file:///a%20b/app.db",
		"file:///100%/app.db":              "sqlite://file:///100%25/app.db",
		"file:///tmp/foo%2.db":             "sqlite://file:///tmp/foo%252.db",
		"my app.db":                        "sqlite://file://" + cwd + "/my%20app.db",
		"file:é.db?cache=shared&_fk=1":     "sqlite://file://" + cwd + "/%C3%A9.db?_fk=1",
		"file:my db?mode=memory&_fk=1":     "sqlite://file?mode=memory&_fk=1",
		"file:mydb?mode=memory&_fk=1":      "sqlite://mydb?mode=memory&_fk=1",
		"../data/app-1_x~.db?cache=shared": "sqlite://../data/app-1_x~.db",
	} {
		got, err := AtlasURL(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn})
		if err != nil || got != want {
			t.Errorf("AtlasURL(%q) = %q, %v, want %q", dsn, got, err, want)
		}
	}
}

func TestFileURL(t *testing.T) {
	for path, want := range map[string]string{
		"/srv/app":             "file:///srv/app",
		"/My Projects/c#/100%": "file:///My%20Projects/c%23/100%25",
		"/q?x":                 "file:///q%3Fx",
		"C:/My Projects/app":   "file://C:/My%20Projects/app",
	} {
		if got := fileURL(path); got != want {
			t.Errorf("fileURL(%q) = %q, want %q", path, got, want)
		}
	}
	hcl := atlasHCL("/${x}/%{y}/s.sql", `/quo"te`, "dev")
	for _, want := range []string{`src = "file:///$%7Bx%7D/%25%7By%7D/s.sql"`, `dir = "file:///quo%22te"`} {
		if !strings.Contains(hcl, want) {
			t.Errorf("atlas.hcl = %s, want %s", hcl, want)
		}
	}
}

func TestCommandsInASpecialDirectoryWithTheAtlasCLI(t *testing.T) {
	atlasBin := os.Getenv("ATLAS_BINARY")
	if atlasBin == "" {
		var err error
		if atlasBin, err = exec.LookPath("atlas"); err != nil {
			t.Skip("Atlas CLI not found; set ATLAS_BINARY to run the commands in directories with special names")
		}
	}
	ctx := context.Background()
	const version = "20260101000000"

	for _, name := range specialNames() {
		t.Run(name, func(t *testing.T) {
			workDir := filepath.Join(t.TempDir(), name)
			dir := filepath.Join(workDir, defaultMigrationDir)
			writeFile(t, filepath.Join(dir, version+"_create_widgets.sql"), "CREATE TABLE `widgets` (`id` integer NULL PRIMARY KEY);\n")
			writeFile(t, filepath.Join(dir, "downs", version+"_create_widgets.down.sql"), "DROP TABLE `widgets`;\n")

			plain := filepath.Join(workDir, "app.db")
			dsns := []string{sqlitedsn.FileURI(plain) + "?cache=shared&_fk=1"}
			if !strings.Contains(name, "?") { // which ends a path that is not a URI
				dsns = append(dsns, plain)
			}
			for i, dsn := range dsns {
				var out bytes.Buffer
				opts := ApplyOptions{
					WorkDir: workDir, AtlasBinary: atlasBin, Stdout: &out, Stderr: &out,
					Database: config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn},
				}
				if i == 0 {
					if err := Hash(ctx, opts); err != nil {
						t.Fatalf("Hash() error = %v\n%s", err, &out)
					}
				}
				if err := Migrate(ctx, opts); err != nil {
					t.Fatalf("Migrate() to %q error = %v\n%s", dsn, err, &out)
				}
				if err := Status(ctx, opts); err != nil {
					t.Fatalf("Status() of %q error = %v\n%s", dsn, err, &out)
				}
				db, err := database.Open(opts.Database)
				if err != nil {
					t.Fatal(err)
				}
				migrated := db.Migrator().HasTable("widgets")
				_ = db.Close()
				if !migrated {
					t.Fatalf("%q does not have the table", dsn)
				}
				if err := Rollback(ctx, opts); err != nil {
					t.Fatalf("Rollback() of %q error = %v\n%s", dsn, err, &out)
				}
			}
			if _, err := os.Stat(plain); err != nil {
				t.Fatalf("the database is somewhere else: %v", err)
			}

			dirOpts := DirOptions{WorkDir: workDir, Driver: config.DatabaseDriverSQLite, AtlasBinary: atlasBin}
			if err := ValidateDir(ctx, dirOpts); err != nil {
				t.Fatalf("ValidateDir() error = %v", err)
			}
			hcl, err := InspectDirAt(ctx, dirOpts, version)
			if err != nil || !strings.Contains(string(hcl), `table "widgets"`) {
				t.Fatalf("InspectDirAt() = %s, %v", hcl, err)
			}
		})
	}
}

// Only the migration directory is special here: the work dir has to be a module.
func TestMakeMigrationsInASpecialDirectoryWithTheAtlasCLI(t *testing.T) {
	atlasBin := os.Getenv("ATLAS_BINARY")
	if atlasBin == "" {
		var err error
		if atlasBin, err = exec.LookPath("atlas"); err != nil {
			t.Skip("Atlas CLI not found; set ATLAS_BINARY to run makemigrations in a directory with a special name")
		}
	}
	dir := filepath.Join(t.TempDir(), "My c#%20 ${x} 100%")
	var out bytes.Buffer
	err := MakeMigrations(context.Background(), Options{
		WorkDir: projectRoot(t), Name: "create_products", Driver: config.DatabaseDriverSQLite,
		MigrationDir: dir, AtlasBinary: atlasBin, Stdout: &out, Stderr: &out,
		Models: []Model{{ImportPath: "github.com/gombit-dev/gombit/migrations/testmodels", TypeName: "Product"}},
	})
	if err != nil {
		t.Fatalf("MakeMigrations() error = %v\n%s", err, &out)
	}
	files, err := ListMigrationFiles(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("migrations = %v, %v, want one", files, err)
	}
}
