// Package wideint compares a column with an integer from a request that may not
// fit in it.
package wideint

import (
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// narrowTypes are the PostgreSQL integer types under bigint, as GORM or a type
// tag names them.
var narrowTypes = []string{"smallint", "int2", "smallserial", "serial2", "integer", "int", "int4", "serial", "serial4"}

// Arg is what to compare column of model with to compare it with value.
//
// PostgreSQL gives the parameter in `column = $1` the type of the column, and
// pgx then refuses to send 40000 for a smallint: the query fails, where SQLite
// and MySQL find no row. As a bigint it finds none there either, and still uses
// an index on the column. Everywhere else Arg is value: money and varchar have
// no operator for a bigint.
func Arg(db *gorm.DB, model any, column string, value any) any {
	switch value.(type) {
	case int, int64, uint:
	default:
		return value
	}
	if db.Name() != "postgres" || model == nil {
		return value
	}
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return value
	}
	field := stmt.Schema.LookUpField(column)
	if field == nil {
		return value
	}
	name := strings.Fields(strings.ToLower(db.DataTypeOf(field)))
	if len(name) == 0 || !slices.Contains(narrowTypes, name[0]) {
		return value
	}
	return clause.Expr{SQL: "CAST(? AS bigint)", Vars: []any{value}}
}
