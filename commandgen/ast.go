package commandgen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/gombit-dev/gombit/internal/goedit"
	"github.com/gombit-dev/gombit/internal/goimport"
)

const registerCommandsName = "RegisterCommands"

// AddImportAndRegister adds importPath and `<pkg>.RegisterCommands(root)` next
// to an existing `*.RegisterCommands(root)` call, or immediately after
// `cli.NewRoot`. The call is passed the root command the file has there,
// whatever it is named; see goedit.File.Register for which place is chosen.
// Idempotent; an import the file aliases is used by its alias. A package name
// the file cannot import, because it is predeclared or another import has it,
// is refused. `cli.Execute` is not a registration point.
func AddImportAndRegister(src []byte, importPath, pkgName string) ([]byte, error) {
	if strings.TrimSpace(importPath) == "" || !isGoIdent(pkgName) {
		return nil, fmt.Errorf("commandgen: invalid import %q package %q", importPath, pkgName)
	}
	file, err := goedit.Parse(gombitMainRel, src)
	if err != nil {
		return nil, fmt.Errorf("commandgen: %w", err)
	}
	local, err := goimport.Add(file, importPath, pkgName)
	if err != nil {
		return nil, fmt.Errorf("commandgen: %w", err)
	}
	if err := file.Register(goedit.RootCommand(), importPath, local); err != nil {
		return nil, fmt.Errorf("commandgen: could not find where to register %s in %s: %w (a product.RegisterCommands(root) or root := cli.NewRoot(...) statement); import %q, call %s.%s with the root command yourself, and run this again",
			pkgName, gombitMainRel, err, importPath, local, registerCommandsName)
	}
	return source(file)
}

// AddCommandCall appends `cli.AddCommand(root, <constructor>())` inside
// `func RegisterCommands` when it is not already present, with the name that
// function has for its root command. Idempotent.
func AddCommandCall(src []byte, constructor string) ([]byte, error) {
	if !isExportedIdent(constructor) {
		return nil, fmt.Errorf("commandgen: invalid constructor %q", constructor)
	}
	file, err := goedit.Parse(commandsFileName, src)
	if err != nil {
		return nil, fmt.Errorf("commandgen: %w", err)
	}
	fn := registerCommandsFunc(file.AST)
	if fn == nil {
		return nil, fmt.Errorf("commandgen: no %s function in %s", registerCommandsName, commandsFileName)
	}
	if hasConstructorCall(fn.Body, constructor) {
		return src, nil
	}
	root := file.Param(goedit.RootCommand(), fn)
	if root == "" {
		return nil, fmt.Errorf("commandgen: %s in %s has no named *cli.Command parameter to add %s to", registerCommandsName, commandsFileName, constructor)
	}
	cliName, err := goimport.Add(file, "github.com/gombit-dev/gombit/cli", "cli")
	if err != nil {
		return nil, fmt.Errorf("commandgen: %w", err)
	}
	file.AppendStmt(fn.Body, fmt.Sprintf("%s.AddCommand(%s, %s())", cliName, root, constructor))
	return source(file)
}

func source(file *goedit.File) ([]byte, error) {
	src, err := file.Source()
	if err != nil {
		return nil, fmt.Errorf("commandgen: %w", err)
	}
	return src, nil
}

func registerCommandsFunc(file *ast.File) *ast.FuncDecl {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == registerCommandsName && fn.Body != nil {
			return fn
		}
	}
	return nil
}

func hasConstructorCall(block *ast.BlockStmt, constructor string) bool {
	if block == nil {
		return false
	}
	found := false
	ast.Inspect(block, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if ok && ident.Name == constructor {
			found = true
			return false
		}
		return true
	})
	return found
}

func countSelectorCalls(file *ast.File, pkgName, selName string) int {
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isSelectorCall(call, pkgName, selName) {
			count++
		}
		return true
	})
	return count
}

func isSelectorCall(call *ast.CallExpr, pkgName, selName string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != selName {
		return false
	}
	if pkgName == "" {
		return true
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == pkgName
}

// CountRegisterCalls reports how many `<pkg>.RegisterCommands(...)` calls appear in src.
func CountRegisterCalls(src []byte, pkgName string) (int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", src, 0)
	if err != nil {
		return 0, err
	}
	return countSelectorCalls(file, pkgName, registerCommandsName), nil
}

// CountConstructorCalls reports how many `Constructor()` calls appear in src.
func CountConstructorCalls(src []byte, constructor string) (int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, commandsFileName, src, 0)
	if err != nil {
		return 0, err
	}
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if ok && ident.Name == constructor {
			count++
		}
		return true
	})
	return count, nil
}
