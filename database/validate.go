package database

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// Validator is implemented by models that enforce domain invariants — rules
// that cross fields, rows, or models, such as "ownership windows must not
// overlap" or "confirm a rental only if every child resource is available".
//
// The framework runs Validate inside the write transaction on BOTH the API
// (generated handler Create/Save) and the admin data-plane write paths, via a
// GORM callback registered in Open. An invariant therefore has exactly one home
// and neither write surface can bypass it. tx is the transaction the write runs
// in, so Validate can query committed-but-in-flight state consistently.
//
// On an update Validate sees the row as the update leaves it, except that a
// column set to an SQL expression has its old value. When the model passed to
// db.Model isn't the row, the matching rows are read first.
//
// Return a *ValidationError (see NewValidationError) to surface field-level D10
// 422 responses; any other error aborts the write and maps to 500.
type Validator interface {
	Validate(ctx context.Context, tx *gorm.DB) error
}

// ValidationError is a domain validation failure raised by a model's Validate
// hook. MapPersistError maps it to a D10 422 validation_error, preserving the
// per-field messages.
type ValidationError struct {
	Message string
	Fields  map[string][]string
}

// NewValidationError builds a domain ValidationError. Pass nil fields for a
// message-only error.
func NewValidationError(message string, fields map[string][]string) *ValidationError {
	return &ValidationError{Message: message, Fields: fields}
}

// Error satisfies the error interface.
func (e *ValidationError) Error() string {
	if e == nil || e.Message == "" {
		return "validation failed"
	}
	return e.Message
}

// registerValidationCallback wires Validate into the GORM create and update
// callback chains so it runs before the SQL on every write path.
func registerValidationCallback(db *gorm.DB) error {
	create := db.Callback().Create().Before("gorm:create")
	if err := create.Register("gombit:validate", runValidate); err != nil {
		return fmt.Errorf("database: register create validate callback: %w", err)
	}
	update := db.Callback().Update().Before("gorm:update")
	if err := update.Register("gombit:validate", runValidateUpdate); err != nil {
		return fmt.Errorf("database: register update validate callback: %w", err)
	}
	return nil
}

// runValidate invokes Validate on the model value(s) being written, aborting the
// operation (and rolling back any surrounding transaction) on the first error.
func runValidate(db *gorm.DB) {
	if db.Error != nil || db.Statement == nil {
		return
	}
	switch rv := db.Statement.ReflectValue; rv.Kind() {
	case reflect.Slice, reflect.Array:
		_ = db.AddError(validateRows(db, rv, nil))
	case reflect.Struct:
		_ = db.AddError(validateValue(db, rv))
	default:
		// A create from a map: validate the model passed to db.Model() so the
		// hook still runs.
		mv := reflect.ValueOf(db.Statement.Model)
		for mv.Kind() == reflect.Pointer {
			mv = mv.Elem()
		}
		if mv.Kind() == reflect.Struct {
			_ = db.AddError(validateValue(db, mv))
		}
	}
}

// runValidateUpdate is runValidate for an update. One that writes the model
// itself (Save, Updates(&row)) is validated as it is. Any other has the new
// values in its Dest and the row, if anything, in its Model, so what is
// validated is a copy of the row with those values (issue #487).
//
// A model that isn't the row, as in db.Model(&Product{}).Where(...), leaves
// the rows to be read.
func runValidateUpdate(db *gorm.DB) {
	stmt := db.Statement
	if db.Error != nil || stmt == nil {
		return
	}
	if stmt.Schema == nil || writesModel(stmt) {
		runValidate(db)
		return
	}
	if !reflect.PointerTo(stmt.Schema.ModelType).Implements(validatorType) {
		return
	}
	if !modelIsLoaded(stmt) {
		_ = db.AddError(validateStoredRows(db))
		return
	}
	rv := stmt.ReflectValue
	if rv.Kind() == reflect.Struct {
		_ = db.AddError(validateValue(db, withAssigned(db, rv)))
		return
	}
	_ = db.AddError(validateRows(db, rv, withAssigned))
}

// writesModel reports whether an update writes its model, the row. One without
// a key, as in db.Where(...).Updates(&Product{Price: 20}), is no row.
func writesModel(stmt *gorm.Statement) bool {
	if reflect.ValueOf(stmt.Dest).Kind() != reflect.Pointer || stmt.Dest != stmt.Model {
		return false
	}
	rv := stmt.ReflectValue
	return rv.Kind() != reflect.Struct || len(primaryKeyConditions(stmt)) > 0
}

var validatorType = reflect.TypeFor[Validator]()

// modelIsLoaded reports whether an update's model is the row, or the rows, it
// changes. db.Model(&Product{}) only names the table, and
// db.Model(&Product{ID: id}) only the row.
func modelIsLoaded(stmt *gorm.Statement) bool {
	switch rv := stmt.ReflectValue; rv.Kind() {
	case reflect.Struct:
		return rowIsLoaded(stmt, rv)
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			row := indirect(rv.Index(i))
			if row.Kind() != reflect.Struct || !rowIsLoaded(stmt, row) {
				return false
			}
		}
		return rv.Len() > 0
	}
	return false
}

func rowIsLoaded(stmt *gorm.Statement, rv reflect.Value) bool {
	if rv.Type() != stmt.Schema.ModelType {
		return false
	}
	ctx := statementContext(stmt)
	for _, f := range stmt.Schema.PrimaryFields {
		if _, zero := f.ValueOf(ctx, rv); zero {
			return false
		}
	}
	onlyKey := true
	for _, f := range stmt.Schema.FieldsByDBName {
		if f.PrimaryKey {
			continue
		}
		if _, zero := f.ValueOf(ctx, rv); !zero {
			return true
		}
		onlyKey = false
	}
	return onlyKey && len(stmt.Schema.PrimaryFields) > 0
}

// validateBatchSize is how many rows validateStoredRows holds at a time.
const validateBatchSize = 500

// validateStoredRows validates the rows an update matches, read in its
// transaction and, where the database can, locked until it ends.
func validateStoredRows(db *gorm.DB) error {
	stmt := db.Statement
	q := db.Session(&gorm.Session{NewDB: true}).Model(reflect.New(stmt.Schema.ModelType).Interface())
	q.Statement.Table, q.Statement.TableExpr = stmt.Table, stmt.TableExpr
	if stmt.Unscoped {
		q = q.Unscoped()
	}

	conditions := primaryKeyConditions(stmt)
	if where, ok := stmt.Clauses["WHERE"].Expression.(clause.Where); ok {
		conditions = append(conditions, clause.And(where.Exprs...))
	}
	if len(conditions) == 0 && !db.AllowGlobalUpdate {
		return nil // GORM refuses the update
	}
	if len(conditions) > 0 {
		q = q.Clauses(clause.Where{Exprs: conditions})
	}
	lock := clause.Locking{Strength: clause.LockingStrengthUpdate}
	if from, ok := stmt.Clauses["FROM"].Expression.(clause.From); ok && slices.Contains(stmt.BuildClauses, "FROM") {
		// UPDATE t SET ... FROM x joins x to t.
		from.Tables = append([]clause.Table{{Name: clause.CurrentTable}}, from.Tables...)
		// FOR UPDATE OF takes no schema.
		lock.Table = clause.Table{Name: stmt.Table[strings.LastIndex(stmt.Table, ".")+1:]}
		q = q.Clauses(from, clause.Select{Expression: clause.Expr{SQL: "?.*", Vars: []any{lock.Table}}})
	}
	if err := lockSQLite(q, stmt.Schema); err != nil {
		return err
	}
	q = q.Clauses(lock)

	rows := reflect.New(reflect.SliceOf(stmt.Schema.ModelType))
	validate := func(*gorm.DB, int) error { return validateRows(db, rows.Elem(), withAssigned) }

	limit, limited := stmt.Clauses["LIMIT"].Expression.(clause.Limit)
	limited = limited && slices.Contains(stmt.BuildClauses, "LIMIT")
	if !limited && len(stmt.Schema.PrimaryFields) == 1 {
		return q.FindInBatches(rows.Interface(), validateBatchSize, validate).Error
	}
	if limited {
		q = q.Clauses(limit)
		if order, ok := stmt.Clauses["ORDER BY"].Expression.(clause.OrderBy); ok {
			q = q.Clauses(order)
		}
	}
	if err := q.Find(rows.Interface()).Error; err != nil {
		return err
	}
	return validate(nil, 0)
}

// lockSQLite takes SQLite's write lock for the transaction of q, a query on
// model, by an update of no row. SQLite has no FOR UPDATE, and refuses at once,
// whatever its busy timeout, the write of a transaction that has read when
// another connection wrote in between.
func lockSQLite(q *gorm.DB, model *schema.Schema) error {
	if q.Name() != "sqlite" {
		return nil
	}
	for _, name := range model.DBNames {
		if !model.FieldsByDBName[name].Updatable {
			continue
		}
		column := clause.Column{Name: name}
		return q.Session(&gorm.Session{}).
			Exec("UPDATE ? SET ? = ? WHERE 0", clause.Table{Name: clause.CurrentTable}, column, column).Error
	}
	return nil
}

// primaryKeyConditions are the conditions GORM adds to an update for the keys
// its model has.
func primaryKeyConditions(stmt *gorm.Statement) []clause.Expression {
	ctx := statementContext(stmt)
	keys := stmt.Schema.PrimaryFields
	switch rv := stmt.ReflectValue; rv.Kind() {
	case reflect.Struct:
		var conditions []clause.Expression
		for _, f := range keys {
			if value, zero := f.ValueOf(ctx, rv); !zero {
				conditions = append(conditions, clause.Eq{Column: clause.Column{Table: clause.CurrentTable, Name: f.DBName}, Value: value})
			}
		}
		return conditions
	case reflect.Slice, reflect.Array:
		if rv.Len() == 0 || len(keys) == 0 {
			return nil
		}
		_, values := schema.GetIdentityFieldValuesMap(ctx, rv, keys)
		if len(values) == 0 {
			return nil
		}
		column, in := schema.ToQueryValues(clause.CurrentTable, stmt.Schema.PrimaryFieldDBNames, values)
		return []clause.Expression{clause.IN{Column: column, Values: in}}
	}
	return nil
}

// withAssigned returns a copy of row, a value of the statement's model, with
// the values the update in db writes. An SQL expression has no value yet, so
// its column keeps the row's.
func withAssigned(db *gorm.DB, row reflect.Value) reflect.Value {
	stmt := db.Statement
	ctx := statementContext(stmt)
	out := reflect.New(row.Type()).Elem()
	out.Set(row)
	forEachAssigned(db, false, stmt.Schema.FieldsByDBName, func(a assignedValue) {
		var value any
		if a.Value.IsValid() {
			if a.FromStruct && !a.Selected && a.Value.IsZero() {
				return // Updates(struct) skips it
			}
			value = a.Value.Interface()
		}
		switch value.(type) {
		case clause.Expression, *gorm.DB:
			return
		}
		unshareEmbedded(a.Field, out)
		field := a.Field.ReflectValueOf(ctx, out)
		old := reflect.New(field.Type()).Elem()
		old.Set(field)
		// Set writes through a pointer it finds, which is the row's.
		field.SetZero()
		if err := a.Field.Set(ctx, out, value); err != nil {
			field.Set(old) // the database is the one to refuse it
		}
	})
	return out
}

// unshareEmbedded copies the embedded structs that row reaches f through by a
// pointer, which a copy of a row shares with it.
func unshareEmbedded(f *schema.Field, row reflect.Value) {
	path := f.StructField.Index
	for _, i := range path[:len(path)-1] {
		if i >= 0 {
			row = row.Field(i)
			continue
		}
		// GORM's index of a pointer.
		pointer := row.Field(-i - 1)
		embedded := reflect.New(pointer.Type().Elem())
		if !pointer.IsNil() {
			embedded.Elem().Set(pointer.Elem())
		}
		pointer.Set(embedded)
		row = embedded.Elem()
	}
}

// validateRows validates each of rows, or what change makes of it.
func validateRows(db *gorm.DB, rows reflect.Value, change func(*gorm.DB, reflect.Value) reflect.Value) error {
	for i := 0; i < rows.Len(); i++ {
		row := rows.Index(i)
		if change != nil {
			row = change(db, indirect(row))
		}
		if err := validateValue(db, row); err != nil {
			return err
		}
	}
	return nil
}

func validateValue(db *gorm.DB, rv reflect.Value) error {
	v, ok := asValidator(rv)
	if !ok {
		return nil
	}
	// Validate must not run queries against the in-flight Create/Update
	// statement (that reuse corrupts it — GORM's own hook dispatcher passes a
	// NewDB session for the same reason). A NewDB session keeps the ConnPool, so
	// Validate still sees the surrounding transaction.
	return v.Validate(statementContext(db.Statement), db.Session(&gorm.Session{NewDB: true}))
}

func asValidator(rv reflect.Value) (Validator, bool) {
	// Prefer the addressable (pointer-receiver) form so a Validate defined on
	// *T is found; fall back to the value form.
	if rv.CanAddr() {
		if v, ok := rv.Addr().Interface().(Validator); ok {
			return v, true
		}
	}
	if rv.CanInterface() {
		v, ok := rv.Interface().(Validator)
		return v, ok
	}
	return nil, false
}

func statementContext(stmt *gorm.Statement) context.Context {
	if stmt.Context == nil {
		return context.Background()
	}
	return stmt.Context
}

func indirect(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}
