package resourcegen

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/gombit-dev/gombit/internal/goedit"
	"github.com/gombit-dev/gombit/internal/goimport"
	"github.com/gombit-dev/gombit/migrations"
)

// AddImportAndRegister adds `importPath` and `<pkg>.Register(app)` next to an
// existing `*.Register(app)` call (the scaffold's product.Register) or, if
// none exists, immediately before `framework.Run(app)`, including the
// `if err := framework.Run(app); err != nil` form used by the app template.
// The call is passed the app the file has there, whatever it is named; see
// goedit.File.Register for which place is chosen. A file with none is refused.
// The edit is idempotent: a second call does not duplicate the import or the
// Register invocation, and an import the file aliases is used by its alias. A
// package name the file cannot import, because it is predeclared or another
// import has it, is refused.
func AddImportAndRegister(src []byte, importPath, pkgName string) ([]byte, error) {
	if strings.TrimSpace(importPath) == "" || !isGoIdent(pkgName) {
		return nil, fmt.Errorf("resourcegen: invalid import %q package %q", importPath, pkgName)
	}
	file, err := goedit.Parse(serverMainRel, src)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: %w", err)
	}
	local, err := goimport.Add(file, importPath, pkgName)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: %w", err)
	}
	if err := file.Register(goedit.App(), importPath, local); err != nil {
		return nil, fmt.Errorf("resourcegen: could not find where to register %s in %s: %w (a product.Register(app) or framework.Run(app) call, with the app in a variable); import %q, call %s.Register with the app yourself, and run this again",
			pkgName, serverMainRel, err, importPath, local)
	}
	return source(file)
}

// AddAutoMigrateModel adds `&<pkg>.<type>{}` to the AutoMigrate call in
// internal/platform and ensures importPath is imported. Idempotent, and
// refuses a package name as AddImportAndRegister does. A call that passes a
// slice is refused: no argument can follow it, and
// CollectAutoMigrateModels would not see the models in it.
func AddAutoMigrateModel(src []byte, importPath, pkgName, typeName string) ([]byte, error) {
	if strings.TrimSpace(importPath) == "" || !isGoIdent(pkgName) || !isExportedIdent(typeName) {
		return nil, fmt.Errorf("resourcegen: invalid AutoMigrate target %s.%s", pkgName, typeName)
	}
	file, err := goedit.Parse(platformDBRel, src)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: %w", err)
	}
	local, err := goimport.Add(file, importPath, pkgName)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: %w", err)
	}
	if err := addAutoMigrateArg(file, local, typeName); err != nil {
		return nil, err
	}
	return source(file)
}

func source(file *goedit.File) ([]byte, error) {
	src, err := file.Source()
	if err != nil {
		return nil, fmt.Errorf("resourcegen: %w", err)
	}
	return src, nil
}

// addAutoMigrateArg adds the model to one AutoMigrate call: the first that
// lists models already, or else the first it can be added to.
func addAutoMigrateArg(file *goedit.File, pkgName, typeName string) error {
	calls := autoMigrateCalls(file.AST)
	if len(calls) == 0 {
		return fmt.Errorf("resourcegen: %w in %s", errNoAutoMigrate, platformDBRel)
	}
	var target *ast.CallExpr
	listsModels := false
	for _, call := range calls {
		if hasAutoMigrateModel(call, pkgName, typeName) {
			return nil
		}
		lists := slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
			_, _, ok := parseAutoMigrateArg(arg)
			return ok
		})
		if !call.Ellipsis.IsValid() && (target == nil || lists && !listsModels) {
			target, listsModels = call, lists
		}
	}
	if target == nil {
		target = calls[0]
	}
	if err := file.AppendArg(target, "&"+pkgName+"."+typeName+"{}"); err != nil {
		return fmt.Errorf("resourcegen: cannot add &%s.%s{} to AutoMigrate in %s: %w, and gombit reads an app's models from the arguments; list them in the call, as &product.Product{}, and run this again",
			pkgName, typeName, platformDBRel, err)
	}
	return nil
}

// autoMigrateCalls are the calls of an AutoMigrate method in file. A function
// of an imported package (legacy.AutoMigrate(db)) takes no models.
func autoMigrateCalls(file *ast.File) []*ast.CallExpr {
	imports := importPathByName(file)
	var calls []*ast.CallExpr
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "AutoMigrate" {
			return true
		}
		if ident, ok := sel.X.(*ast.Ident); ok && imports[ident.Name] != "" {
			return true
		}
		calls = append(calls, call)
		return true
	})
	return calls
}

// errNoAutoMigrate is a platform database.go that calls no AutoMigrate
// method, as in an app whose schema comes from its migrations. The file then
// lists no models; a migration the app runs some other way (auth.Migrate, a
// helper in another file) is not visible in it.
var errNoAutoMigrate = errors.New("no AutoMigrate call")

// CollectAutoMigrateModels returns every `&pkg.Type{}` argument of AutoMigrate
// calls in src, resolved to import path + type name via the file's imports.
// Atlas migrate diff treats that slice as the entire desired schema, so callers
// must pass every registered model — not only the resource being generated.
func CollectAutoMigrateModels(src []byte) ([]migrations.Model, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, platformDBRel, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: parse %s: %w", platformDBRel, err)
	}
	pkgToImport := importPathByName(file)
	var models []migrations.Model
	seen := map[string]struct{}{}
	found := false
	var resolveErr error
	ast.Inspect(file, func(n ast.Node) bool {
		if resolveErr != nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel == nil || sel.Sel.Name != "AutoMigrate" {
			return true
		}
		found = true
		for _, arg := range call.Args {
			pkgName, typeName, ok := parseAutoMigrateArg(arg)
			if !ok {
				continue
			}
			importPath, ok := pkgToImport[pkgName]
			if !ok {
				resolveErr = fmt.Errorf("resourcegen: AutoMigrate argument &%s.%s{} has no matching import", pkgName, typeName)
				return false
			}
			key := importPath + "." + typeName
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			models = append(models, migrations.Model{ImportPath: importPath, TypeName: typeName})
		}
		return true
	})
	if resolveErr != nil {
		return nil, resolveErr
	}
	if !found {
		return nil, fmt.Errorf("resourcegen: %w in %s", errNoAutoMigrate, platformDBRel)
	}
	return models, nil
}

func importPathByName(file *ast.File) map[string]string {
	out := make(map[string]string, len(file.Imports))
	for _, imp := range file.Imports {
		if imp.Path == nil {
			continue
		}
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := ""
		if imp.Name != nil {
			name = imp.Name.Name
			if name == "_" || name == "." {
				continue
			}
		} else {
			slash := strings.LastIndex(path, "/")
			name = path[slash+1:]
		}
		out[name] = path
	}
	return out
}

func parseAutoMigrateArg(arg ast.Expr) (pkgName, typeName string, ok bool) {
	unary, ok := arg.(*ast.UnaryExpr)
	if !ok || unary.Op != token.AND {
		return "", "", false
	}
	lit, ok := unary.X.(*ast.CompositeLit)
	if !ok {
		return "", "", false
	}
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil {
		return "", "", false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", "", false
	}
	return ident.Name, sel.Sel.Name, true
}

func hasAutoMigrateModel(call *ast.CallExpr, pkgName, typeName string) bool {
	for _, arg := range call.Args {
		pkg, typ, ok := parseAutoMigrateArg(arg)
		if ok && pkg == pkgName && typ == typeName {
			return true
		}
	}
	return false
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

// CountRegisterCalls reports how many `<pkg>.Register(...)` calls appear in src.
func CountRegisterCalls(src []byte, pkgName string) (int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", src, 0)
	if err != nil {
		return 0, err
	}
	return countSelectorCalls(file, pkgName, "Register"), nil
}
