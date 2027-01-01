package resourcegen

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jinzhu/inflection"
)

var goKeywords = map[string]struct{}{
	"break": {}, "case": {}, "chan": {}, "const": {}, "continue": {},
	"default": {}, "defer": {}, "else": {}, "fallthrough": {}, "for": {},
	"func": {}, "go": {}, "goto": {}, "if": {}, "import": {}, "interface": {},
	"map": {}, "package": {}, "range": {}, "return": {}, "select": {},
	"struct": {}, "switch": {}, "type": {}, "var": {},
}

var reservedPackages = map[string]struct{}{
	"platform": {}, "cmd": {}, "config": {}, "database": {}, "frontend": {},
	"internal": {}, "main": {}, "testdata": {}, "vendor": {}, "commands": {},
	"web": {}, "product": {},
}

var reservedFields = map[string]struct{}{
	"id": {}, "created_at": {}, "updated_at": {}, "deleted_at": {},
}

// sqlCheckReserved are identifiers that SQLite, PostgreSQL, or MySQL will not
// accept unquoted inside a CHECK expression. GORM inserts the check as raw
// SQL. Backticks parse on SQLite and MySQL and fail on PostgreSQL; double
// quotes parse on SQLite and PostgreSQL and are string literals on MySQL
// without ANSI_QUOTES. A bounded column with one of these names is rejected
// before migrate. The same name without min or max is still a column.
var sqlCheckReserved = map[string]struct{}{
	"add": {}, "all": {}, "alter": {}, "and": {}, "as": {}, "asc": {},
	"between": {}, "by": {}, "case": {}, "cast": {}, "check": {}, "collate": {},
	"column": {}, "constraint": {}, "create": {}, "cross": {}, "current_date": {},
	"current_time": {}, "current_timestamp": {}, "current_user": {}, "default": {},
	"delete": {}, "desc": {}, "distinct": {}, "drop": {}, "else": {}, "end": {},
	"except": {}, "exists": {}, "false": {}, "fetch": {}, "for": {}, "foreign": {},
	"from": {}, "full": {}, "grant": {}, "group": {}, "having": {}, "in": {},
	"index": {}, "inner": {}, "insert": {}, "intersect": {}, "into": {}, "is": {},
	"join": {}, "key": {}, "leading": {}, "left": {}, "like": {}, "limit": {},
	"not": {}, "null": {}, "offset": {}, "on": {}, "or": {}, "order": {},
	"outer": {}, "primary": {}, "references": {}, "right": {}, "select": {},
	"set": {}, "table": {}, "then": {}, "to": {}, "trailing": {}, "true": {},
	"union": {}, "unique": {}, "update": {}, "user": {}, "using": {}, "values": {},
	"when": {}, "where": {}, "window": {}, "with": {},
}

// reservedQueryFields are the query keys the generated list handler owns for its
// declared list-query surface: pagination plus the admin-aligned search /
// ordering params (#260) and the aggregate param (#272). A resource field
// claiming one of these would be emitted as a second list-input struct field
// with a duplicate `query` tag (e.g. a filterable `page`), so the name is
// rejected at parse time — the same upfront treatment reservedFields gives the
// model's id and timestamp columns.
var reservedQueryFields = map[string]struct{}{
	"page": {}, "per_page": {}, "search": {}, "ordering": {}, "aggregate": {},
}

// ResourceName is the derived identifiers for one generated feature-package.
type ResourceName struct {
	Input       string
	TypeName    string
	Package     string
	FileBase    string
	PluralSnake string
	HTTPPath    string
	Tag         string
	Kebab       string
}

func parseResourceName(raw string) (ResourceName, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name is required")
	}
	if strings.ContainsAny(raw, `/\`) || strings.Contains(raw, "..") {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name %q must be a single identifier", raw)
	}
	for _, r := range raw {
		if unicode.IsSpace(r) {
			return ResourceName{}, fmt.Errorf("resourcegen: resource name %q must not contain whitespace", raw)
		}
		if !isASCIILetterOrDigit(r) && r != '_' && r != '-' {
			return ResourceName{}, fmt.Errorf("resourcegen: resource name %q contains invalid character %q (only ASCII letters, digits, \"_\", and \"-\" are allowed)", raw, string(r))
		}
	}
	first, _ := utf8.DecodeRuneInString(strings.TrimLeft(raw, "_-"))
	if first == utf8.RuneError || unicode.IsDigit(first) {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name %q must start with a letter", raw)
	}

	typeName := toPascal(raw)
	if typeName == "" || !isExportedIdent(typeName) {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name %q is not a valid exported Go type", raw)
	}
	pkg := toSnake(typeName)
	if _, reserved := reservedPackages[pkg]; reserved {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name %q maps to reserved package %q", raw, pkg)
	}
	if _, kw := goKeywords[pkg]; kw {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name %q maps to Go keyword %q", raw, pkg)
	}
	if !isGoIdent(pkg) {
		return ResourceName{}, fmt.Errorf("resourcegen: resource name %q maps to invalid package %q", raw, pkg)
	}

	plural := pluralizeSnake(pkg)
	kebab := strings.ReplaceAll(plural, "_", "-")
	return ResourceName{
		Input:       raw,
		TypeName:    typeName,
		Package:     pkg,
		FileBase:    pkg,
		PluralSnake: plural,
		HTTPPath:    "/" + kebab,
		Tag:         toPascal(plural),
		Kebab:       kebab,
	}, nil
}

// resourceNameFromDir is the names of a resource already on disk, from its
// feature directory. The directory is the package name, so the package and the
// path derived from it are exact. TypeName is a guess, because more than one
// type maps to the same directory: a caller that needs it has to read it from
// the resource's own files.
func resourceNameFromDir(dir string) (ResourceName, error) {
	name, err := parseResourceName(dir)
	if err != nil {
		return ResourceName{}, err
	}
	// Going through the guessed type can change the package: url_id is URLID,
	// whose package is urlid.
	name.Package = dir
	name.FileBase = dir
	name.PluralSnake = pluralizeSnake(toSnake(dir))
	name.Kebab = strings.ReplaceAll(name.PluralSnake, "_", "-")
	name.HTTPPath = httpPathOfDir(dir)
	name.Tag = toPascal(name.PluralSnake)
	return name, nil
}

// httpPathOfDir is the path that the resource in the feature directory dir
// serves. Unlike resourceNameFromDir, it also answers for a reserved name.
func httpPathOfDir(dir string) string {
	return "/" + strings.ReplaceAll(pluralizeSnake(toSnake(dir)), "_", "-")
}

func toPascal(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "-", "_")
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "_") {
		r, size := utf8.DecodeRuneInString(s)
		return string(unicode.ToUpper(r)) + s[size:]
	}
	parts := strings.Split(s, "_")
	var b strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		switch strings.ToLower(part) {
		case "id":
			b.WriteString("ID")
		case "url":
			b.WriteString("URL")
		default:
			r, size := utf8.DecodeRuneInString(part)
			b.WriteRune(unicode.ToUpper(r))
			b.WriteString(strings.ToLower(part[size:]))
		}
	}
	return b.String()
}

func toSnake(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "-", "_")
	if s == "" {
		return ""
	}
	if strings.Contains(s, "_") {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prevUpper := unicode.IsUpper(runes[i-1])
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if !prevUpper || nextLower {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// pluralizeSnake pluralizes a snake_case identifier using GORM's inflection
// library — the same pluralizer GORM's default NamingStrategy applies to derive
// a table name (inflection.Plural(toDBName(struct))). Sharing one source keeps
// the generated route surface (and TS client method names) in agreement with
// the schema for irregular nouns: Mouse -> /mice (table mice), Person ->
// /people (table people), Analysis -> /analyses (table analyses). See #225.
func pluralizeSnake(snake string) string {
	if snake == "" {
		return "s"
	}
	return inflection.Plural(snake)
}

// isASCIILetterOrDigit reports whether r is an ASCII letter or digit.
// Unlike unicode.IsLetter/IsDigit, this rejects non-ASCII letters and digits
// ("é", full-width "１"): a resource name becomes both a Go package name and
// an import path segment (internal/<pkg>), and while Go package names may be
// Unicode, Go import paths may not. Accepting a rune here that later fails
// import-path validation lets `make resource` write the whole feature tree,
// edit main.go and database.go, and only fail deep inside makemigrations —
// after which the tree no longer compiles and every later `make resource`
// is wedged on the same invalid model (issue #217).
func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isGoIdent(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

// isUsableIdent reports whether name is both a syntactically valid Go
// identifier and not a reserved keyword. isGoIdent alone accepts "map",
// "type", "select", and every other keyword — fine for comparisons, but not
// for a position the compiler requires an identifier: a package clause
// (`package map`), a package name, or an import alias (`import map "..."`)
// all fail to parse. Anything checked against goKeywords already (the
// resource-name package derivation above) should use this instead of
// isGoIdent alone.
func isUsableIdent(name string) bool {
	if !isGoIdent(name) {
		return false
	}
	_, keyword := goKeywords[name]
	return !keyword
}

func isExportedIdent(name string) bool {
	if !isGoIdent(name) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}
