package goedit

import (
	"errors"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"slices"
)

// Registry is a value feature packages register themselves on, each through an
// exported function: product.Register(app).
type Registry struct {
	// Func is the name of that function.
	Func string

	// value is the registry's type.
	value types.Type
	// packages are the parts of the packages above it that say which
	// expressions have that type.
	packages map[string]*types.Package
	// pkg and calls are the functions that mark a place to register at when no
	// package is registered yet, and which argument of each is the registry.
	pkg   string
	calls map[string]int
	// creates is the function of pkg that returns the registry. When it is
	// set, the place is after its call, not before one of calls.
	creates string
}

// App is the *framework.App that resources are registered on, before
// framework.Run serves it.
func App() *Registry {
	const importPath = "github.com/gombit-dev/gombit/framework"
	pkg := types.NewPackage(importPath, "framework")
	app := pointerTo(pkg, "App")
	declareFunc(pkg, "New", app, types.Universe.Lookup("error").Type())
	pkg.MarkComplete()
	return &Registry{
		Func:     "Register",
		value:    app,
		packages: map[string]*types.Package{importPath: pkg},
		pkg:      importPath,
		calls:    map[string]int{"Run": 0, "RunContext": 1},
	}
}

// RootCommand is the *cli.Command that management commands are registered on,
// after cli.NewRoot creates it. cli.Command is an alias of cobra's.
func RootCommand() *Registry {
	const (
		importPath = "github.com/gombit-dev/gombit/cli"
		cobraPath  = "github.com/spf13/cobra"
	)
	cobra := types.NewPackage(cobraPath, "cobra")
	command := pointerTo(cobra, "Command")
	cobra.MarkComplete()
	pkg := types.NewPackage(importPath, "cli")
	pkg.Scope().Insert(types.NewTypeName(token.NoPos, pkg, "Command", command.Elem()))
	declareFunc(pkg, "NewRoot", command)
	pkg.MarkComplete()
	return &Registry{
		Func:     "RegisterCommands",
		value:    command,
		packages: map[string]*types.Package{importPath: pkg, cobraPath: cobra},
		pkg:      importPath,
		calls:    map[string]int{"ExecuteRoot": 1},
		creates:  "NewRoot",
	}
}

func pointerTo(pkg *types.Package, name string) *types.Pointer {
	typeName := types.NewTypeName(token.NoPos, pkg, name, nil)
	named := types.NewNamed(typeName, types.NewStruct(nil, nil), nil)
	pkg.Scope().Insert(typeName)
	return types.NewPointer(named)
}

// declareFunc declares a function of any arguments that returns results.
func declareFunc(pkg *types.Package, name string, results ...types.Type) {
	anySlice := types.NewSlice(types.Universe.Lookup("any").Type())
	vars := make([]*types.Var, len(results))
	for i, result := range results {
		vars[i] = types.NewVar(token.NoPos, pkg, "", result)
	}
	sig := types.NewSignatureType(nil, nil, nil,
		types.NewTuple(types.NewVar(token.NoPos, pkg, "args", anySlice)), types.NewTuple(vars...), true)
	pkg.Scope().Insert(types.NewFunc(token.NoPos, pkg, name, sig))
}

// Import implements types.Importer. An import of any other package fails, and
// go/types leaves what comes from it untyped.
func (r *Registry) Import(importPath string) (*types.Package, error) {
	if pkg, ok := r.packages[importPath]; ok {
		return pkg, nil
	}
	return nil, errors.New("goedit: package is not loaded")
}

// ErrNoRegistrationPoint is a file with no place to register a package at.
var ErrNoRegistrationPoint = errors.New("no registration point")

// Register adds a call of r's function in the package imported from importPath
// as local, unless the file has one. In order of preference it goes
//
//   - beside the registrations in the block that runs the registry (or, for a
//     root command, creates it);
//   - beside the registrations in the body of a function;
//   - in the block that runs or creates the registry;
//   - beside a registration of another package from importPath's directory,
//     when the file does not show the type of what that is passed.
//
// The new call is passed what the call it goes beside is. A registration
// inside an if or a loop is no reason to register there. With no such place,
// the error is ErrNoRegistrationPoint.
func (f *File) Register(r *Registry, importPath, local string) error {
	if f.callsFunc(local, r.Func) {
		return nil
	}
	s := newSearch(f, r)
	at, ok := s.find(path.Dir(importPath))
	if !ok {
		return ErrNoRegistrationPoint
	}
	call := local + "." + r.Func + "(" + f.text(at.value) + ")"
	if at.before {
		f.insertLineBefore(at.stmt, call)
	} else {
		f.insertLineAfter(at.stmt.End(), call)
	}
	return nil
}

// callsFunc reports whether the file calls pkg.name.
func (f *File) callsFunc(pkg, name string) bool {
	found := false
	ast.Inspect(f.AST, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
				ident, ok := sel.X.(*ast.Ident)
				found = found || ok && ident.Name == pkg
			}
		}
		return !found
	})
	return found
}

func (f *File) text(node ast.Node) string {
	return string(f.src[f.offset(node.Pos()):f.offset(node.End())])
}

// search looks for the place to register a package at.
type search struct {
	file     *File
	registry *Registry
	info     *types.Info
	// run are the expressions passed to a function that runs the registry:
	// each is one, whatever its type.
	run []ast.Expr
	// declared are the variables the file writes a type for, which go/types
	// may not know.
	declared map[types.Object]bool
}

func newSearch(f *File, r *Registry) *search {
	s := &search{file: f, registry: r, declared: map[types.Object]bool{}, info: &types.Info{
		Types:  map[ast.Expr]types.TypeAndValue{},
		Defs:   map[*ast.Ident]types.Object{},
		Uses:   map[*ast.Ident]types.Object{},
		Scopes: map[ast.Node]*types.Scope{},
	}}
	// Only this file and the registry's type are known, so most of what
	// go/types reports is about packages it could not load.
	conf := types.Config{Importer: r, Error: func(error) {}, DisableUnusedImportCheck: true}
	_, _ = conf.Check(f.AST.Name.Name, f.fset, []*ast.File{f.AST}, s.info)

	ast.Inspect(f.AST, func(n ast.Node) bool {
		var names []*ast.Ident
		switch n := n.(type) {
		case *ast.Field:
			names = n.Names
		case *ast.ValueSpec:
			if n.Type != nil {
				names = n.Names
			}
		case *ast.CallExpr:
			if arg, ok := s.runArg(n); ok {
				s.run = append(s.run, arg)
			}
		}
		for _, name := range names {
			s.declared[s.info.Defs[name]] = true
		}
		return true
	})
	return s
}

// place is a statement to register beside, and the registry there.
type place struct {
	stmt   ast.Stmt
	before bool
	value  ast.Expr
}

// block is a list of statements. body is set for the body of a function
// declaration, whose statements run whenever the function does.
type block struct {
	stmts []ast.Stmt
	body  bool
}

func (s *search) find(featureDir string) (place, bool) {
	var blocks []block
	for _, decl := range s.file.AST.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BlockStmt:
				blocks = append(blocks, block{stmts: n.List, body: n == fn.Body})
			case *ast.CaseClause:
				blocks = append(blocks, block{stmts: n.Body})
			case *ast.CommClause:
				blocks = append(blocks, block{stmts: n.Body})
			}
			return true
		})
	}

	onRegistry := func(_ *ast.CallExpr, arg ast.Expr) bool { return s.isRegistry(arg) }
	anchors := make([]place, len(blocks))
	for i, b := range blocks {
		anchor, ok := s.anchor(b.stmts)
		if !ok {
			continue
		}
		anchors[i] = anchor
		if at, ok := s.registration(b.stmts, onRegistry); ok {
			return at, true
		}
	}
	for _, b := range blocks {
		if !b.body {
			continue
		}
		if at, ok := s.registration(b.stmts, onRegistry); ok {
			return at, true
		}
	}
	for _, anchor := range anchors {
		if anchor.stmt != nil {
			return anchor, true
		}
	}
	for _, b := range blocks {
		if !b.body {
			continue
		}
		if at, ok := s.registration(b.stmts, func(call *ast.CallExpr, arg ast.Expr) bool {
			return s.isFeature(call, featureDir) && s.untyped(arg)
		}); ok {
			return at, true
		}
	}
	return place{}, false
}

// registration is the last statement of stmts that registers a package on what
// accept says is the registry.
func (s *search) registration(stmts []ast.Stmt, accept func(*ast.CallExpr, ast.Expr) bool) (place, bool) {
	for _, stmt := range slices.Backward(stmts) {
		_, returns := stmt.(*ast.ReturnStmt)
		var value ast.Expr
		inspectStmt(stmt, func(call *ast.CallExpr) bool {
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != s.registry.Func {
				return false
			}
			for _, arg := range call.Args {
				if isPath(arg) && accept(call, arg) {
					value = arg
					return true
				}
			}
			return false
		})
		if at := (place{stmt: stmt, before: returns, value: value}); value != nil && s.inScope(at) {
			return at, true
		}
	}
	return place{}, false
}

// anchor is where stmts first runs the registry, or last creates it.
func (s *search) anchor(stmts []ast.Stmt) (place, bool) {
	if s.registry.creates != "" {
		for _, stmt := range slices.Backward(stmts) {
			if value := s.created(stmt); value != nil {
				if at := (place{stmt: stmt, value: value}); s.inScope(at) {
					return at, true
				}
			}
		}
		return place{}, false
	}
	for _, stmt := range stmts {
		var value ast.Expr
		inspectStmt(stmt, func(call *ast.CallExpr) bool {
			arg, ok := s.runArg(call)
			if ok {
				value = arg
			}
			return ok
		})
		if at := (place{stmt: stmt, before: true, value: value}); value != nil && s.inScope(at) {
			return at, true
		}
	}
	return place{}, false
}

// created is the variable stmt assigns a new registry to, or nil.
func (s *search) created(stmt ast.Stmt) ast.Expr {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || !isPath(assign.Lhs[0]) {
		if decl, ok := stmt.(*ast.DeclStmt); ok {
			return s.createdVar(decl)
		}
		return nil
	}
	if !s.isCreate(assign.Rhs[0]) {
		return nil
	}
	return assign.Lhs[0]
}

func (s *search) createdVar(stmt *ast.DeclStmt) ast.Expr {
	decl, ok := stmt.Decl.(*ast.GenDecl)
	if !ok {
		return nil
	}
	for _, spec := range decl.Specs {
		if v, ok := spec.(*ast.ValueSpec); ok && len(v.Names) == 1 && len(v.Values) == 1 && isPath(v.Names[0]) && s.isCreate(v.Values[0]) {
			return v.Names[0]
		}
	}
	return nil
}

func (s *search) isCreate(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	return ok && s.calls(call) == s.registry.creates
}

// runArg is the registry call runs, when it does and has it in a variable.
func (s *search) runArg(call *ast.CallExpr) (ast.Expr, bool) {
	i, ok := s.registry.calls[s.calls(call)]
	if !ok || i >= len(call.Args) || !isPath(call.Args[i]) {
		return nil, false
	}
	return call.Args[i], true
}

// calls is the name of the function of the registry's package that call calls,
// or "".
func (s *search) calls(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || s.importOf(sel.X) != s.registry.pkg {
		return ""
	}
	return sel.Sel.Name
}

// importOf is the path of the package expr names, or "".
func (s *search) importOf(expr ast.Expr) string {
	ident, ok := expr.(*ast.Ident)
	if !ok {
		return ""
	}
	pkg, ok := s.info.Uses[ident].(*types.PkgName)
	if !ok {
		return ""
	}
	return pkg.Imported().Path()
}

// isRegistry reports whether arg is the registry: it has the type, or the same
// expression is run as one.
func (s *search) isRegistry(arg ast.Expr) bool {
	if typ := s.info.TypeOf(arg); typ != nil && types.Identical(typ, s.registry.value) {
		return true
	}
	return s.untyped(arg) && slices.ContainsFunc(s.run, func(run ast.Expr) bool {
		return s.file.text(run) == s.file.text(arg) && s.object(root(run)) == s.object(root(arg))
	})
}

// isFeature reports whether call is to a package in dir.
func (s *search) isFeature(call *ast.CallExpr, dir string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && path.Dir(s.importOf(sel.X)) == dir
}

// untyped reports whether the file does not say what type the variable expr
// is, as when a function of another file returned it.
func (s *search) untyped(expr ast.Expr) bool {
	obj, typ := s.object(root(expr)), s.info.TypeOf(expr)
	return obj != nil && !s.declared[obj] && (typ == nil || typ == types.Typ[types.Invalid])
}

func (s *search) object(ident *ast.Ident) types.Object { return s.info.ObjectOf(ident) }

// inScope reports whether at.value still names the same thing in a statement
// of its own at at.
func (s *search) inScope(at place) bool {
	pos := at.stmt.End()
	if at.before {
		pos = at.stmt.Pos()
	}
	file := s.info.Scopes[s.file.AST]
	if file == nil {
		return false
	}
	scope := file.Innermost(pos)
	if scope == nil {
		return false
	}
	ident := root(at.value)
	_, obj := scope.LookupParent(ident.Name, pos)
	return obj != nil && obj == s.object(ident)
}

// inspectStmt calls visit for the calls stmt makes itself, not those of a
// block or a function literal in it, until one returns true.
func inspectStmt(stmt ast.Stmt, visit func(*ast.CallExpr) bool) {
	done := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if done {
			return false
		}
		switch n := n.(type) {
		case *ast.BlockStmt, *ast.FuncLit, *ast.CaseClause, *ast.CommClause:
			return false
		case *ast.CallExpr:
			done = visit(n)
		}
		return !done
	})
}

// isPath reports whether expr is a variable or a field of one, which can be
// named again: app, srv.app.
func isPath(expr ast.Expr) bool { return root(expr) != nil }

// root is the variable at the start of a path, or nil for another expression.
func root(expr ast.Expr) *ast.Ident {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			if e.Name == "_" {
				return nil
			}
			return e
		case *ast.SelectorExpr:
			expr = e.X
		default:
			return nil
		}
	}
}

// Param is the name of the parameter of fn that is a registry of r's, or "".
func (f *File) Param(r *Registry, fn *ast.FuncDecl) string {
	s := newSearch(f, r)
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if isPath(name) && s.isRegistry(name) {
				return name.Name
			}
		}
	}
	return ""
}
