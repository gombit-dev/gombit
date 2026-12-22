package resourcegen

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/gombit-dev/gombit/scaffold"
)

func TestFieldNamesAgree(t *testing.T) {
	for _, tc := range []struct{ typed, goName, name string }{
		// Names a Go name keeps are spelled as they always were.
		{"title", "Title", "title"},
		{"published_at", "PublishedAt", "published_at"},
		{"author_id", "AuthorID", "author_id"},
		{"homepage_url", "HomepageURL", "homepage_url"},
		{"api_key", "ApiKey", "api_key"},
		{"x_axis", "XAxis", "x_axis"},
		{"userID", "UserID", "user_id"},
		{"HTTPServer", "HTTPServer", "http_server"},
		// Adjacent initialisms: a respelling keeps the typed name.
		{"url_id", "UrlID", "url_id"},
		{"id_url", "IdUrl", "id_url"},
		{"x_id", "XId", "x_id"},
		{"x_url", "XUrl", "x_url"},
		{"url_x", "UrlX", "url_x"},
		{"userIDs", "UserIds", "user_ids"},
		{"a_b_id", "AbID", "ab_id"},
		{"URLID", "UrlID", "url_id"},
		{"webURLs", "WebUrls", "web_urls"},
		// No Go name keeps these, so every layer uses the Go name's.
		{"address_line_1", "AddressLine1", "address_line1"},
		{"x_y", "XY", "xy"},
		{"sha_256", "Sha256", "sha256"},
		// GORM reads an accented letter inside a word as it is.
		{"naïve", "Naïve", "naïve"},
	} {
		f, err := parseField(tc.typed+":string", "place", nil)
		if err != nil {
			t.Errorf("parseField(%s) error = %v", tc.typed, err)
			continue
		}
		if f.GoName != tc.goName || f.JSONName != tc.name {
			t.Errorf("%s: Go name %s, name %s; want %s, %s", tc.typed, f.GoName, f.JSONName, tc.goName, tc.name)
		}
	}
}

func TestForeignKeyNamesAgree(t *testing.T) {
	for _, tc := range []struct{ typed, goName, name string }{
		{"author", "AuthorID", "author_id"},
		{"plan_b", "PlanBId", "plan_b_id"},
		{"home_url", "HomeURLId", "home_url_id"},
		{"line_1", "Line1ID", "line1_id"},
		{"x", "XId", "x_id"},
	} {
		f, err := parseField(tc.typed+":belongs_to:Target", "place", nil)
		if err != nil {
			t.Errorf("parseField(%s) error = %v", tc.typed, err)
			continue
		}
		if f.fkGoName() != tc.goName || f.fkJSONName() != tc.name {
			t.Errorf("%s: foreign key %s, name %s; want %s, %s", tc.typed, f.fkGoName(), f.fkJSONName(), tc.goName, tc.name)
		}
	}
}

// Every accepted name has one spelling: the wire, the column and what the
// frontend and the CHECK constraint are rendered from are the same, for a
// scalar and for a foreign key. It is the column GORM gives toPascal's name,
// which the model had before #470: another would leave a scaffolded app's data
// behind. The segments are the ones that run together.
func TestEveryFieldNameHasOneSpelling(t *testing.T) {
	segments := []string{"id", "url", "api", "http", "https", "ip", "ui", "uid", "uuid", "utf8", "json", "urls", "ids", "a", "b", "x", "s", "1", "2", "42", "v4", "4k", "line", "name", "ID", "URL", "APIs", "Name"}
	rng := rand.New(rand.NewSource(470)) // #nosec G404 -- reproducible test input
	check := func(typed, before, goName, name string) {
		if wireName(goName) != name || columnName(goName) != name {
			t.Errorf("%s: Go name %s is %s on the wire, %s in the database and %s in the form", typed, goName, wireName(goName), columnName(goName), name)
		}
		if column := columnName(before); column != name {
			t.Errorf("%s: column %s was %s", typed, name, column)
		}
	}
	accepted := 0
	for range 20000 {
		parts := make([]string, 1+rng.Intn(4))
		for i := range parts {
			parts[i] = segments[rng.Intn(len(segments))]
		}
		typed := strings.Join(parts, []string{"_", "", "-"}[rng.Intn(3)])
		if f, err := parseField(typed+":string", "place", nil); err == nil {
			accepted++
			check(typed, toPascal(typed), f.GoName, f.JSONName)
		} else if strings.Contains(err.Error(), "in the database") {
			t.Errorf("no spelling for %s: %v", typed, err)
		}
		if f, err := parseField(typed+":belongs_to:Target", "place", nil); err == nil {
			check(typed+" foreign key", toPascal(typed)+"ID", f.fkGoName(), f.fkJSONName())
		}
	}
	if accepted < 5000 {
		t.Fatalf("only %d names were accepted: the sweep checks too little", accepted)
	}
}

// Two CLI names that are one Go field, or the primary key, are refused.
func TestCollapsedFieldNamesAreRefused(t *testing.T) {
	for _, tc := range []struct {
		specs []string
		want  string
	}{
		{[]string{"line1:string", "line_1:string"}, `duplicate field "line1" (from "line_1")`},
		{[]string{"x_y:int", "xy:int"}, `duplicate field "xy"`},
		{[]string{"plan_b:belongs_to:Plan", "plan_b_id:uint"}, `duplicate field "plan_b_id"`},
		{[]string{"i_d:string"}, `field "i_d" conflicts with the model's generated id`},
	} {
		_, err := parseFields(tc.specs, "place")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("parseFields(%v) error = %v, want it to contain %q", tc.specs, err, tc.want)
		}
	}
}

// GORM lowercases ASCII letters only, so some names have no spelling that is one
// name in the API and the database. A field with a column is refused; one
// without is not.
func TestNonASCIIFieldNames(t *testing.T) {
	for _, spec := range []string{
		"édition:string", "date_édition:string", "café:string", "café_au_lait:string", "écrivain:belongs_to:Author", "écrivain:one_to_one:Author",
	} {
		_, err := parseField(spec, "place", nil)
		if err == nil || !strings.Contains(err.Error(), "spell it with ASCII letters") {
			t.Errorf("parseField(%s) error = %v, want it refused for its spelling", spec, err)
		}
	}
	for _, spec := range []string{"étiquettes:many_to_many:Tag", "éditions:has_many:Edition"} {
		if _, err := parseField(spec, "place", nil); err != nil {
			t.Errorf("parseField(%s) error = %v, want it accepted: it has no column", spec, err)
		}
	}
}

// What the model's tags state outright keeps the name as typed: renaming a join
// table or a storage prefix would lose the rows and files under the old one.
func TestStatedNamesKeepTheTypedSpelling(t *testing.T) {
	fields, err := parseFields([]string{"photo_1:image", "tag_2:many_to_many:Tag"}, "place")
	if err != nil {
		t.Fatal(err)
	}
	if got := fields[0].storageTag("place"); got != `storage:"prefix=place/photo_1/"` {
		t.Errorf("storage tag = %s", got)
	}
	if got := fields[1].joinTable("place"); got != "place_tag_2" {
		t.Errorf("join table = %s", got)
	}
}

// The CHECK names the column GORM creates, so the table can be created and the
// range holds.
func TestCheckConstraintNamesTheColumn(t *testing.T) {
	fields, err := parseFields([]string{"x_y:int:min=0,max=10"}, "place")
	if err != nil {
		t.Fatal(err)
	}
	if want := "check:xy >= 0 AND xy <= 10"; fields[0].GoName != "XY" || !strings.Contains(fields[0].gormTag(), want) {
		t.Fatalf("%s %q, want XY with %q", fields[0].GoName, fields[0].gormTag(), want)
	}
	type place struct {
		ID uint `gorm:"primaryKey"`
		XY int  `gorm:"check:xy >= 0 AND xy <= 10"`
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "check.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&place{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&place{XY: 11}).Error; err == nil {
		t.Fatal("11 must violate the check constraint")
	}
	if err := db.Create(&place{XY: 10}).Error; err != nil {
		t.Fatalf("10 is inside the range: %v", err)
	}
}

func TestRenameNotes(t *testing.T) {
	fields, err := parseFields([]string{
		"title:string", "url_id:string", "address_line_1:string",
		"author:belongs_to:User", "line_1:belongs_to:Line", "tag_2:many_to_many:Tag",
	}, "place")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`field "address_line_1" is named "address_line1" in the API, the forms and the database`,
		`field "line_1" is named "line1_id" in the API, the forms and the database`,
	}
	if got := renameNotes(fields); !slices.Equal(got, want) {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

// The model, the pages and the output of make resource use the one name.
func TestGenerateUsesOneFieldName(t *testing.T) {
	workDir := t.TempDir()
	if err := scaffold.Generate(context.Background(), scaffold.Options{
		Name: "demo", Database: "sqlite", WorkDir: workDir, Stdout: ioDiscard{},
	}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	appDir := filepath.Join(workDir, "demo")
	opts := Options{
		WorkDir:   appDir,
		Name:      "Place",
		Fields:    []string{"address_line_1:string:required", "url_id:string"},
		skipAtlas: true,
	}
	const note = `note: field "address_line_1" is named "address_line1"`
	for _, dryRun := range []bool{true, false} {
		stdout := new(bytes.Buffer)
		opts.DryRun, opts.Stdout = dryRun, stdout
		if err := Generate(context.Background(), opts); err != nil {
			t.Fatalf("Generate(dry run %v) error = %v", dryRun, err)
		}
		if !strings.Contains(stdout.String(), note) || strings.Contains(stdout.String(), `field "url_id"`) {
			t.Errorf("dry run %v: output = %s, want one note: %s", dryRun, stdout, note)
		}
	}

	model, err := os.ReadFile(filepath.Join(appDir, "internal", "place", "place.go")) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"AddressLine1 ", "UrlID "} {
		if !strings.Contains(string(model), want) {
			t.Errorf("model has no %s:\n%s", want, model)
		}
	}
	pages, err := filepath.Glob(filepath.Join(appDir, "frontend", "src", "place*", "*.tsx"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("no pages: %v", err)
	}
	for _, page := range pages {
		content, err := os.ReadFile(page) // #nosec G304 -- test temp dir
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "address_line_1") {
			t.Errorf("%s has the typed name address_line_1", filepath.Base(page))
		}
		for _, want := range []string{"address_line1", "url_id"} {
			if !strings.Contains(string(content), want) {
				t.Errorf("%s has no %s", filepath.Base(page), want)
			}
		}
	}
}
