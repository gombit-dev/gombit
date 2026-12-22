package goimport

import (
	"bytes"
	"errors"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mainRel = "cmd/server/main.go"

// add runs Add on src and returns the local name and the edited source.
func add(t *testing.T, src, importPath, name string) (string, string, error) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, mainRel, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	local, err := Add(file, mainRel, importPath, name)
	var buf bytes.Buffer
	if ferr := format.Node(&buf, fset, file); ferr != nil {
		t.Fatalf("format: %v", ferr)
	}
	return local, buf.String(), err
}

func wantNameError(t *testing.T, err error, taken string) {
	t.Helper()
	var name *NameError
	if !errors.As(err, &name) {
		t.Fatalf("error = %v, want a *NameError containing %q", err, taken)
	}
	if !strings.Contains(name.Error(), taken) {
		t.Fatalf("error = %q, want it to contain %q", name, taken)
	}
}

func TestAddRefusesATakenName(t *testing.T) {
	const src = `package main

import (
	"log"
	"os/signal"

	"github.com/danielgtaylor/huma/v2"
	"github.com/example/go-mailer"
	"gopkg.in/yaml.v3"
	applog "github.com/example/other"
)
`
	for _, tc := range []struct{ name, taken string }{
		{"log", `imports "log"`},
		{"signal", `imports "os/signal"`},
		{"huma", `imports "github.com/danielgtaylor/huma/v2"`},
		{"mailer", `imports "github.com/example/go-mailer"`},
		{"yaml", `imports "gopkg.in/yaml.v3"`},
		{"applog", `imports "github.com/example/other"`},
		{"error", "predeclared"},
		{"nil", "predeclared"},
		{"string", "predeclared"},
		{"copy", "predeclared"},
		{"init", "does not allow"},
		{"_", "does not allow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, got, err := add(t, src, "example.com/demo/internal/"+tc.name, tc.name)
			wantNameError(t, err, tc.taken)
			if strings.Contains(got, "example.com/demo") {
				t.Fatalf("the refused import was added:\n%s", got)
			}
		})
	}
	// Names that only look like one: an import's alias leaves its own name
	// free, and the version of a module path is not a package name.
	for _, name := range []string{"other", "v2", "book"} {
		if _, _, err := add(t, src, "example.com/demo/internal/"+name, name); err != nil {
			t.Errorf("Add(%s) error = %v, want nil", name, err)
		}
	}
}

func TestAddKeepsAnExistingImport(t *testing.T) {
	for _, tc := range []struct{ name, src, pkg, want string }{
		{"plain", "import \"example.com/demo/internal/book\"", "book", "book"},
		{"aliased beside the name it avoids", "import (\n\tapplog \"example.com/demo/internal/log\"\n\t\"log\"\n)", "log", "applog"},
		// Not a name Add would import today; the file that has it builds.
		{"predeclared", "import \"example.com/demo/internal/copy\"", "copy", "copy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package main\n\n" + tc.src + "\n"
			local, got, err := add(t, src, "example.com/demo/internal/"+tc.pkg, tc.pkg)
			if err != nil {
				t.Fatalf("Add() error = %v", err)
			}
			if local != tc.want {
				t.Fatalf("Add() = %q, want %q", local, tc.want)
			}
			if got != src {
				t.Fatalf("the file changed:\n%s", got)
			}
		})
	}
}

// A blank import names nothing, so the package is imported again, by name.
func TestAddBesideABlankImport(t *testing.T) {
	local, got, err := add(t, "package main\n\nimport _ \"example.com/demo/internal/book\"\n", "example.com/demo/internal/book", "book")
	if err != nil || local != "book" {
		t.Fatalf("Add() = %q, %v, want book", local, err)
	}
	if strings.Count(got, "example.com/demo/internal/book") != 2 {
		t.Fatalf("want a second, named import:\n%s", got)
	}
}

func TestCheck(t *testing.T) {
	const imports = "package main\n\nimport \"example.com/demo/internal/item\"\n\n"
	for _, tc := range []struct {
		name    string
		src     string
		sibling string
		taken   string // "" when the import can be used
	}{
		{name: "used at the top level of main", src: "func main() {\n\titem.Register(app)\n}\n"},
		{name: "hidden by a variable", src: "func main() {\n\titem, err := load()\n\titem.Register(app)\n}\n", taken: "a local item"},
		{name: "hidden by a parameter", src: "func run(item *App) {\n\titem.Register(app)\n}\n", taken: "a local item"},
		// Go scopes both of these out of the call's way, so they are no reason
		// to refuse an ordinary name.
		{name: "variable of an inner block", src: "func main() {\n\tif item := first(); item != nil {\n\t\titem.Print()\n\t}\n\titem.Register(app)\n}\n"},
		{name: "variable of another function", src: "func show() {\n\titem := first()\n\titem.Print()\n}\n\nfunc main() {\n\titem.Register(app)\n}\n"},
		{name: "declared in the file", src: "func item() {}\n\nfunc main() {\n\titem.Register(app)\n}\n", taken: "the file declares item"},
		{name: "declared in another file", src: "func main() {\n\titem.Register(app)\n}\n", sibling: "package main\n\nvar item = 1\n", taken: "cmd/server/other.go declares item"},
		{name: "a method in another file", src: "func main() {\n\titem.Register(app)\n}\n", sibling: "package main\n\ntype t int\n\nfunc (t) item() {}\n"},
		{name: "declared in another package's file", src: "func main() {\n\titem.Register(app)\n}\n", sibling: "package main_test\n\nvar item = 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.sibling != "" {
				if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte(tc.sibling), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := Check(dir, mainRel, []byte(imports+tc.src), "example.com/demo/internal/item", "item", "Register")
			if tc.taken == "" {
				if err != nil {
					t.Fatalf("Check() error = %v, want nil", err)
				}
				return
			}
			wantNameError(t, err, tc.taken)
		})
	}
}

// A type the edit names is checked like a call: internal/platform's
// AutoMigrate(db) hides a package db.
func TestCheckResolvesATypeReference(t *testing.T) {
	const src = `package platform

import (
	"example.com/demo/internal/db"
	"github.com/gombit-dev/gombit/database"
)

func AutoMigrate(db *database.DB) error {
	return db.AutoMigrate(&db.Db{})
}
`
	err := Check(t.TempDir(), "internal/platform/database.go", []byte(src), "example.com/demo/internal/db", "db", "Db")
	wantNameError(t, err, "a local db")
}
