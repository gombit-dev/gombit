package admin

import (
	"database/sql"
	"encoding"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/gombit-dev/gombit/field"
	"github.com/gombit-dev/gombit/resourcepolicy"
	"github.com/gombit-dev/gombit/types"
	"github.com/google/uuid"
)

// FieldsFrom derives a default []Field from model at registration time.
// It may use reflect on this one type. Do not call it from request handlers.
//
// Name comes from the json tag when present, otherwise the GORM column /
// snake_case of the exported field name. Type is inferred from the Go type.
// Read, write, and hidden follow resourcepolicy — the same gombit tag the
// generated API uses — so a column cannot be secret on the public contract
// and editable here. An auto-increment primary key and GORM timestamps stay
// read-only. A manual primary key stays in the create request and is
// required; update rejects a different key. GORM created_at / updated_at
// are included when the policy leaves them on the response.
func FieldsFrom(model any) ([]Field, error) {
	sch, err := parseSchema(model)
	if err != nil {
		return nil, err
	}
	byCol, err := columnPolicy(sch)
	if err != nil {
		return nil, err
	}
	// UniqueIndex stays empty until indexes are parsed. one_to_one is that
	// single-column unique index, not the raw uniqueIndex tag key.
	sch.ParseIndexes()
	// Foreign-key columns of belongs_to relationships become a relation field
	// (a picker), not a bare integer input (#223).
	belongsToFK := belongsToByFK(sch)
	fields := make([]Field, 0, len(sch.Fields))
	for _, sf := range sch.Fields {
		if sf == nil || !sf.StructField.IsExported() {
			continue
		}
		if sf.DBName == "" {
			continue
		}
		if sf.StructField.Type == reflect.TypeOf(gorm.DeletedAt{}) {
			continue
		}
		name := jsonFieldName(sf)
		if name == "" || name == "-" {
			continue
		}
		pol, ok := byCol[sf.DBName]
		if !ok || sch.FieldsByDBName[sf.DBName] != sf {
			continue
		}
		// Hidden on the public contract (gombit:"-", gombit:"server", and
		// soft-delete). Create obligations for those columns are recorded
		// separately so a required server value is not stored as zero.
		if !pol.InRequest && !pol.InResponse {
			continue
		}
		// Auto-increment keys are out of the request, so they stay read-only
		// and the database fills them. A manual primary key is in the
		// request: create accepts it, and update rejects a different value
		// so Save cannot insert a second row. Required follows
		// NeedsCreateValue, which treats a primary key with no default as
		// required even when GORM did not mark it NOT NULL.
		readOnly := !pol.InRequest
		required := pol.InRequest && pol.NeedsCreateValue() && sf.FieldType.Kind() != reflect.Pointer
		writeOnly := pol.InRequest && !pol.InResponse
		if rel, ok := belongsToFK[sf.DBName]; ok {
			fields = append(fields, Field{
				Name:      name,
				Type:      TypeRelation,
				Required:  required,
				ReadOnly:  readOnly,
				WriteOnly: writeOnly,
				Column:    sf.DBName,
				Related: &Relation{
					Kind:       relationKindForFK(sf),
					Slug:       rel.FieldSchema.Table,
					LabelField: labelFieldFor(rel.FieldSchema),
				},
			})
			continue
		}
		typ := inferFieldType(sf)
		if typ == "" {
			// A kind with no admin wire: leave the column out rather than
			// fail the registration.
			continue
		}
		fields = append(fields, Field{
			Name:      name,
			Type:      typ,
			Required:  required,
			ReadOnly:  readOnly,
			WriteOnly: writeOnly,
			Column:    sf.DBName,
		})
	}
	// Many-to-many associations are not in sch.Fields (they have no column), so
	// they would otherwise be dropped from the admin entirely (#221/#223). Emit
	// a relation field for each so it round-trips as a list of related ids. The
	// target slug defaults to the related table name (the gombit slug
	// convention); override it with an explicit admin.Field if it differs.
	for _, rel := range sch.Relationships.Many2Many {
		if rel == nil || rel.Field == nil || rel.FieldSchema == nil {
			continue
		}
		fields = append(fields, Field{
			Name: relationFieldName(rel.Field),
			Type: TypeRelation,
			Related: &Relation{
				Kind:       RelManyToMany,
				Slug:       rel.FieldSchema.Table,
				LabelField: labelFieldFor(rel.FieldSchema),
			},
		})
	}
	// has_many associations are also columnless; emit a read-only relation field
	// so the related children's ids appear (read only) rather than being dropped.
	for _, rel := range sch.Relationships.HasMany {
		if rel == nil || rel.Field == nil || rel.FieldSchema == nil {
			continue
		}
		fields = append(fields, Field{
			Name:     relationFieldName(rel.Field),
			Type:     TypeRelation,
			ReadOnly: true,
			Related: &Relation{
				Kind:       RelHasMany,
				Slug:       rel.FieldSchema.Table,
				LabelField: labelFieldFor(rel.FieldSchema),
			},
		})
	}
	return fields, nil
}

func columnPolicy(sch *schema.Schema) (map[string]resourcepolicy.Resolved, error) {
	in, err := resourcepolicy.FromSchema(sch)
	if err != nil {
		return nil, err
	}
	resolved, err := resourcepolicy.ResolveAll(in)
	if err != nil {
		return nil, err
	}
	out := make(map[string]resourcepolicy.Resolved, len(resolved))
	for _, r := range resolved {
		if r.Column != "" {
			out[r.Column] = r
		}
	}
	return out, nil
}

// serverCreateNames lists columns whose create value must come from a hook.
// Hidden columns stay out of the admin field list, but create still has to
// fail for them: the resolved policy is the source, not the fields that
// survived the visibility filter. Names prefer the admin field name when
// the column is visible.
func serverCreateNames(sch *schema.Schema, fields []Field) ([]string, error) {
	byCol, err := columnPolicy(sch)
	if err != nil {
		return nil, err
	}
	nameOf := make(map[string]string, len(fields))
	for _, f := range fields {
		col := f.Column
		if col == "" {
			col = f.Name
		}
		nameOf[col] = f.Name
	}
	var out []string
	for col, r := range byCol {
		if r.CreateSource != resourcepolicy.CreateSourceServer || !r.NeedsCreateValue() {
			continue
		}
		if name, ok := nameOf[col]; ok {
			out = append(out, name)
		} else {
			out = append(out, col)
		}
	}
	sort.Strings(out)
	return out, nil
}

func parseSchema(model any) (*schema.Schema, error) {
	if model == nil {
		return nil, fmt.Errorf("admin: nil model")
	}
	rv := reflect.ValueOf(model)
	if rv.Kind() != reflect.Pointer {
		ptr := reflect.New(rv.Type())
		ptr.Elem().Set(rv)
		model = ptr.Interface()
	} else if rv.IsNil() {
		model = reflect.New(rv.Type().Elem()).Interface()
	}
	sch, err := schema.Parse(model, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		return nil, fmt.Errorf("admin: parse schema: %w", err)
	}
	return sch, nil
}

func jsonFieldName(sf *schema.Field) string {
	tag := sf.StructField.Tag.Get("json")
	if tag != "" {
		name, _, _ := strings.Cut(tag, ",")
		name = strings.TrimSpace(name)
		if name != "" {
			return name
		}
	}
	if sf.DBName != "" {
		return sf.DBName
	}
	return toSnake(sf.Name)
}

func inferFieldType(sf *schema.Field) FieldType {
	return FieldType(field.KindFromGo(sf.FieldType, string(sf.DataType)).AdminWire())
}

// relationKindForFK is one_to_one when the foreign key is a single unique
// column, and belongs_to otherwise. Uniqueness is what GORM computed in
// ParseIndexes: the unique tag, or a single-column unique index. A composite
// uniqueIndex is not a unique column, and the raw UNIQUEINDEX tag key is not
// consulted.
func relationKindForFK(sf *schema.Field) string {
	if sf == nil {
		return RelBelongsTo
	}
	if sf.Unique || sf.UniqueIndex != "" {
		return RelOneToOne
	}
	return RelBelongsTo
}

// belongsToByFK maps each belongs_to foreign-key column (on this schema) to its
// relationship, so FieldsFrom can render the FK as a picker.
func belongsToByFK(sch *schema.Schema) map[string]*schema.Relationship {
	out := map[string]*schema.Relationship{}
	for _, rel := range sch.Relationships.BelongsTo {
		if rel == nil || rel.FieldSchema == nil {
			continue
		}
		for _, ref := range rel.References {
			if ref != nil && ref.ForeignKey != nil && ref.ForeignKey.DBName != "" {
				out[ref.ForeignKey.DBName] = rel
			}
		}
	}
	return out
}

// labelFieldFor picks a human label for a related model — the JSON field name
// of its "name" column when present, otherwise empty (the picker falls back to
// the primary key). It returns the field name, not the SQL column: label_field
// sits next to other field names in meta (ADR-013), and the SPA indexes it as a
// key of the data-plane list row (whose keys are field names, not columns).
func labelFieldFor(sch *schema.Schema) string {
	for _, f := range sch.Fields {
		if f != nil && f.DBName == "name" {
			return jsonFieldName(f)
		}
	}
	return ""
}

// detectVersionField finds an integer column named "version" for optimistic
// locking. Pointer and non-integer "version" columns are ignored.
func detectVersionField(sch *schema.Schema) *versionField {
	for _, sf := range sch.Fields {
		if sf == nil || sf.DBName != "version" {
			continue
		}
		// Only a non-pointer integer column drives optimistic locking. A pointer
		// version column is ignored (reflectVersionInt/Set no-op on pointers, so
		// admitting it would guard on version=0 and never bump).
		switch sf.FieldType.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		default:
			return nil
		}
		index := sf.StructField.Index
		return &versionField{
			name:   jsonFieldName(sf),
			column: sf.DBName,
			get:    func(inst any) int64 { return reflectVersionInt(inst, index) },
			set:    func(inst any, v int64) { reflectSetVersionInt(inst, index, v) },
		}
	}
	return nil
}

func reflectVersionInt(inst any, index []int) int64 {
	rv := reflect.ValueOf(inst)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return 0
		}
		rv = rv.Elem()
	}
	f := rv.FieldByIndex(index)
	switch f.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return f.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := f.Uint()
		if u > math.MaxInt64 {
			return math.MaxInt64
		}
		return int64(u)
	default:
		return 0
	}
}

func reflectSetVersionInt(inst any, index []int, v int64) {
	rv := reflect.ValueOf(inst)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return
		}
		rv = rv.Elem()
	}
	f := rv.FieldByIndex(index)
	if !f.CanSet() {
		return
	}
	switch f.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f.SetInt(v)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v >= 0 {
			f.SetUint(uint64(v))
		}
	}
}

func derivePK(sch *schema.Schema) (name, column string, ft FieldType, err error) {
	for _, sf := range sch.PrimaryFields {
		if sf == nil {
			continue
		}
		return jsonFieldName(sf), sf.DBName, inferFieldType(sf), nil
	}
	for _, sf := range sch.Fields {
		if sf != nil && sf.PrimaryKey {
			return jsonFieldName(sf), sf.DBName, inferFieldType(sf), nil
		}
	}
	return "", "", "", fmt.Errorf("admin: model has no primary key")
}

func matchSchemaField(sch *schema.Schema, f Field) *schema.Field {
	// An explicit Column names the schema field, alone: the field's
	// accessors and its SQL identity must be one schema field, so Name is
	// not consulted (a Name matching an earlier field would otherwise bind
	// the accessors to it while the column named another).
	if f.Column != "" {
		return sch.FieldsByDBName[f.Column]
	}
	for _, sf := range sch.Fields {
		if sf == nil {
			continue
		}
		if jsonFieldName(sf) == f.Name || sf.DBName == f.Name || sf.Name == f.Name {
			return sf
		}
	}
	return nil
}

func implicitTimestampColumns(sch *schema.Schema) map[string]implicitColumn {
	out := map[string]implicitColumn{}
	for _, sf := range sch.Fields {
		if sf == nil {
			continue
		}
		var name string
		switch {
		case sf.AutoCreateTime > 0 || sf.DBName == ImplicitCreatedAt:
			name = ImplicitCreatedAt
		case sf.AutoUpdateTime > 0 || sf.DBName == ImplicitUpdatedAt:
			name = ImplicitUpdatedAt
		default:
			continue
		}
		if sf.DBName == "" {
			continue
		}
		out[name] = implicitColumn{
			column: sf.DBName,
			get:    makeGetter(sf.StructField.Index, TypeDateTime),
		}
	}
	return out
}

func makeGetter(index []int, ft FieldType) func(any) any {
	return func(inst any) any {
		rv := reflect.ValueOf(inst)
		if rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				return nil
			}
			rv = rv.Elem()
		}
		field := rv.FieldByIndex(index)
		if !field.IsValid() {
			return nil
		}
		if field.Kind() == reflect.Pointer {
			if field.IsNil() {
				return nil
			}
			field = field.Elem()
		}
		val := field.Interface()
		if ft == TypeDate {
			switch t := val.(type) {
			case time.Time:
				return t.Format(time.DateOnly)
			case types.Date:
				return t.String()
			}
		}
		return val
	}
}

func makeSetter(index []int, ft FieldType, destType reflect.Type) func(any, any) error {
	return func(inst any, raw any) error {
		coerced, err := coerceValue(raw, ft)
		if err != nil {
			return err
		}
		rv := reflect.ValueOf(inst)
		if rv.Kind() == reflect.Pointer {
			rv = rv.Elem()
		}
		field := rv.FieldByIndex(index)
		if !field.CanSet() {
			return fmt.Errorf("field is not settable")
		}
		// JSON null (coerced == nil) clears the dest: nil pointer, "", zero
		// time, or a nil json.RawMessage/[]byte. Missing PATCH keys never
		// reach this setter, so the update stays partial.
		assigned, err := convertTo(coerced, destType)
		if err != nil {
			return err
		}
		field.Set(assigned)
		return nil
	}
}

func isIntegerKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// integerFits refuses an integer the destination's Go kind cannot hold, which
// reflect.Value.Convert would wrap: 300 into an int8 became 44, -5 into a uint
// 18446744073709551611, a value the database then could not read back
// (issue #448).
func integerFits(src reflect.Value, dest reflect.Type) error {
	var n int64
	switch src.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n = src.Int()
	case reflect.Float32, reflect.Float64:
		// A field declared float (or json) over an integer Go field: Convert
		// would truncate 3.7 to 3 and wrap 300 into an int8.
		if !isIntegerKind(dest.Kind()) {
			return nil
		}
		v, err := floatToInt64(src.Float())
		if err != nil {
			return err
		}
		n = v
	default:
		return nil
	}
	switch dest.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if reflect.Zero(dest).OverflowInt(n) {
			bits := dest.Bits()
			return fmt.Errorf("must be between %d and %d", int64(-1)<<(bits-1), int64(1)<<(bits-1)-1)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n < 0 || reflect.Zero(dest).OverflowUint(uint64(n)) {
			if bits := dest.Bits(); bits < 64 {
				return fmt.Errorf("must be between 0 and %d", uint64(1)<<bits-1)
			}
			return fmt.Errorf("must not be negative")
		}
	}
	return nil
}

func convertTo(val any, dest reflect.Type) (reflect.Value, error) {
	if val == nil {
		return reflect.Zero(dest), nil
	}
	if dest.Kind() == reflect.Pointer {
		inner, err := convertTo(val, dest.Elem())
		if err != nil {
			return reflect.Value{}, err
		}
		ptr := reflect.New(dest.Elem())
		ptr.Elem().Set(inner)
		return ptr, nil
	}
	src := reflect.ValueOf(val)
	if !src.IsValid() {
		return reflect.Zero(dest), nil
	}
	if src.Type().AssignableTo(dest) {
		return src, nil
	}
	if err := integerFits(src, dest); err != nil {
		return reflect.Value{}, err
	}
	// A named []byte that unmarshals JSON (types.JSON) is convertible from a
	// string and is a byte slice, so the shortcuts below would store the raw
	// characters and skip UnmarshalJSON. The document rules have to run first.
	if out, err, ok := unmarshalDocument(val, src, dest); ok {
		return out, err
	}
	// A row carries a []byte as encoding/json writes it, base64, and the edit
	// form sends that string back. Converting it would store the base64 text.
	if text, ok := val.(string); ok && dest.Kind() == reflect.Slice && dest.Elem().Kind() == reflect.Uint8 {
		return byteSliceFromJSON(text, dest)
	}
	// Go converts an integer to a string as the rune with that code point
	// (123 becomes "{"); a number written to a string column is its digits.
	if dest.Kind() == reflect.String {
		switch src.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return reflect.ValueOf(strconv.FormatInt(src.Int(), 10)).Convert(dest), nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return reflect.ValueOf(strconv.FormatUint(src.Uint(), 10)).Convert(dest), nil
		}
	}
	if src.Type().ConvertibleTo(dest) {
		return src.Convert(dest), nil
	}
	if dest.Kind() == reflect.String {
		return reflect.ValueOf(fmt.Sprint(val)).Convert(dest), nil
	}

	out := reflect.New(dest)
	if tu, ok := out.Interface().(encoding.TextUnmarshaler); ok {
		if text, err := asTextBytes(val); err == nil {
			if err := tu.UnmarshalText(text); err != nil {
				return reflect.Value{}, err
			}
			return out.Elem(), nil
		}
	}

	payload, jsonErr := asJSONBytes(val)
	if dest.Kind() == reflect.Slice && dest.Elem().Kind() == reflect.Uint8 {
		if jsonErr != nil {
			return reflect.Value{}, fmt.Errorf("cannot assign %T to %s", val, dest)
		}
		slice := reflect.MakeSlice(dest, len(payload), len(payload))
		reflect.Copy(slice, reflect.ValueOf(payload))
		return slice, nil
	}
	if ju, ok := out.Interface().(json.Unmarshaler); ok && jsonErr == nil {
		if err := ju.UnmarshalJSON(payload); err != nil {
			return reflect.Value{}, err
		}
		return out.Elem(), nil
	}
	switch dest.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.Array:
		if jsonErr != nil {
			return reflect.Value{}, fmt.Errorf("cannot assign %T to %s", val, dest)
		}
		if err := json.Unmarshal(payload, out.Interface()); err != nil {
			return reflect.Value{}, fmt.Errorf("cannot assign %T to %s", val, dest)
		}
		return out.Elem(), nil
	}
	if scanner, ok := out.Interface().(sql.Scanner); ok {
		if err := scanner.Scan(val); err != nil {
			return reflect.Value{}, err
		}
		return out.Elem(), nil
	}
	return reflect.Value{}, fmt.Errorf("cannot assign %T to %s", val, dest)
}

// byteSliceFromJSON reads text, a JSON string, into the byte slice type dest as
// encoding/json does: base64, or UnmarshalText where dest has one (net.IP).
func byteSliceFromJSON(text string, dest reflect.Type) (reflect.Value, error) {
	encoded, err := json.Marshal(text)
	if err != nil {
		return reflect.Value{}, err
	}
	out := reflect.New(dest)
	if err := json.Unmarshal(encoded, out.Interface()); err != nil {
		var corrupt base64.CorruptInputError
		if errors.As(err, &corrupt) {
			return reflect.Value{}, errors.New("must be base64")
		}
		return reflect.Value{}, err
	}
	return out.Elem(), nil
}

// unmarshalDocument applies json.Unmarshaler when the destination would
// otherwise be built by ConvertibleTo or by copying JSON bytes into a
// []byte. Other destinations keep the text and struct paths below.
func unmarshalDocument(val any, src reflect.Value, dest reflect.Type) (reflect.Value, error, bool) {
	byteSlice := dest.Kind() == reflect.Slice && dest.Elem().Kind() == reflect.Uint8
	if !byteSlice && !src.Type().ConvertibleTo(dest) {
		return reflect.Value{}, nil, false
	}
	out := reflect.New(dest)
	ju, ok := out.Interface().(json.Unmarshaler)
	if !ok {
		return reflect.Value{}, nil, false
	}
	payload, err := documentPayload(val)
	if err != nil {
		return reflect.Value{}, fmt.Errorf("cannot assign %T to %s", val, dest), true
	}
	if err := ju.UnmarshalJSON(payload); err != nil {
		return reflect.Value{}, err, true
	}
	return out.Elem(), nil, true
}

// documentPayload is the JSON text UnmarshalJSON should see: the encoding of
// the Go value. A string is a JSON string, also when its characters are JSON
// themselves ("42" is not the number 42, issue #697); asJSONBytes would hand
// those characters over as they are.
func documentPayload(val any) ([]byte, error) {
	if s, ok := val.(string); ok {
		return json.Marshal(s)
	}
	return asJSONBytes(val)
}

func asTextBytes(val any) ([]byte, error) {
	switch v := val.(type) {
	case string:
		return []byte(v), nil
	case []byte:
		return v, nil
	case json.RawMessage:
		return v, nil
	default:
		return nil, fmt.Errorf("not text")
	}
}

func asJSONBytes(val any) ([]byte, error) {
	switch v := val.(type) {
	case json.RawMessage:
		if json.Valid(v) {
			return v, nil
		}
		return json.Marshal(v)
	case []byte:
		if json.Valid(v) {
			return v, nil
		}
		return json.Marshal(v)
	case string:
		b := []byte(v)
		if json.Valid(b) {
			return b, nil
		}
		return json.Marshal(v)
	default:
		return json.Marshal(val)
	}
}

func makeNewInstance(elem reflect.Type) func() any {
	return func() any {
		return reflect.New(elem).Interface()
	}
}

func makeNewSlice(elem reflect.Type) func() any {
	sliceType := reflect.SliceOf(elem)
	return func() any {
		return reflect.New(sliceType).Interface()
	}
}

func makeForEach(elem reflect.Type) func(any, func(any)) {
	return func(slicePtr any, fn func(any)) {
		rv := reflect.ValueOf(slicePtr)
		if rv.Kind() == reflect.Pointer {
			rv = rv.Elem()
		}
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i)
			if item.Kind() == reflect.Pointer {
				fn(item.Interface())
				continue
			}
			fn(item.Addr().Interface())
		}
	}
}

func elemTypeOf(model any) (reflect.Type, error) {
	if model == nil {
		return nil, fmt.Errorf("admin: nil model")
	}
	t := reflect.TypeOf(model)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("admin: model must be a struct")
	}
	return t, nil
}

func toSnake(name string) string {
	if name == "" {
		return ""
	}
	var b strings.Builder
	runes := []rune(name)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func titleFromSlug(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool {
		return r == '-' || r == '_'
	})
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, "")
}

func validIdent(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if i == 0 {
			if r != '_' && !unicode.IsLetter(r) {
				return false
			}
			continue
		}
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func validSlug(slug string) bool {
	if slug == "" {
		return false
	}
	for i, r := range slug {
		if i == 0 {
			if r < 'a' || r > 'z' {
				return false
			}
			continue
		}
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// unchangedRoundedInteger reports whether raw, a JSON number beyond what a
// float64 keeps exactly, is the stored value of an integer field, or of a
// belongs_to over an integer key (its coerce type), as the admin's form
// rounds it, so it is the value sent back, not an edit.
func unchangedRoundedInteger(f *resolvedField, inst any, raw any) bool {
	v, ok := raw.(float64)
	if !ok || f.coerceType != TypeInteger || (v <= maxExactJSONInt && v >= -maxExactJSONInt) {
		return false
	}
	cur := reflect.ValueOf(f.get(inst))
	switch cur.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(cur.Int()) == v
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(cur.Uint()) == v
	}
	return false
}

// coerceTypeFor is the type a value for a field declared ft over a Go field of
// type t is coerced as. A relation (belongs_to) value is its key column's: a
// string key ("US", "007", "123") stays the string sent, byte for byte, where
// parsing anything numeric-looking as an integer turned "123" into "{"
// (issue #452); an integer key is an integer, a uuid key a uuid. A uuid over
// a uuid.UUID is coerced to its canonical form (typeCanonicalUUID), a uuid
// over a string as the string sent.
func coerceTypeFor(ft FieldType, t reflect.Type) FieldType {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	isUUID := t == reflect.TypeOf(uuid.UUID{})
	if ft == TypeUUID && isUUID {
		return typeCanonicalUUID
	}
	if ft != TypeRelation {
		return ft
	}
	switch {
	case isUUID:
		return typeCanonicalUUID
	case t.Kind() == reflect.String:
		return TypeString
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		return TypeInteger
	}
	return ft
}
