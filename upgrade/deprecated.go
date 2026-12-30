package upgrade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

// DeprecatedUse is one use, in the application, of a framework API that the
// framework marks deprecated.
type DeprecatedUse struct {
	// File is the using file, relative to the application directory when
	// it is inside it.
	File string `json:"file"`
	// Line and Column are where the use is.
	Line   int `json:"line"`
	Column int `json:"column"`
	// Symbol is the API used: an import path (a deprecated package),
	// pkg.Name, pkg.Type.Field, or (*pkg.Type).Method.
	Symbol string `json:"symbol"`
	// Package is the import path of the package that declares it.
	Package string `json:"package"`
	// Deprecation is the declaration's "Deprecated:" paragraph, which names
	// what to use instead.
	Deprecation string `json:"deprecation"`
	// Since is the release that deprecated it, as the paragraph says
	// ("Deprecated: since vX.Y.Z, ..."), and RemovableFrom the first
	// release of its line the compatibility policy lets remove it;
	// RemovableFromMajor is the major release that may remove it if it
	// comes first (v1.0.0, for a pre-1.0 deprecation). All empty when the
	// paragraph names no release.
	Since              string `json:"since,omitempty"`
	RemovableFrom      string `json:"removable_from,omitempty"`
	RemovableFromMajor string `json:"removable_from_major,omitempty"`
}

// DeprecatedReport is what CheckDeprecated finds.
type DeprecatedReport struct {
	Uses []DeprecatedUse `json:"uses"`
	// Unchecked are the files that may have more.
	Unchecked []UncheckedFile `json:"unchecked"`
}

// UncheckedFile is a Go file of the application that the current build excludes
// (build constraints), so that its uses cannot be resolved, and that names a
// deprecated framework API. A load with its GOOS, GOARCH or tags (GOFLAGS)
// checks it, except for the ignore tag, which the standard library uses too.
type UncheckedFile struct {
	// File is relative to the application directory.
	File string `json:"file"`
	// Symbols are the deprecated APIs it names, as DeprecatedUse.Symbol. None
	// for a file whose framework import does not load, or that imports the
	// framework and does not parse.
	Symbols []string `json:"symbols"`
}

// ErrDoesNotLoad: a package of the scanned graph (the application's
// packages, their tests, or any package they depend on, directly or not,
// framework or not) does not load or type-check, so a scan would miss uses;
// fix the errors first.
var ErrDoesNotLoad = errors.New("upgrade: the application does not type-check")

// loadMode is what a scan needs: every package of the app and of its
// dependencies, with syntax and full type information, type-checked from
// source in one go/types universe (NeedDeps), so that a framework
// declaration and the app's use of it are the same object.
const loadMode = packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
	packages.NeedTypes | packages.NeedTypesInfo | packages.NeedModule | packages.NeedImports | packages.NeedDeps

// ScanDeprecated finds every use, in the application in workDir (all its
// packages, tests included), of a framework API whose doc comment carries a
// "Deprecated:" paragraph, the Go convention (go doc, gopls and pkg.go.dev
// show it too): a deprecated package (its import), or a deprecated
// function, method, type, constant, variable, struct field (named or
// embedded) or interface method.
//
// It works on type information, never text, in one graph: the app's
// packages, their tests and every package they depend on are loaded and
// type-checked from source together (go/packages with NeedDeps; no export
// data), so a framework declaration and the app's use of it are the same
// go/types object. Every framework package anywhere in that graph is
// indexed, including one the app reaches only through another dependency
// (a promoted method of an embedded framework type): each deprecated
// declaration under the object it defines (TypesInfo.Defs). A use is found
// by that object's identity, never by name, key or file position: an
// identifier denoting it (a call, a selector, a composite literal key, a
// dot-imported name), an element of an unkeyed struct literal (which names
// no field), or the import of a deprecated package. One token can be two
// uses (an unkeyed element that is itself a deprecated name). So a name
// that merely matches, a local declaration of the same name, a comment or a
// string never counts. The framework's own packages are not scanned.
//
// It never returns a clean result it cannot vouch for: a package anywhere
// in the graph that does not load or type-check is ErrDoesNotLoad, and a
// used framework object from a package outside the indexed graph is an
// error. Files that the current build excludes are not scanned:
// CheckDeprecated lists those that may have uses.
func ScanDeprecated(ctx context.Context, workDir string) ([]DeprecatedUse, error) {
	report, err := CheckDeprecated(ctx, workDir)
	if err != nil {
		return nil, err
	}
	return report.Uses, nil
}

// CheckDeprecated is ScanDeprecated, plus the files it could not scan because
// the current build excludes them, where they name a deprecated framework API.
func CheckDeprecated(ctx context.Context, workDir string) (*DeprecatedReport, error) {
	cfg, err := scanConfig(ctx, workDir)
	if err != nil {
		return nil, err
	}
	pkgs, err := loadPackages(cfg, "./...")
	if err != nil {
		return nil, err
	}
	// Every framework package anywhere in the graph, not only the ones the
	// app imports: a dependency can hand the app a framework type whose
	// (promoted) members the app then uses.
	idx := &index{objects: map[types.Object]declDoc{}, packages: map[string]declDoc{}, indexed: map[*types.Package]bool{}}
	var indexErr error
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		if indexErr == nil && isFrameworkPath(p.PkgPath) && p.Types != nil && !idx.indexed[p.Types] {
			indexErr = idx.add(p)
		}
	})
	if indexErr != nil {
		return nil, indexErr
	}
	s := &scan{root: cfg.Dir, idx: idx, seen: map[string]bool{}}
	for _, p := range pkgs {
		if p.Module != nil && p.Module.Path == FrameworkModulePath {
			continue // the framework's own packages
		}
		if err := s.pkg(p); err != nil {
			return nil, err
		}
	}
	sort.Slice(s.uses, func(i, j int) bool {
		a, b := s.uses[i], s.uses[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Symbol < b.Symbol
	})
	unchecked, err := uncheckedDeprecated(cfg, s.root, pkgs)
	if err != nil {
		return nil, err
	}
	return &DeprecatedReport{Uses: s.uses, Unchecked: unchecked}, nil
}

// uncheckedDeprecated are the excluded files (excludedFiles) that name a
// deprecated framework API: a package's own by its import, a method or a field
// by its name alone, which can come from any value.
//
// The packages that only those files import are not in pkgs, and may not even
// type-check in this build, so the declarations are read from their syntax.
func uncheckedDeprecated(cfg *packages.Config, root string, pkgs []*packages.Package) ([]UncheckedFile, error) {
	for _, p := range pkgs {
		if p.Module != nil && p.Module.Path == FrameworkModulePath && p.Module.Dir == root {
			return nil, nil // the framework's own files
		}
	}
	files, err := excludedFiles(root, pkgs)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	paths := map[string]bool{}
	for _, f := range files {
		for path := range importsOf(f.syntax) {
			paths[path] = true
		}
	}
	delete(paths, "C")
	framework := map[string]*frameworkDecls{}
	add := func(p *packages.Package) {
		if isFrameworkPath(p.PkgPath) && framework[p.PkgPath] == nil && len(p.GoFiles) > 0 {
			framework[p.PkgPath] = readFrameworkDecls(p)
		}
	}
	packages.Visit(pkgs, nil, add)
	if len(paths) > 0 {
		imported, err := packages.Load(&packages.Config{
			Context: cfg.Context, Dir: cfg.Dir,
			Mode: packages.NeedName | packages.NeedFiles | packages.NeedImports | packages.NeedDeps,
		}, slices.Sorted(maps.Keys(paths))...)
		if err != nil {
			return nil, fmt.Errorf("upgrade: load the imports of the files this build excludes: %w", err)
		}
		packages.Visit(imported, nil, add)
	}
	var out []UncheckedFile
	for _, f := range files {
		if f.syntax == nil && !mayImportFramework(filepath.Join(root, f.rel)) {
			continue // a code template, for example
		}
		if symbols, ok := deprecatedNames(f.syntax, framework); !ok || len(symbols) > 0 {
			out = append(out, UncheckedFile{File: f.rel, Symbols: append([]string{}, symbols...)})
		}
	}
	return out, nil
}

// mayImportFramework reports whether the Go file at path, which does not parse,
// imports a framework package: by its imports when those do, and otherwise by
// whether it has the framework's path in it at all.
func mayImportFramework(path string) bool {
	data, err := os.ReadFile(path) // #nosec G304 -- a file of the application
	if err != nil {
		return true
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, data, parser.ImportsOnly)
	if err != nil {
		return bytes.Contains(data, []byte(FrameworkModulePath))
	}
	for imported := range importsOf(f) {
		if isFrameworkPath(imported) {
			return true
		}
	}
	return false
}

// frameworkDecls are the deprecated declarations of a framework package.
type frameworkDecls struct {
	name       string // the package's
	deprecated bool   // the package itself
	top        map[string]string
	members    map[string][]string // symbols by the name of the method or field
}

// readFrameworkDecls reads all the files of p, also those this build excludes.
func readFrameworkDecls(p *packages.Package) *frameworkDecls {
	decls := &frameworkDecls{name: p.Name, top: map[string]string{}, members: map[string][]string{}}
	for _, path := range slices.Concat(p.GoFiles, p.IgnoredFiles) {
		if !strings.HasSuffix(path, ".go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			continue // this build does not use it, or the scan has failed
		}
		walkDocs(p.Name, f, func(name *ast.Ident, symbol string, docs []*ast.CommentGroup) {
			switch {
			case firstDeprecation(docs) == "":
			case name == nil:
				decls.deprecated = true
			case strings.Count(symbol, ".") == 1:
				decls.top[name.Name] = symbol
			default:
				decls.members[name.Name] = append(decls.members[name.Name], symbol)
			}
		})
	}
	return decls
}

// deprecatedNames are the deprecated framework APIs that f names, sorted, and
// false when that cannot be told.
func deprecatedNames(f *ast.File, framework map[string]*frameworkDecls) ([]string, bool) {
	if f == nil {
		return nil, false
	}
	found := map[string]bool{}
	named := map[string]*frameworkDecls{} // by the name f gives the import
	var dotted []*frameworkDecls
	for path, names := range importsOf(f) {
		if !isFrameworkPath(path) {
			continue
		}
		decls := framework[path]
		if decls == nil {
			return nil, false
		}
		if decls.deprecated {
			found[path] = true
		}
		for _, name := range names {
			switch name {
			case "":
				named[decls.name] = decls
			case ".":
				dotted = append(dotted, decls)
			default:
				named[name] = decls
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && named[x.Name] != nil {
				if symbol, ok := named[x.Name].top[n.Sel.Name]; ok {
					found[symbol] = true
				}
			}
		case *ast.Ident:
			for _, decls := range dotted {
				if symbol, ok := decls.top[n.Name]; ok {
					found[symbol] = true
				}
			}
			for _, decls := range framework {
				for _, symbol := range decls.members[n.Name] {
					found[symbol] = true
				}
			}
		}
		return true
	})
	return slices.Sorted(maps.Keys(found)), true
}

// importsOf are the import paths of f, with the names it gives each ("" for
// none).
func importsOf(f *ast.File) map[string][]string {
	out := map[string][]string{}
	if f == nil {
		return out
	}
	for _, spec := range f.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		}
		out[path] = append(out[path], name)
	}
	return out
}

// scanConfig is the load configuration for the app in workDir. Every
// package is type-checked from source (loadMode), so no export data, and no
// file name it records (which -trimpath would change), takes part.
//
// Its Dir is absolute, and the go command reports the files of the application
// under it as it is written, through a symlink or not. With a relative one it
// would report them under the resolved directory.
func scanConfig(ctx context.Context, workDir string) (*packages.Config, error) {
	dir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, fmt.Errorf("upgrade: %w", err)
	}
	return &packages.Config{
		Context: ctx,
		Dir:     dir,
		Mode:    loadMode,
		Tests:   true,
	}, nil
}

// loadPackages loads patterns and refuses any package that does not load or
// type-check.
func loadPackages(cfg *packages.Config, patterns ...string) ([]*packages.Package, error) {
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, fmt.Errorf("upgrade: load packages: %w", err)
	}
	var loadErrs []string
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			loadErrs = append(loadErrs, e.Error())
		}
	})
	if len(loadErrs) > 0 {
		if len(loadErrs) > 10 {
			loadErrs = append(loadErrs[:10], fmt.Sprintf("... and %d more", len(loadErrs)-10))
		}
		return nil, fmt.Errorf("%w:\n%s", ErrDoesNotLoad, strings.Join(loadErrs, "\n"))
	}
	return pkgs, nil
}

// declDoc is a deprecated declaration: the symbol it declares and its
// "Deprecated:" paragraph.
type declDoc struct {
	symbol      string
	deprecation string
}

// index is the deprecated declarations of the framework packages in the
// graph: by the object each defines, and a deprecated package by its path.
type index struct {
	objects  map[types.Object]declDoc
	packages map[string]declDoc
	indexed  map[*types.Package]bool
}

// add indexes the deprecated declarations of the framework package p,
// tying each to the object it defines (TypesInfo.Defs).
func (x *index) add(p *packages.Package) error {
	x.indexed[p.Types] = true
	var err error
	for _, f := range p.Syntax {
		walkDocs(p.Name, f, func(name *ast.Ident, symbol string, docs []*ast.CommentGroup) {
			dep := firstDeprecation(docs)
			if dep == "" || err != nil {
				return
			}
			if name == nil { // the package clause
				x.packages[p.PkgPath] = declDoc{symbol: p.PkgPath, deprecation: dep}
				return
			}
			obj := p.TypesInfo.Defs[name]
			if obj == nil {
				err = fmt.Errorf("upgrade: %s: no object for the deprecated %s", p.PkgPath, symbol)
				return
			}
			x.objects[obj] = declDoc{symbol: symbol, deprecation: dep}
		})
	}
	return err
}

// scan collects the uses in the app's packages.
type scan struct {
	root string
	idx  *index
	seen map[string]bool // uses already reported: position and declaration
	uses []DeprecatedUse
}

func (s *scan) pkg(p *packages.Package) error {
	for id, obj := range p.TypesInfo.Uses {
		if err := s.object(p, id.Pos(), obj); err != nil {
			return err
		}
	}
	for _, f := range p.Syntax {
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			if d, ok := s.idx.packages[path]; ok {
				s.add(p, spec.Path.Pos(), path, d)
			}
		}
		var err error
		ast.Inspect(f, func(n ast.Node) bool {
			if err != nil {
				return false
			}
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			st, ok := structOf(p.TypesInfo, lit)
			if !ok {
				return true
			}
			for i, el := range lit.Elts {
				if _, keyed := el.(*ast.KeyValueExpr); keyed || i >= st.NumFields() {
					continue
				}
				// An unkeyed element names no field: it is the i-th.
				if err = s.object(p, el.Pos(), st.Field(i)); err != nil {
					return false
				}
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// structOf is the struct type a composite literal builds, if it does.
func structOf(info *types.Info, lit *ast.CompositeLit) (*types.Struct, bool) {
	t := info.TypeOf(lit)
	if t == nil {
		return nil, false
	}
	st, ok := t.Underlying().(*types.Struct)
	return st, ok
}

// object records a use of obj at pos when obj is a deprecated framework
// declaration. obj and the indexed declarations come from one type-checked
// graph, so a deprecated declaration is found by identity; a framework
// object from a package the index never saw cannot be judged, and stops the
// scan rather than pass as "not deprecated".
func (s *scan) object(p *packages.Package, pos token.Pos, obj types.Object) error {
	obj = origin(obj)
	if !isFrameworkObject(obj) {
		return nil
	}
	if _, isPkg := obj.(*types.PkgName); isPkg {
		return nil // a package name: its import is checked instead
	}
	if !s.idx.indexed[obj.Pkg()] {
		return fmt.Errorf("upgrade: %s.%s comes from a framework package outside the loaded graph; cannot judge it", obj.Pkg().Path(), obj.Name())
	}
	if d, ok := s.idx.objects[obj]; ok {
		s.add(p, pos, obj.Pkg().Path(), d)
	}
	return nil
}

func (s *scan) add(p *packages.Package, pos token.Pos, pkgPath string, d declDoc) {
	at := p.Fset.Position(pos)
	// A use is a position and the declaration it uses: one token can use
	// two (an unkeyed element that is itself a deprecated name), while a
	// package and its test variant report the same pair.
	key := fmt.Sprintf("%s:%d:%d\x00%s", at.Filename, at.Line, at.Column, d.symbol)
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	file := at.Filename
	if rel, inside := relTo(s.root, file); inside {
		file = rel
	}
	use := DeprecatedUse{
		File: file, Line: at.Line, Column: at.Column,
		Symbol: d.symbol, Package: pkgPath, Deprecation: d.deprecation,
	}
	if use.Since = DeprecationSince(d.deprecation); use.Since != "" {
		use.RemovableFrom, use.RemovableFromMajor = RemovableFrom(use.Since), RemovableFromMajor(use.Since)
	}
	s.uses = append(s.uses, use)
}

// origin is the generic declaration an instantiated method or field comes
// from.
func origin(obj types.Object) types.Object {
	switch o := obj.(type) {
	case *types.Func:
		return o.Origin()
	case *types.Var:
		return o.Origin()
	}
	return obj
}

func isFrameworkPath(path string) bool {
	return path == FrameworkModulePath || strings.HasPrefix(path, FrameworkModulePath+"/")
}

// isFrameworkObject reports whether obj is declared by a package of the
// framework module.
func isFrameworkObject(obj types.Object) bool {
	return obj != nil && obj.Pkg() != nil && isFrameworkPath(obj.Pkg().Path())
}

// walkDocs calls fn for every declaration of f that can carry a doc
// comment, with the identifier it declares (nil for the package clause),
// the symbol it names in pkg, and its doc comments, innermost first: the
// package clause, functions and methods, types, constants and variables
// (a spec's own doc, then an unparenthesized declaration's), struct fields
// (named, and embedded: their name is their type's, and go/types records
// the field at that identifier) and interface methods. The scan and the
// framework's doc rule both read docs through it.
func walkDocs(pkg string, f *ast.File, fn func(name *ast.Ident, symbol string, docs []*ast.CommentGroup)) {
	fn(nil, pkg, []*ast.CommentGroup{f.Doc})
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			fn(decl.Name, funcSymbol(pkg, decl), []*ast.CommentGroup{decl.Doc})
		case *ast.GenDecl:
			// The declaration's own doc applies to a spec that has none, as
			// go doc shows it for an unparenthesized one.
			outer := decl.Doc
			if decl.Lparen.IsValid() {
				outer = nil
			}
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					fn(spec.Name, pkg+"."+spec.Name.Name, []*ast.CommentGroup{spec.Doc, outer})
					walkMembers(pkg+"."+spec.Name.Name, spec.Type, fn)
				case *ast.ValueSpec:
					for _, name := range spec.Names {
						fn(name, pkg+"."+name.Name, []*ast.CommentGroup{spec.Doc, outer})
					}
				}
			}
		}
	}
}

// walkMembers calls fn for the fields of a struct type, or the methods of
// an interface type, named owner.
func walkMembers(owner string, typ ast.Expr, fn func(name *ast.Ident, symbol string, docs []*ast.CommentGroup)) {
	typ = ast.Unparen(typ) // type T (struct{...}): parentheses change nothing
	var fields *ast.FieldList
	switch t := typ.(type) {
	case *ast.StructType:
		fields = t.Fields
	case *ast.InterfaceType:
		fields = t.Methods
	default:
		return
	}
	for _, field := range fields.List {
		docs := []*ast.CommentGroup{field.Doc}
		if len(field.Names) == 0 {
			if _, isInterface := typ.(*ast.InterfaceType); isInterface {
				continue // an embedded interface declares no member of its own
			}
			// An embedded field: its name is its type's.
			if name := embeddedName(field.Type); name != nil {
				fn(name, owner+"."+name.Name, docs)
			}
			continue
		}
		for _, name := range field.Names {
			fn(name, owner+"."+name.Name, docs)
		}
	}
}

// embeddedName is the identifier naming an embedded field of type typ:
// T, *T, pkg.T, T[P] and their combinations.
func embeddedName(typ ast.Expr) *ast.Ident {
	for {
		switch t := typ.(type) {
		case *ast.Ident:
			return t
		case *ast.StarExpr:
			typ = t.X
		case *ast.SelectorExpr:
			return t.Sel
		case *ast.IndexExpr:
			typ = t.X
		case *ast.IndexListExpr:
			typ = t.X
		case *ast.ParenExpr:
			typ = t.X
		default:
			return nil
		}
	}
}

// funcSymbol names a function pkg.F, or a method (*pkg.T).M or pkg.T.M.
func funcSymbol(pkg string, fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return pkg + "." + fn.Name.Name
	}
	recv := fn.Recv.List[0].Type
	star := false
	if s, ok := recv.(*ast.StarExpr); ok {
		star, recv = true, s.X
	}
	name := pkg + "."
	if id := embeddedName(recv); id != nil {
		name += id.Name
	}
	if star {
		return "(*" + name + ")." + fn.Name.Name
	}
	return name + "." + fn.Name.Name
}

// firstDeprecation is the first "Deprecated:" paragraph among docs.
func firstDeprecation(docs []*ast.CommentGroup) string {
	for _, doc := range docs {
		if dep := deprecatedParagraph(doc); dep != "" {
			return dep
		}
	}
	return ""
}

// deprecatedParagraph is doc's "Deprecated:" paragraph, the Go convention
// (a paragraph of the doc comment that starts with it), on one line; empty
// when there is none. Line and block comments read the same (Text).
func deprecatedParagraph(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	for _, para := range strings.Split(doc.Text(), "\n\n") {
		if para = strings.TrimSpace(para); strings.HasPrefix(para, "Deprecated:") {
			return strings.Join(strings.Fields(para), " ")
		}
	}
	return ""
}

// Render writes the uses, each with what to use instead, and the files that
// could not be checked.
func (r *DeprecatedReport) Render(w io.Writer) error {
	if len(r.Uses) > 0 || len(r.Unchecked) == 0 {
		if err := RenderDeprecated(w, r.Uses); err != nil || len(r.Unchecked) == 0 {
			return err
		}
	}
	var b strings.Builder
	b.WriteString("Not checked (excluded by build constraints; rerun with their GOOS, GOARCH or tags, other than ignore): ")
	fmt.Fprintf(&b, "%d file(s) that may use deprecated framework APIs\n", len(r.Unchecked))
	for _, f := range r.Unchecked {
		symbols := "cannot tell which"
		if len(f.Symbols) > 0 {
			symbols = strings.Join(f.Symbols, ", ")
		}
		fmt.Fprintf(&b, "  %s: %s\n", f.File, symbols)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// RenderDeprecated writes the uses, each with what to use instead.
func RenderDeprecated(w io.Writer, uses []DeprecatedUse) error {
	var b strings.Builder
	if len(uses) == 0 {
		b.WriteString("No deprecated framework APIs used.\n")
	} else {
		fmt.Fprintf(&b, "Deprecated framework APIs used: %d\n", len(uses))
		for _, u := range uses {
			fmt.Fprintf(&b, "  %s:%d:%d: %s\n      %s\n", u.File, u.Line, u.Column, u.Symbol, u.Deprecation)
			if u.RemovableFrom != "" {
				removable := u.RemovableFrom
				if u.RemovableFromMajor != "" {
					removable += " (or " + u.RemovableFromMajor + ", if it comes first)"
				}
				fmt.Fprintf(&b, "      (deprecated in %s; the compatibility policy lets %s remove it)\n", u.Since, removable)
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
