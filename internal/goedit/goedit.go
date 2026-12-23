// Package goedit edits Go files the developer owns, for the generators that
// wire a package into them (gombit make resource, gombit make command).
//
// The syntax tree says where an edit goes; the edit itself is text inserted
// into the source. A node added to the tree has no position, and go/printer
// places comments by position, so it prints the comments nearby inside the new
// node, or fails on them (#477).
package goedit

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strconv"
)

// File is a Go source file and the insertions to make in it.
type File struct {
	// Name is what errors call the file.
	Name string
	// AST is the file as it was parsed. Insertions do not change it.
	AST *ast.File

	fset  *token.FileSet
	src   []byte
	edits []edit
}

type edit struct {
	offset int
	text   string
}

// Parse reads src, the source of the file name.
func Parse(name string, src []byte) (*File, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	return &File{Name: name, AST: file, fset: fset, src: src}, nil
}

// Source is the file with its insertions made, formatted. Without any, it is
// the source as it was.
func (f *File) Source() ([]byte, error) {
	if len(f.edits) == 0 {
		return f.src, nil
	}
	edits := slices.Clone(f.edits)
	slices.SortStableFunc(edits, func(a, b edit) int { return a.offset - b.offset })
	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		out.Write(f.src[last:e.offset])
		out.WriteString(e.text)
		last = e.offset
	}
	out.Write(f.src[last:])
	formatted, err := format.Source(out.Bytes())
	if err != nil {
		return nil, fmt.Errorf("format %s: %w", f.Name, err)
	}
	return formatted, nil
}

// Text is the source of node.
func (f *File) Text(node ast.Node) string {
	return string(f.src[f.offset(node.Pos()):f.offset(node.End())])
}

// Resolve says what each name in the file refers to. Nothing is loaded, so
// what comes from another file or package has no type.
func (f *File) Resolve() *types.Info { return f.check(nothing{}) }

func (f *File) check(importer types.Importer) *types.Info {
	info := &types.Info{
		Types:  map[ast.Expr]types.TypeAndValue{},
		Defs:   map[*ast.Ident]types.Object{},
		Uses:   map[*ast.Ident]types.Object{},
		Scopes: map[ast.Node]*types.Scope{},
	}
	// Most of what go/types reports is about packages it could not load.
	conf := types.Config{Importer: importer, Error: func(error) {}, DisableUnusedImportCheck: true}
	_, _ = conf.Check(f.AST.Name.Name, f.fset, []*ast.File{f.AST}, info)
	return info
}

type nothing struct{}

func (nothing) Import(string) (*types.Package, error) { return nil, errNotLoaded }

var errNotLoaded = errors.New("goedit: package is not loaded")

// AddImport imports path, unaliased, after the file's other imports.
func (f *File) AddImport(path string) {
	quoted := strconv.Quote(path)
	var after ast.Node = f.AST.Name
	for _, decl := range f.AST.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			continue
		}
		after = gen
		if importsC(gen) {
			// cgo reads the comment above the declaration, and only when it
			// imports nothing else.
			continue
		}
		switch {
		case len(gen.Specs) == 0:
			f.insert(f.offset(gen.Lparen)+1, "\n"+quoted+"\n")
		case gen.Lparen.IsValid():
			f.insertLineAfter(gen.Specs[len(gen.Specs)-1].End(), quoted)
		default:
			f.insert(f.offset(gen.Specs[0].Pos()), "(\n")
			f.insertLineAfter(gen.End(), quoted+"\n)")
		}
		return
	}
	f.insertLineAfter(after.End(), "\nimport (\n"+quoted+"\n)")
}

func importsC(decl *ast.GenDecl) bool {
	return slices.ContainsFunc(decl.Specs, func(spec ast.Spec) bool {
		imp, ok := spec.(*ast.ImportSpec)
		return ok && imp.Path.Value == `"C"`
	})
}

// ErrSpread is a call whose last argument is a slice passed with `...`, which
// takes no argument after it.
var ErrSpread = errors.New("the call passes a slice with `...`")

// AppendArg adds arg, an expression, as the last argument of call.
func (f *File) AppendArg(call *ast.CallExpr, arg string) error {
	if call.Ellipsis.IsValid() {
		return ErrSpread
	}
	if len(call.Args) == 0 {
		// The comma is for a closing parenthesis on another line; formatting
		// drops it from one on the same line.
		f.insert(f.offset(call.Lparen)+1, arg+",")
		return nil
	}
	comma := f.comma(call.Args[len(call.Args)-1].End(), call.Rparen)
	if comma < 0 {
		f.insert(f.offset(call.Rparen), ", "+arg)
		return nil
	}
	if end, eol := f.restOfLine(comma + 1); eol {
		f.insert(end, "\n"+arg+",")
		return nil
	}
	f.insert(f.offset(call.Rparen), " "+arg)
	return nil
}

// comma is the offset of the comma between from and to, where there is nothing
// else but space and comments, or -1.
func (f *File) comma(from, to token.Pos) int {
	for i := f.offset(from); i < f.offset(to); i++ {
		if next := f.skipComment(i); next > i {
			i = next - 1
			continue
		}
		if f.src[i] == ',' {
			return i
		}
	}
	return -1
}

// AppendStmt adds stmt as the last statement of body, or before the return
// that ends it.
func (f *File) AppendStmt(body *ast.BlockStmt, stmt string) {
	if n := len(body.List); n > 0 {
		if ret, ok := body.List[n-1].(*ast.ReturnStmt); ok {
			f.insertLineBefore(ret, stmt)
			return
		}
		f.insertLineAfter(body.List[n-1].End(), stmt)
		return
	}
	if !f.startsLine(body.Rbrace) {
		stmt = "\n" + stmt
	}
	f.insert(f.offset(body.Rbrace), stmt+"\n")
}

// insertLineAfter puts text on a line of its own below the one end is on. The
// comment that ends that line stays on it.
func (f *File) insertLineAfter(end token.Pos, text string) {
	offset, eol := f.restOfLine(f.offset(end))
	if !eol {
		text += "\n"
	}
	f.insert(offset, "\n"+text)
}

// insertLineBefore puts text on a line of its own above node and the comment
// directly above it.
func (f *File) insertLineBefore(node ast.Node, text string) {
	start := node.Pos()
	for _, group := range slices.Backward(f.AST.Comments) {
		if group.Pos() >= start {
			continue
		}
		if f.line(group.End()) < f.line(start)-1 || !f.startsLine(group.Pos()) {
			break
		}
		start = group.Pos()
	}
	f.insert(f.offset(start), text+"\n")
}

func (f *File) insert(offset int, text string) {
	f.edits = append(f.edits, edit{offset: offset, text: text})
}

func (f *File) offset(pos token.Pos) int { return f.fset.File(pos).Offset(pos) }

func (f *File) line(pos token.Pos) int { return f.fset.PositionFor(pos, false).Line }

// startsLine reports whether pos has only space before it on its line.
func (f *File) startsLine(pos token.Pos) bool {
	before := f.src[:f.offset(pos)]
	before = before[bytes.LastIndexByte(before, '\n')+1:]
	return len(bytes.TrimSpace(before)) == 0
}

// restOfLine skips the space, semicolons and comments at offset, the end of a
// node. It returns the offset it stopped at, and whether that ends the line.
func (f *File) restOfLine(offset int) (int, bool) {
	for offset < len(f.src) {
		if next := f.skipComment(offset); next > offset {
			offset = next
			continue
		}
		switch f.src[offset] {
		case ' ', '\t', '\r', ';':
			offset++
		case '\n':
			return offset, true
		default:
			return offset, false
		}
	}
	return offset, true
}

// skipComment returns the offset after the comment that starts at offset, or
// offset when none does. A line comment ends before its newline.
func (f *File) skipComment(offset int) int {
	rest := f.src[offset:]
	switch {
	case bytes.HasPrefix(rest, []byte("//")):
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			return offset + i
		}
		return len(f.src)
	case bytes.HasPrefix(rest, []byte("/*")):
		if i := bytes.Index(rest[2:], []byte("*/")); i >= 0 {
			return offset + 2 + i + 2
		}
	}
	return offset
}
