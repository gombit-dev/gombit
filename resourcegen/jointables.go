package resourcegen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gorm.io/gorm/schema"

	"github.com/gombit-dev/gombit/migrations"
)

// checkJoinTables fails when the resource's model and one that the app already
// migrates would share a many-to-many join table: CarTag maps to car_tags, the
// join table of Car.Tags. GORM then loads neither, so the migration of this
// resource fails, and that of every later one (#729). Like checkReservedTables
// it runs while planning, before anything is written.
//
// models are the app's, this resource's own among them. Their join tables are
// read from their source, not from a built app: the packages may not compile
// now, which other checks report, so a model that cannot be read is skipped.
func checkJoinTables(workDir, module string, name ResourceName, fields []Field, self migrations.Model, models []migrations.Model) error {
	tables := resourceTables(name, fields)
	own, joins := tables[0], map[string]string{} // join table -> this resource's field
	i := 1
	for _, f := range fields {
		if f.Type == FieldManyToMany {
			joins[tables[i]] = f.Name
			i++
		}
	}
	for _, model := range models {
		dir, inModule := strings.CutPrefix(model.ImportPath, module+"/")
		if !inModule || model == self {
			continue
		}
		table, others := modelTables(filepath.Join(workDir, filepath.FromSlash(dir)), model.TypeName)
		if field, taken := others[own]; taken {
			return fmt.Errorf("resourcegen: resource name %q maps to table %q, which is already the join table of %s.%s; choose another name", name.Input, own, model.TypeName, field)
		}
		for join, field := range joins {
			if join == table {
				return fmt.Errorf("resourcegen: the many_to_many field %q of resource %q makes the join table %q, which is already the table of %s; choose another resource or field name", field, name.Input, join, model.TypeName)
			}
			if other, taken := others[join]; taken {
				return fmt.Errorf("resourcegen: the many_to_many field %q of resource %q makes the join table %q, which is already the join table of %s.%s; choose another resource or field name", field, name.Input, join, model.TypeName, other)
			}
		}
	}
	return nil
}

// modelTables reads the model typeName from the package in dir: its table, and
// the field that makes each of its join tables. The table is "" when only the
// running program knows it (a TableName method that computes it).
func modelTables(dir, typeName string) (table string, joins map[string]string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil
	}
	structs := map[string]namedDecl{}
	table = schema.NamingStrategy{}.TableName(typeName)
	fset := token.NewFileSet()
	for _, entry := range entries {
		file := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		// A file with a syntax error is read as far as it goes.
		parsed, _ := parser.ParseFile(fset, filepath.Join(dir, file), nil, parser.SkipObjectResolution)
		if parsed == nil {
			continue
		}
		for _, decl := range parsed.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.Name == "TableName" && receiverType(d) == typeName {
					table = returnedString(d)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						structs[ts.Name.Name] = namedDecl{expr: ts.Type}
					}
				}
			}
		}
	}
	joins = map[string]string{}
	collectJoinTables(typeName, structs, joins, map[string]bool{})
	return table, joins
}

// collectJoinTables adds the join tables of the struct typeName, and of the
// package's structs it embeds.
func collectJoinTables(typeName string, structs map[string]namedDecl, joins map[string]string, seen map[string]bool) {
	decl, ok := structs[typeName]
	if !ok || seen[typeName] {
		return
	}
	seen[typeName] = true
	st, _, err := resolveStruct(typeName, decl, structs, map[string]struct{}{})
	if err != nil {
		return
	}
	for _, field := range st.Fields.List {
		if gormTagIgnored(field.Tag) {
			continue
		}
		if len(field.Names) == 0 {
			collectJoinTables(strings.TrimPrefix(canonicalType(field.Type, fileScope{}), "*"), structs, joins, seen)
			continue
		}
		if join := schema.ParseTagSetting(gormTag(field.Tag), ";")["MANY2MANY"]; join != "" {
			joins[schema.NamingStrategy{}.JoinTableName(join)] = field.Names[0].Name
		}
	}
}

// receiverType is the name of the type d is a method of, "" for a function.
func receiverType(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) != 1 {
		return ""
	}
	return strings.TrimPrefix(canonicalType(d.Recv.List[0].Type, fileScope{}), "*")
}

// returnedString is the string literal that d's body returns, and nothing else.
func returnedString(d *ast.FuncDecl) string {
	if d.Body == nil || len(d.Body.List) != 1 {
		return ""
	}
	ret, ok := d.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return ""
	}
	lit, ok := ret.Results[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return value
}
