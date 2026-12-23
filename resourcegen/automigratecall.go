package resourcegen

import (
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"slices"

	"github.com/gombit-dev/gombit/internal/goedit"
)

// addAutoMigrateArg adds the model to the AutoMigrate calls migrateTargets
// chooses, unless one has it.
func addAutoMigrateArg(file *goedit.File, pkgName, typeName string) error {
	funcs := findMigrateFuncs(file)
	found := false
	for _, fn := range funcs {
		for _, c := range fn.calls {
			if hasAutoMigrateModel(c.call, pkgName, typeName) {
				return nil
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("resourcegen: %w in %s", errNoAutoMigrate, platformDBRel)
	}
	for _, call := range migrateTargets(file, funcs) {
		if err := file.AppendArg(call, "&"+pkgName+"."+typeName+"{}"); err != nil {
			return fmt.Errorf("resourcegen: cannot add &%s.%s{} to AutoMigrate in %s: %w, and gombit reads an app's models from the arguments; list them in the call, as &product.Product{}, and run this again",
				pkgName, typeName, platformDBRel, err)
		}
	}
	return nil
}

// migrateFunc is a top-level declaration of database.go: the AutoMigrate calls
// in it, and the functions of the file it uses.
type migrateFunc struct {
	calls []migrateCall
	uses  []funcUse
}

type migrateCall struct {
	call *ast.CallExpr
	// on is the source of what the method is called on: db.
	on string
	// conditional is set for a call inside an if, a loop, a switch or a
	// select, which may not run when its function does.
	conditional bool
}

type funcUse struct {
	fn          *migrateFunc
	conditional bool
}

// migrateTargets are the calls to add a model to. It has to be migrated
// whenever the app is, in the database the app uses, and a call that is not
// the one for that leaves the app without a table and says nothing. So they
// are, in the first of these that has any:
//
//  1. the calls func AutoMigrate, which cmd/server runs, always makes;
//  2. those of the functions it always calls;
//  3. every call it can reach, conditional or not;
//  4. the calls the file's functions always make;
//  5. every call.
//
// Where the calls always run, one for each thing a function calls the method
// on is enough: the one that lists models, or the first.
func migrateTargets(file *goedit.File, funcs []*migrateFunc) []*ast.CallExpr {
	var always, reached []*migrateFunc
	for i, decl := range file.AST.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "AutoMigrate" {
			always = reach(funcs[i], false)
			reached = reach(funcs[i], true)
		}
	}
	if len(always) > 0 {
		if calls := unconditional(always[:1]); len(calls) > 0 {
			return calls
		}
	}
	if calls := unconditional(always); len(calls) > 0 {
		return calls
	}
	if calls := allCalls(reached); len(calls) > 0 {
		return calls
	}
	if calls := unconditional(funcs); len(calls) > 0 {
		return calls
	}
	return allCalls(funcs)
}

// reach is fn and the functions it uses, directly or not. Without conditional,
// only those it always does.
func reach(fn *migrateFunc, conditional bool) []*migrateFunc {
	reached := []*migrateFunc{fn}
	for i := 0; i < len(reached); i++ {
		for _, use := range reached[i].uses {
			if (conditional || !use.conditional) && !slices.Contains(reached, use.fn) {
				reached = append(reached, use.fn)
			}
		}
	}
	return reached
}

func unconditional(funcs []*migrateFunc) []*ast.CallExpr {
	var calls []*ast.CallExpr
	for _, fn := range funcs {
		var on []string
		chosen := map[string]*ast.CallExpr{}
		for _, c := range fn.calls {
			if c.conditional {
				continue
			}
			best, seen := chosen[c.on]
			if !seen {
				on = append(on, c.on)
			}
			// A call that is passed a slice is chosen only when there is no
			// other, and is then refused.
			if !seen || rank(c.call) > rank(best) {
				chosen[c.on] = c.call
			}
		}
		for _, name := range on {
			calls = append(calls, chosen[name])
		}
	}
	return calls
}

func rank(call *ast.CallExpr) int {
	switch {
	case call.Ellipsis.IsValid():
		return 0
	case slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
		_, _, ok := parseAutoMigrateArg(arg)
		return ok
	}):
		return 2
	}
	return 1
}

func allCalls(funcs []*migrateFunc) []*ast.CallExpr {
	var calls []*ast.CallExpr
	for _, fn := range funcs {
		for _, c := range fn.calls {
			calls = append(calls, c.call)
		}
	}
	return calls
}

// findMigrateFuncs reads file's declarations, one migrateFunc for each.
func findMigrateFuncs(file *goedit.File) []*migrateFunc {
	info := file.Resolve()
	funcs := make([]*migrateFunc, len(file.AST.Decls))
	byObject := map[types.Object]*migrateFunc{}
	for i, decl := range file.AST.Decls {
		funcs[i] = &migrateFunc{}
		if fn, ok := decl.(*ast.FuncDecl); ok {
			byObject[info.Defs[fn.Name]] = funcs[i]
		}
	}
	for i, decl := range file.AST.Decls {
		fn := funcs[i]
		inspectConditional(decl, false, func(n ast.Node, conditional bool) {
			switch n := n.(type) {
			case *ast.Ident:
				if used := byObject[info.Uses[n]]; used != nil && info.Uses[n] != nil {
					fn.uses = append(fn.uses, funcUse{fn: used, conditional: conditional})
				}
			case *ast.CallExpr:
				if on, ok := autoMigrateReceiver(info, n); ok {
					fn.calls = append(fn.calls, migrateCall{call: n, on: file.Text(on), conditional: conditional})
				}
			}
		})
	}
	return funcs
}

// autoMigrateReceiver is what call calls an AutoMigrate method on. A function
// of an imported package (legacy.AutoMigrate(db)) takes no models.
func autoMigrateReceiver(info *types.Info, call *ast.CallExpr) (ast.Expr, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "AutoMigrate" {
		return nil, false
	}
	if ident, ok := sel.X.(*ast.Ident); ok {
		if _, ok := info.Uses[ident].(*types.PkgName); ok {
			return nil, false
		}
	}
	return sel.X, true
}

// inspectConditional calls visit for each node below root, and says whether it
// is inside an if, a loop, a switch or a select. A function literal is not a
// condition: db.Transaction runs the one it is passed.
func inspectConditional(root ast.Node, conditional bool, visit func(n ast.Node, conditional bool)) {
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if n != root {
			switch n.(type) {
			case *ast.CaseClause, *ast.CommClause:
				inspectConditional(n, true, visit)
				return false
			}
		}
		visit(n, conditional)
		var always, sometimes []ast.Node
		switch n := n.(type) {
		case *ast.IfStmt:
			always = []ast.Node{n.Init, n.Cond}
			sometimes = []ast.Node{n.Body, n.Else}
		case *ast.ForStmt:
			always = []ast.Node{n.Init, n.Cond}
			sometimes = []ast.Node{n.Post, n.Body}
		case *ast.RangeStmt:
			always = []ast.Node{n.X}
			sometimes = []ast.Node{n.Body}
		default:
			return true
		}
		for _, part := range always {
			if part != nil {
				inspectConditional(part, conditional, visit)
			}
		}
		for _, part := range sometimes {
			if part != nil {
				inspectConditional(part, true, visit)
			}
		}
		return false
	})
}

// errNoAutoMigrate is a platform database.go that calls no AutoMigrate
// method, as in an app whose schema comes from its migrations. The file then
// lists no models; a migration the app runs some other way (auth.Migrate, a
// helper in another file) is not visible in it.
var errNoAutoMigrate = errors.New("no AutoMigrate call")
