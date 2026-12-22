package resourcegen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/field"
)

// tagsOf maps each struct field of the Go source to its tag. A tag that
// reflect cannot read in full fails the test.
func tagsOf(t *testing.T, src string) map[string]reflect.StructTag {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "src.go", src, 0)
	if err != nil {
		t.Fatalf("%v:\n%s", err, src)
	}
	tags := map[string]reflect.StructTag{}
	ast.Inspect(file, func(n ast.Node) bool {
		st, ok := n.(*ast.StructType)
		if !ok {
			return true
		}
		for _, f := range st.Fields.List {
			if f.Tag == nil || len(f.Names) == 0 {
				continue
			}
			raw, err := strconv.Unquote(f.Tag.Value)
			if err != nil {
				t.Fatal(err)
			}
			for rest := raw; rest != ""; {
				key, after, _ := strings.Cut(rest, ":")
				quoted, err := strconv.QuotedPrefix(after)
				if err != nil {
					t.Fatalf("%s: the value of %s is not a Go string: %s", f.Names[0].Name, key, raw)
				}
				if _, err := strconv.Unquote(quoted); err != nil {
					t.Fatalf("%s: the value of %s is not a Go string: %s", f.Names[0].Name, key, raw)
				}
				rest = strings.TrimSpace(after[len(quoted):])
			}
			tags[f.Names[0].Name] = reflect.StructTag(raw)
		}
		return true
	})
	return tags
}

// A backslash in a constraint reaches the model's reader as typed, with the
// rest of its tag (#471).
func TestModelTagKeepsBackslashes(t *testing.T) {
	patterns := []string{
		`^\d+$`, `^\D\w\W$`, `\n\r\t\f\v`, `\0`, `\x41`, `\\`, `[\w\-]`, `^é\.$`,
		`\^\$\.\*\+\?\(\)\[\]\{\}\|`,
	}
	for _, pattern := range patterns {
		fields, err := parseFields([]string{"code:string:required,max_length=8,regex=" + pattern}, "ticket")
		if err != nil {
			t.Fatalf("parseFields(%s) error = %v", pattern, err)
		}
		tags := tagsOf(t, "package p\ntype T struct {\n"+modelFieldLines(fields[0], "ticket")+"}\n")
		got, err := field.ParseConstraints(tags["Code"].Get("validate"))
		if err != nil {
			t.Fatal(err)
		}
		if got.Pattern != pattern || got.MaxLength != 8 {
			t.Errorf("%s: the model has pattern %q, max_length %d; want them as typed", pattern, got.Pattern, got.MaxLength)
		}
	}

	fields, err := parseFields([]string{`path:string:default=C:\temp`}, "ticket")
	if err != nil {
		t.Fatal(err)
	}
	tags := tagsOf(t, "package p\ntype T struct {\n"+modelFieldLines(fields[0], "ticket")+"}\n")
	if got := tags["Path"].Get("validate"); got != `default=C:\temp` {
		t.Errorf("validate = %q, want the default as typed", got)
	}
}

// gombit generate writes what the model's tag says into the DTO's tags, for a
// model written by hand too, whose tag may hold a back quote.
func TestDTOTagKeepsBackslashes(t *testing.T) {
	type Ticket struct {
		ID   uint   `gorm:"primaryKey"`
		Code string `gorm:"not null" validate:"max_length=8;pattern=^\\d+$"`
		Ref  string `pattern:"^\\w+$"`
		Mark string "validate:\"pattern=^`\\\\d$\""
		Kind string `validate:"enum=a\\b,c"`
	}
	res, err := buildModelResource(&Ticket{}, "resourcegen")
	if err != nil {
		t.Fatal(err)
	}
	src := string(mustFormatGo(renderModelDTOs(res)))
	_, body, ok := strings.Cut(src, "type "+res.createBodyType()+" struct")
	if !ok {
		t.Fatalf("no create body:\n%s", src)
	}
	tagsOf(t, src)
	body, _, _ = strings.Cut(body, "\n}")
	tags := tagsOf(t, "package p\ntype T struct"+body+"\n}\n")
	for _, tc := range []struct{ field, key, want string }{
		{"Code", "pattern", `^\d+$`},
		{"Code", "maxLength", "8"},
		{"Code", "doc", "Code"},
		{"Ref", "pattern", `^\w+$`},
		{"Mark", "pattern", "^`\\d$"},
		{"Kind", "enum", `a\b,c`},
	} {
		if got := tags[tc.field].Get(tc.key); got != tc.want {
			t.Errorf("%s %s = %q, want %q", tc.field, tc.key, got, tc.want)
		}
	}
}
