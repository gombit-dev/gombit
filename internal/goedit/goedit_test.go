package goedit

import (
	"errors"
	"go/ast"
	"testing"
)

func parse(t *testing.T, src string) *File {
	t.Helper()
	file, err := Parse("main.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func wantSource(t *testing.T, file *File, want string) {
	t.Helper()
	got, err := file.Source()
	if err != nil {
		t.Fatalf("Source() error = %v", err)
	}
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSourceWithoutEditsIsUnchanged(t *testing.T) {
	const src = "package main\nfunc main( ) { }\n"
	wantSource(t, parse(t, src), src)
}

func TestAddImport(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"none", "package main // the server\n\nfunc main() {}\n", "package main // the server\n\nimport (\n\t\"x/book\"\n)\n\nfunc main() {}\n"},
		{"one without parentheses", "package main\n\nimport \"x/app\" // the app\n\n// main runs.\nfunc main() {}\n", "package main\n\nimport (\n\t\"x/app\" // the app\n\t\"x/book\"\n)\n\n// main runs.\nfunc main() {}\n"},
		{"empty", "package main\n\nimport ()\n", "package main\n\nimport (\n\t\"x/book\"\n)\n"},
		{"comments", "package main\n\nimport (\n\t\"log\"\n\n\t// Features.\n\t\"x/app\" // the app\n\t// \"x/old\"\n)\n", "package main\n\nimport (\n\t\"log\"\n\n\t// Features.\n\t\"x/app\" // the app\n\t\"x/book\"\n\t// \"x/old\"\n)\n"},
		{"on one line", "package main\n\nimport (\"log\"; \"x/app\")\n", "package main\n\nimport (\n\t\"log\"\n\t\"x/app\"\n\t\"x/book\"\n)\n"},
		{"cgo", "package main\n\n// #include <a.h>\nimport \"C\"\n\nfunc main() {}\n", "package main\n\n// #include <a.h>\nimport \"C\"\n\nimport (\n\t\"x/book\"\n)\n\nfunc main() {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := parse(t, tc.src)
			file.AddImport("x/book")
			wantSource(t, file, tc.want)
		})
	}
}

func TestAppendArg(t *testing.T) {
	for _, tc := range []struct{ name, call, want string }{
		{"none", "f()", "f(new)"},
		{"none but a comment", "f( /* none */ )", "f(new /* none */)"},
		{"none on several lines", "f(\n\t\t// none yet\n\t)", "f(new) // none yet\n"},
		{"one line", "f(a, b)", "f(a, b, new)"},
		{"one line and a comment", "f(a /* a, first */)", "f(a /* a, first */, new)"},
		{"trailing comma on one line", "f(a, )", "f(a, new)"},
		{"several lines", "f(\n\t\ta,\n\t\tb,\n\t)", "f(\n\t\ta,\n\t\tb,\n\t\tnew,\n\t)"},
		{"several lines and comments", "f(\n\t\ta, // a, first\n\t\tb, // b\n\t\t// c,\n\t)", "f(\n\t\ta, // a, first\n\t\tb, // b\n\t\tnew,\n\t\t// c,\n\t)"},
		{"closed on the last argument's line", "f(a,\n\t\tb)", "f(a,\n\t\tb, new)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := parse(t, "package main\n\nfunc main() {\n\t"+tc.call+"\n}\n")
			if err := file.AppendArg(firstCall(file), "new"); err != nil {
				t.Fatal(err)
			}
			if tc.name == "none on several lines" {
				// How the printer lays out the leftover comment is its own.
				got, err := file.Source()
				if err != nil {
					t.Fatal(err)
				}
				if again := parse(t, string(got)); len(firstCall(again).Args) != 1 || len(again.AST.Comments) != 1 {
					t.Fatalf("got:\n%s", got)
				}
				return
			}
			wantSource(t, file, "package main\n\nfunc main() {\n\t"+tc.want+"\n}\n")
		})
	}
	file := parse(t, "package main\n\nfunc main() {\n\tf(a()...)\n}\n")
	if err := file.AppendArg(firstCall(file), "new"); !errors.Is(err, ErrSpread) {
		t.Fatalf("AppendArg() error = %v, want ErrSpread", err)
	}
}

func firstCall(file *File) *ast.CallExpr {
	var call *ast.CallExpr
	ast.Inspect(file.AST, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && call == nil {
			call = c
		}
		return call == nil
	})
	return call
}

func TestAppendStmt(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"empty", "{}", "{\n\tf()\n}"},
		{"a comment", "{\n\t// Commands go here.\n}", "{\n\t// Commands go here.\n\tf()\n}"},
		{"comments", "{\n\ta() // a\n\t// the end\n}", "{\n\ta() // a\n\tf()\n\t// the end\n}"},
		{"one line", "{ a() /* a */ }", "{\n\ta() /* a */\n\tf()\n}"},
		{"a return", "{\n\ta()\n\t// Done.\n\treturn\n}", "{\n\ta()\n\tf()\n\t// Done.\n\treturn\n}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := parse(t, "package main\n\nfunc main() "+tc.body+"\n")
			file.AppendStmt(file.AST.Decls[0].(*ast.FuncDecl).Body, "f()")
			wantSource(t, file, "package main\n\nfunc main() "+tc.want+"\n")
		})
	}
}
