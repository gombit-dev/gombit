// Package goimport adds an import to a Go file a generator edits, and refuses
// one the file could not use: a package whose name is already taken there
// leaves an application that does not compile (#469).
//
// gombit make resource and gombit make command both wire a package into files
// the developer owns, so what a name collides with is whatever those files
// hold, not a list the generators could keep.
package goimport

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// NameError is a package name a file cannot import: something there, or the
// language, already has it.
type NameError struct {
	// Name is the package name.
	Name string
	// File is the file that would import it.
	File string
	// Taken says what has the name.
	Taken string
}

func (e *NameError) Error() string {
	return fmt.Sprintf("package name %q cannot be imported in %s: %s", e.Name, e.File, e.Taken)
}

// Add imports importPath, a package named name, in file (the parsed
// filename), and returns the name file refers to it by. An import file already
// has stays as it is, under the alias it may have. A new one is unaliased, so
// Add returns a *NameError when name is predeclared or another import's.
//
// The names Add does not see, because the edit that uses the import comes
// after it, are Check's.
func Add(file *ast.File, filename, importPath, name string) (string, error) {
	if local, ok := localName(file, importPath, name); ok {
		return local, nil
	}
	switch {
	case types.Universe.Lookup(name) != nil:
		return "", &NameError{Name: name, File: filename, Taken: name + " is a predeclared Go identifier"}
	case name == "init" || name == "_":
		return "", &NameError{Name: name, File: filename, Taken: "Go does not allow a package of that name to be imported"}
	}
	for _, imp := range file.Imports {
		other, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		local := assumedName(other)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == name {
			return "", &NameError{Name: name, File: filename, Taken: fmt.Sprintf("the file already imports %q under that name", other)}
		}
	}
	insert(file, importPath)
	return name, nil
}

// Check reports whether src, the edited source of the Go file at filename (in
// dir), can use the import Add made: a *NameError when a package-level
// declaration of its package has the import's name, or when a local variable
// hides the import where src uses it as <name>.<sel>. name is the package's
// name, sel the member the edit refers to.
func Check(dir, filename string, src []byte, importPath, name, sel string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("parse %s: %w", filename, err)
	}
	local, ok := localName(file, importPath, name)
	if !ok {
		return nil
	}
	if declares(file, local) {
		return &NameError{Name: local, File: filename, Taken: "the file declares " + local}
	}
	if err := checkSiblings(dir, filename, file.Name.Name, local); err != nil {
		return err
	}
	return checkReferences(fset, file, filename, importPath, local, sel)
}

// checkSiblings looks for a package-level local in the other files of the
// package: Go refuses one that any file's import has the name of. A file that
// does not parse is read as far as it does: the compiler reports the rest.
func checkSiblings(dir, filename, pkg, local string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path.Dir(filename), err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || entry.Name() == path.Base(filename) {
			continue
		}
		sibling, _ := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, entry.Name()), nil, parser.SkipObjectResolution)
		if sibling == nil || sibling.Name == nil || sibling.Name.Name != pkg {
			continue
		}
		if declares(sibling, local) {
			return &NameError{Name: local, File: filename, Taken: fmt.Sprintf("%s declares %s", path.Join(path.Dir(filename), entry.Name()), local)}
		}
	}
	return nil
}

// checkReferences resolves every <local>.<sel> in file and reports one that is
// not the import's: a variable or parameter in scope there hides it. go/types
// does the scoping. Nothing is loaded, so every other error it finds (an
// import it cannot resolve, first of all) is expected and dropped.
func checkReferences(fset *token.FileSet, file *ast.File, filename, importPath, local, sel string) error {
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{
		Importer:                 noImporter{},
		Error:                    func(error) {},
		DisableUnusedImportCheck: true,
	}
	_, _ = conf.Check(file.Name.Name, fset, []*ast.File{file}, info)

	var hidden error
	ast.Inspect(file, func(n ast.Node) bool {
		ref, ok := n.(*ast.SelectorExpr)
		if !ok || hidden != nil {
			return hidden == nil
		}
		ident, ok := ref.X.(*ast.Ident)
		if !ok || ident.Name != local || ref.Sel.Name != sel {
			return true
		}
		obj := info.Uses[ident]
		if obj == nil {
			return true
		}
		if pkg, ok := obj.(*types.PkgName); ok && pkg.Imported().Path() == importPath {
			return true
		}
		hidden = &NameError{Name: local, File: filename, Taken: fmt.Sprintf("a local %s, in scope where the package is used, hides it", local)}
		return false
	})
	return hidden
}

type noImporter struct{}

func (noImporter) Import(string) (*types.Package, error) {
	return nil, errors.New("goimport: packages are not loaded")
}

// localName is the name file refers to importPath by, a package named name.
// A blank or dot import gives it none.
func localName(file *ast.File, importPath, name string) (string, bool) {
	for _, imp := range file.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || p != importPath {
			continue
		}
		if imp.Name == nil {
			return name, true
		}
		if imp.Name.Name != "_" && imp.Name.Name != "." {
			return imp.Name.Name, true
		}
	}
	return "", false
}

// declares reports whether file has a package-level declaration of name.
func declares(file *ast.File, name string) bool {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name == name {
				return true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.Name == name {
						return true
					}
				case *ast.ValueSpec:
					for _, ident := range s.Names {
						if ident.Name == name {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// assumedName is the name of the package at importPath, going by the path
// alone, as goimports assumes it: the last element, without a major version
// (huma/v2, yaml.v3) or a go- prefix.
func assumedName(importPath string) string {
	base := path.Base(importPath)
	if isMajorVersion(base) {
		if dir := path.Dir(importPath); dir != "." {
			base = path.Base(dir)
		}
	}
	base = strings.TrimPrefix(base, "go-")
	if i := strings.IndexFunc(base, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}); i >= 0 {
		base = base[:i]
	}
	return base
}

// isMajorVersion reports whether elem is a module's major version, v2 and up.
func isMajorVersion(elem string) bool {
	digits, ok := strings.CutPrefix(elem, "v")
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}

// insert appends the import to the file's first import declaration.
func insert(file *ast.File, importPath string) {
	spec := &ast.ImportSpec{
		Path: &ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(importPath)},
	}
	file.Imports = append(file.Imports, spec)

	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			continue
		}
		gen.Specs = append(gen.Specs, spec)
		if len(gen.Specs) > 1 && gen.Lparen == token.NoPos {
			gen.Lparen = 1
		}
		return
	}

	decl := &ast.GenDecl{
		Tok:    token.IMPORT,
		Lparen: 1,
		Specs:  []ast.Spec{spec},
	}
	file.Decls = append([]ast.Decl{decl}, file.Decls...)
}
