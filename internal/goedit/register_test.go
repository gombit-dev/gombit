package goedit

import (
	"errors"
	"go/ast"
	"strings"
	"testing"
)

const appImports = `package main

import (
	"database/sql"
	web "net/http"

	"github.com/gombit-dev/gombit/framework"

	"x/internal/platform"
	"x/internal/product"
	"example.com/metrics"
)

`

// TestRegister holds the functions of a main.go before and after x/internal/book
// is registered in it. In want, a line starting with + is the new one.
func TestRegister(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"beside a registration", `func main() {
	app, err := framework.New()
	product.Register(app)
+	book.Register(app)

	if err := framework.Run(app); err != nil {
	}
}`},
		{"a comment that ends the line", `func main() {
	app, _ := framework.New()
	product.Register(app) // products first
+	book.Register(app)
	_ = framework.Run(app)
}`},
		{"a block comment above run", `func main() {
	app, _ := framework.New()
+	book.Register(app)
	/* Serve
	   until stopped. */
	_ = framework.Run(app)
}`},
		{"comments above run", `func main() {
	app, _ := framework.New() // the app

	// Features go here.

+	book.Register(app)
	// Serve until stopped.
	if err := framework.Run(app); err != nil {
	}
}`},
		{"a comment below a registration", `func main() {
	app, _ := framework.New()
	product.Register(app)
+	book.Register(app)
	// metrics.Register(app)
	_ = framework.Run(app)
}`},
		{"after several", `func main() {
	app, _ := framework.New()
	product.Register(app)
	metrics.Register(app)
+	book.Register(app)
	_ = framework.Run(app)
}`},
		{"another name for the app", `func main() {
	server, _ := framework.New()
	product.Register(server)
+	book.Register(server)
	_ = framework.Run(server)
}`},
		{"a function of its own", `func registerFeatures(a *framework.App) {
	product.Register(a)
+	book.Register(a)
}

func main() {
	app, _ := framework.New()
	registerFeatures(app)
	_ = framework.Run(app)
}`},
		{"a function of its own below main", `func main() {
	app, _ := framework.New()
	registerFeatures(app)
	_ = framework.Run(app)
}

func registerFeatures(a *framework.App) {
	product.Register(a)
+	book.Register(a)
}`},
		{"a registration with other arguments", `func main() {
	app, _ := framework.New()
	product.Register(platform.Mailer(), app)
+	book.Register(app)
	_ = framework.Run(app)
}`},
		{"a registration that returns an error", `func setup(app *framework.App) error {
	if err := product.Register(app); err != nil {
		return err
	}
+	book.Register(app)
	return nil
}`},
		{"a returned registration", `func setup(app *framework.App) error {
+	book.Register(app)
	return product.Register(app)
}`},
		{"other Register functions", `func init() {
	sql.Register("other", nil)
}

func collect(c metrics.Collector) {
	metrics.Register(c)
}

func main() {
	app, _ := framework.New()
+	book.Register(app)
	_ = framework.Run(app)
}`},
		{"a conditional registration", `func main() {
	app, _ := framework.New()
	if platform.Debug() {
		metrics.Register(app)
	}
+	book.Register(app)
	_ = framework.Run(app)
}`},
		{"run in a block", `func main() {
	if app, err := framework.New(); err == nil {
		product.Register(app)
+		book.Register(app)
		_ = framework.Run(app)
	}
}`},
		{"run in a switch", `func main() {
	app, _ := framework.New()
	switch platform.Command() {
	case "serve":
+		book.Register(app)
		_ = framework.Run(app)
	}
}`},
		{"run in a function literal", `func main() {
	cmd := platform.Cmd(func() error {
		app, err := framework.New()
		if err != nil {
			return err
		}
		product.Register(app)
+		book.Register(app)
		return framework.Run(app)
	})
	cmd.Execute()
}`},
		{"run with a context", `func main() {
	app, _ := framework.New()
+	book.Register(app)
	_ = framework.RunContext(platform.Context(), app)
}`},
		{"a field", `type server struct{ app *framework.App }

func (s *server) routes() {
	product.Register(s.app)
+	book.Register(s.app)
}`},
		{"an app from another file, run", `func main() {
	app := newApp()
	product.Register(app)
+	book.Register(app)
	_ = framework.Run(app)
}`},
		{"an app from another file", `func main() {
	app := newApp()
	product.Register(app)
+	book.Register(app)
	serve(app)
}`},
		{"an app from a function of the file", `func newApp() (*framework.App, error) { return framework.New() }

func main() {
	app, _ := newApp()
	metrics.Register(app)
+	book.Register(app)
	serve(app)
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var src, want []string
			for _, line := range strings.Split(tc.want, "\n") {
				added, isNew := strings.CutPrefix(line, "+")
				if !isNew {
					src = append(src, line)
				}
				want = append(want, added)
			}
			file := parse(t, appImports+strings.Join(src, "\n")+"\n")
			if err := file.Register(App(), "x/internal/book", "book"); err != nil {
				t.Fatal(err)
			}
			got, err := file.Source()
			if err != nil {
				t.Fatal(err)
			}
			_, body, _ := strings.Cut(string(got), "\n)\n\n")
			if body != strings.Join(want, "\n")+"\n" {
				t.Fatalf("got:\n%s\nwant:\n%s", body, strings.Join(want, "\n"))
			}

			again := parse(t, string(got))
			if err := again.Register(App(), "x/internal/book", "book"); err != nil {
				t.Fatal(err)
			}
			wantSource(t, again, string(got))
		})
	}
}

func TestRegisterWithoutAPlace(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"no app", "func main() {}"},
		{"only another Register", "func init() {\n\tsql.Register(\"other\", nil)\n}"},
		{"a parameter of another type", "func routes(mux *web.ServeMux) {\n\tproduct.Register(mux)\n}"},
		{"a parameter of an unknown type", "func routes(mux web.Handler) {\n\tproduct.Register(mux)\n}"},
		{"an app that is not in a variable", "func main() {\n\tproduct.Register(platform.App())\n\t_ = framework.Run(platform.App())\n}"},
		{"only a conditional registration", "func setup(app *framework.App) {\n\tif platform.Debug() {\n\t\tproduct.Register(app)\n\t}\n}"},
		{"an app of the statement's own scope", "func main() {\n\tif app := newApp(); framework.Run(app) != nil {\n\t}\n}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := parse(t, appImports+tc.src+"\n")
			if err := file.Register(App(), "x/internal/book", "book"); !errors.Is(err, ErrNoRegistrationPoint) {
				src, _ := file.Source()
				t.Fatalf("Register() error = %v, want ErrNoRegistrationPoint\n%s", err, src)
			}
		})
	}
}

func TestRegisterCommands(t *testing.T) {
	const imports = "package main\n\nimport (\n\t\"github.com/gombit-dev/gombit/cli\"\n\t\"github.com/spf13/cobra\"\n\t\"x/internal/product\"\n)\n\n"
	for _, tc := range []struct{ name, src, want string }{
		{"after its creation", "func main() {\n\troot := cli.NewRoot(out, err) // the root\n\trun(root)\n}\n",
			"func main() {\n\troot := cli.NewRoot(out, err) // the root\n\tbook.RegisterCommands(root)\n\trun(root)\n}\n"},
		{"after a var", "func main() {\n\tvar cmd = cli.NewRoot(out, err)\n\trun(cmd)\n}\n",
			"func main() {\n\tvar cmd = cli.NewRoot(out, err)\n\tbook.RegisterCommands(cmd)\n\trun(cmd)\n}\n"},
		{"beside a registration", "func main() {\n\tcmd := cli.NewRoot(out, err)\n\tproduct.RegisterCommands(cmd) // products\n\trun(cmd)\n}\n",
			"func main() {\n\tcmd := cli.NewRoot(out, err)\n\tproduct.RegisterCommands(cmd) // products\n\tbook.RegisterCommands(cmd)\n\trun(cmd)\n}\n"},
		{"a cobra command", "func add(c *cobra.Command) {\n\tproduct.RegisterCommands(c)\n}\n",
			"func add(c *cobra.Command) {\n\tproduct.RegisterCommands(c)\n\tbook.RegisterCommands(c)\n}\n"},
		{"returned", "func root() *cli.Command {\n\treturn cli.NewRoot(out, err)\n}\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := parse(t, imports+tc.src)
			err := file.Register(RootCommand(), "x/internal/book", "book")
			if tc.want == "" {
				if !errors.Is(err, ErrNoRegistrationPoint) {
					t.Fatalf("Register() error = %v, want ErrNoRegistrationPoint", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantSource(t, file, imports+tc.want)
		})
	}
}

func TestParam(t *testing.T) {
	for _, tc := range []struct{ params, want string }{
		{"root *cli.Command", "root"},
		{"cmd *cobra.Command", "cmd"},
		{"name string, a, b *cli.Command", "a"},
		{"_ *cli.Command", ""},
		{"*cli.Command", ""},
		{"root *other.Command", ""},
		{"", ""},
	} {
		file := parse(t, "package main\n\nimport (\n\t\"github.com/gombit-dev/gombit/cli\"\n\t\"github.com/spf13/cobra\"\n\t\"x/other\"\n)\n\nfunc RegisterCommands("+tc.params+") {}\n")
		fn := file.AST.Decls[1].(*ast.FuncDecl)
		if got := file.Param(RootCommand(), fn); got != tc.want {
			t.Errorf("Param(%s) = %q, want %q", tc.params, got, tc.want)
		}
	}
}
