package migrations

import (
	"maps"
	"testing"
)

func TestSchemasLeftBy(t *testing.T) {
	for name, tc := range map[string]struct {
		migrations []string
		want       map[string]bool // whether only the migrations can have created it
	}{
		"created":              {[]string{"CREATE SCHEMA audit;\nCREATE TABLE audit.log (id int);"}, map[string]bool{"audit": true}},
		"folded and quoted":    {[]string{`create schema Audit; CREATE SCHEMA "Say ""hi""";`}, map[string]bool{"audit": true, `Say "hi"`: true}},
		"with an owner":        {[]string{"CREATE SCHEMA audit AUTHORIZATION joe; CREATE SCHEMA AUTHORIZATION ann; CREATE SCHEMA AUTHORIZATION CURRENT_USER;"}, map[string]bool{"audit": true, "ann": true}},
		"only if missing":      {[]string{"CREATE SCHEMA IF NOT EXISTS shared;", "CREATE SCHEMA shared;"}, map[string]bool{"shared": false}},
		"dropped later":        {[]string{"CREATE SCHEMA a; CREATE SCHEMA b; CREATE SCHEMA c;", `DROP SCHEMA IF EXISTS a, "b" CASCADE;`}, map[string]bool{"c": true}},
		"renamed":              {[]string{"CREATE SCHEMA audit;", "ALTER SCHEMA audit RENAME TO history;"}, map[string]bool{"history": true}},
		"in text and comments": {[]string{"-- CREATE SCHEMA a;\nINSERT INTO notes VALUES ('; CREATE SCHEMA b;');\n/* CREATE SCHEMA c; */"}, map[string]bool{}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := schemasLeftBy(tc.migrations); !maps.Equal(got, tc.want) {
				t.Errorf("schemasLeftBy() = %v, want %v", got, tc.want)
			}
		})
	}
}
