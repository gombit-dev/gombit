package resourcegen

import (
	"context"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
)

func TestMySQLRefusesIndexesItCannotMake(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"body:text:unique", `field "body" is text and cannot take unique on MySQL`},
		{"body:text:index", `field "body" is text and cannot take index on MySQL`},
		{"meta:json:index", `field "meta" is json and cannot take index on MySQL`},
		{"code:string:unique,max_length=1000", `field "code" holds 1000 characters`},
		{"code:string:index,max_length=769", "at most 768"},
		{"link:url:unique,max_length=2000", `field "link" holds 2000 characters`},
		{"code:string:unique,max_length=768", ""},
		{"code:string:max_length=1000", ""},
		{"body:text", ""},
		{"name:string:unique", ""},
		{"photo:image", ""},
		{"ref:uuid:index", ""},
	} {
		t.Run(tc.field, func(t *testing.T) {
			fields, err := parseFields([]string{tc.field}, "note")
			if err != nil {
				t.Fatal(err)
			}
			err = checkMySQLIndexes("mysql", fields)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("mysql: error = %v, want %q", err, tc.want)
			}
			for _, driver := range []string{"sqlite", "postgres", ""} {
				if err := checkMySQLIndexes(config.DatabaseDriver(driver), fields); err != nil {
					t.Errorf("%q: %v", driver, err)
				}
			}
		})
	}
}

// make resource knows the app's database whether or not it writes SQL, and
// refuses before it writes anything.
func TestMakeResourceRefusesMySQLIndexesBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name, database, dotEnv string
		refused                bool
	}{
		{"mysql in .env", "sqlite", "GOMBIT_DATABASE_DRIVER=mysql\n", true},
		{"mysql in gombit.yaml", "mysql", "GOMBIT_APP_NAME=demo\n", true},
		{"the rest of .env is invalid", "mysql", "GOMBIT_DATABASE_DRIVER=mysql\nGOMBIT_DATABASE_MAX_OPEN_CONNS=many\n", true},
		{"mysql app moved to postgres", "mysql", "GOMBIT_DATABASE_DRIVER=postgres\n", false},
		{"sqlite", "sqlite", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			appDir := scaffoldDriverApp(t, tc.database, tc.dotEnv)
			before := appFiles(t, appDir)
			err := Generate(context.Background(), Options{
				WorkDir: appDir, Name: "Note", Fields: []string{"body:text:unique"},
				SkipMigrations: true, Stdout: ioDiscard{},
			})
			if !tc.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "MySQL") {
				t.Fatalf("error = %v, want one naming MySQL", err)
			}
			if appFiles(t, appDir) != before {
				t.Fatal("a refused make resource changed the app")
			}
		})
	}
}
