package resourcegen

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm/schema"
)

// A field has one name outside Go: the wire name gombit generate derives from
// the model's Go field name, which is also the column GORM derives from it.
// The form, the list page, the CHECK constraint and the API all use it, so it
// is derived here, from the Go name, and never from the CLI spelling, which a
// Go name does not always keep (#470): address_line_1 is AddressLine1, whose
// name is address_line1.
//
// wireName and columnName split a run of capitals differently. GORM knows the
// common initialisms, so it reads URLID as url_id where wireName reads urlid.
// The Go name is chosen so that they agree.

// wireName is the API's name for a model field (modelField.jsonName).
func wireName(goName string) string { return toSnake(goName) }

// columnName is the column GORM gives a model field.
func columnName(goName string) string {
	return schema.NamingStrategy{}.ColumnName("", goName)
}

// fieldGoName is the Go name of a CLI field: toPascal's, unless the wire and
// the column would read it differently. Then it is respelled after the column
// (url_id is UrlID, webURLs is WebUrls), which so keeps its name in an app that
// has one: a renamed column loses its data. It falls back to toPascal's name,
// for checkOneName to refuse if the field has a column.
func fieldGoName(raw string) string {
	goName := toPascal(raw)
	column := columnName(goName)
	for _, name := range []string{goName, titleSegments(column, true), titleSegments(column, false)} {
		if namesAgree(name) {
			return name
		}
	}
	return goName
}

// foreignKeyGoName is the Go name of the foreign key of the association
// goName: goName+"ID", or goName+"Id" where the capitals would run together
// (PlanB's PlanBID is plan_bid on the wire). GORM pairs either with the
// association.
func foreignKeyGoName(goName string) string {
	if name := goName + "ID"; namesAgree(name) {
		return name
	}
	return goName + "Id"
}

// renameNotes describes each field whose name is not the one typed, which a
// caller of the API would otherwise look for.
func renameNotes(fields []Field) []string {
	var notes []string
	for _, f := range fields {
		if !f.inDTO() {
			continue
		}
		typed, name := toSnake(f.Name), f.JSONName
		if f.isRelation() {
			typed, name = typed+"_id", f.fkJSONName()
		}
		if name != typed {
			notes = append(notes, fmt.Sprintf("field %q is named %q in the API, the forms and the database", f.Name, name))
		}
	}
	return notes
}

// checkOneName refuses a field typed as name whose column, goName's, no
// spelling makes the API's name. GORM lowercases and splits ASCII letters only,
// so édition's column is Édition, and café's is not valid UTF-8.
func checkOneName(name, goName string) error {
	if namesAgree(goName) {
		return nil
	}
	return fmt.Errorf("resourcegen: field name %q would be %q in the API and %q in the database (GORM reads capitals in ASCII letters only); spell it with ASCII letters", name, wireName(goName), columnName(goName))
}

func namesAgree(goName string) bool {
	return isExportedIdent(goName) && wireName(goName) == columnName(goName)
}

// titleSegments is a snake_case name in PascalCase with each segment's first
// letter alone in capitals, so that no two run together. lastID keeps a final
// id segment as Go spells it, ID.
func titleSegments(snake string, lastID bool) string {
	segments := strings.Split(snake, "_")
	var b strings.Builder
	for i, segment := range segments {
		if segment == "" {
			continue
		}
		if lastID && i == len(segments)-1 && segment == "id" {
			b.WriteString("ID")
			continue
		}
		r, size := utf8.DecodeRuneInString(segment)
		b.WriteRune(unicode.ToUpper(r))
		b.WriteString(segment[size:])
	}
	return b.String()
}
