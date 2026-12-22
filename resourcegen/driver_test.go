package resourcegen

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/migrations"
	"github.com/gombit-dev/gombit/scaffold"
)

// scaffoldDriverApp is a new app made for database, whose .env is dotEnv, or is
// missing when dotEnv is empty. The process environment names no driver.
func scaffoldDriverApp(t *testing.T, database, dotEnv string) string {
	t.Helper()
	t.Setenv(envDatabaseDriver, "") // restores it after the test
	if err := os.Unsetenv(envDatabaseDriver); err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	if err := scaffold.Generate(context.Background(), scaffold.Options{
		Name: "demo", Database: database, WorkDir: workDir, Stdout: ioDiscard{},
	}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	appDir := filepath.Join(workDir, "demo")
	envPath := filepath.Join(appDir, ".env")
	if err := os.Remove(envPath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if dotEnv != "" {
		if err := os.WriteFile(envPath, []byte(dotEnv), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return appDir
}

// makeResourceDriver runs make resource with Atlas stubbed, and returns the
// driver its migration was written for.
func makeResourceDriver(t *testing.T, opts Options) (config.DatabaseDriver, error) {
	t.Helper()
	previousLook, previousMake := lookPath, makeMigrations
	t.Cleanup(func() { lookPath, makeMigrations = previousLook, previousMake })
	lookPath = func(string) (string, error) { return "/usr/bin/atlas", nil }
	var got config.DatabaseDriver
	makeMigrations = func(_ context.Context, opts migrations.Options) error {
		got = opts.Driver
		return nil
	}
	opts.Name, opts.Fields, opts.Stdout = "Book", []string{"title:string:required"}, ioDiscard{}
	err := Generate(context.Background(), opts)
	return got, err
}

func appFiles(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b.WriteString(path + "\n" + readFile(t, path) + "\n")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The SQL make resource writes is for the database the app runs on, not the one
// gombit new was given (#476).
func TestMakeResourceUsesTheRuntimeDriver(t *testing.T) {
	for _, tc := range []struct {
		name, database, dotEnv, process string
		want                            config.DatabaseDriver
	}{
		{"sqlite app moved to postgres in .env", "sqlite", "GOMBIT_DATABASE_DRIVER=postgres\n", "", "postgres"},
		{"postgres app moved to sqlite in .env", "postgres", "GOMBIT_DATABASE_DRIVER=sqlite\n", "", "sqlite"},
		{"the process environment wins over .env", "sqlite", "GOMBIT_DATABASE_DRIVER=sqlite\n", "mysql", "mysql"},
		{"unset, and made for the default", "sqlite", "", "", "sqlite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			appDir := scaffoldDriverApp(t, tc.database, tc.dotEnv)
			if tc.process != "" {
				t.Setenv(envDatabaseDriver, tc.process)
			}
			got, err := makeResourceDriver(t, Options{WorkDir: appDir})
			if err != nil || got != tc.want {
				t.Fatalf("driver = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// A driver nobody set is the default, sqlite. That is a guess, and gombit.yaml
// can show it is wrong.
func TestMakeResourceRefusesADefaultDriverTheAppWasNotMadeFor(t *testing.T) {
	for _, line := range []string{"database: postgres", "database: postgres # prod", `database: "mysql"`, "database: postgresql"} {
		t.Run(line, func(t *testing.T) {
			appDir := scaffoldDriverApp(t, "sqlite", "GOMBIT_APP_NAME=demo\n")
			path := filepath.Join(appDir, "gombit.yaml")
			project := strings.Replace(readFile(t, path), "database: sqlite", line, 1)
			if err := os.WriteFile(path, []byte(project), 0o600); err != nil {
				t.Fatal(err)
			}
			before := appFiles(t, appDir)
			_, err := makeResourceDriver(t, Options{WorkDir: appDir})
			if err == nil || !strings.Contains(err.Error(), "GOMBIT_DATABASE_DRIVER is not set") {
				t.Fatalf("error = %v, want one naming GOMBIT_DATABASE_DRIVER", err)
			}
			if appFiles(t, appDir) != before {
				t.Fatal("a refused make resource changed the app")
			}
			// No SQL is written, so no driver is needed.
			if _, err := makeResourceDriver(t, Options{WorkDir: appDir, SkipMigrations: true}); err != nil {
				t.Fatalf("--skip-migrations: %v", err)
			}
		})
	}
}

func TestMakeResourceRefusesAnInvalidDriverBeforeWriting(t *testing.T) {
	appDir := scaffoldDriverApp(t, "sqlite", "GOMBIT_DATABASE_DRIVER=oracle\n")
	before := appFiles(t, appDir)
	_, err := makeResourceDriver(t, Options{WorkDir: appDir})
	if err == nil || !strings.Contains(err.Error(), "must be one of sqlite, postgres, mysql") {
		t.Fatalf("error = %v, want the configuration's", err)
	}
	if appFiles(t, appDir) != before {
		t.Fatal("a refused make resource changed the app")
	}
}
