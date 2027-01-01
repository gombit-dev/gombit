package resourcegen

import (
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/types"
)

func TestParseFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		spec    string
		want    Field
		wantErr string
	}{
		{
			name: "required string",
			spec: "title:string:required",
			want: Field{JSONName: "title", GoName: "Title", Type: FieldString, GoType: "string", Required: true},
		},
		{
			name: "int with unique and index",
			spec: "sku:string:required,unique,index",
			want: Field{JSONName: "sku", GoName: "Sku", Type: FieldString, GoType: "string", Required: true, Unique: true, Index: true},
		},
		{
			name: "uint index",
			spec: "customer_id:uint:required,index",
			want: Field{JSONName: "customer_id", GoName: "CustomerID", Type: FieldUint, GoType: "uint", Required: true, Index: true},
		},
		{
			name: "bool",
			spec: "paid:bool",
			want: Field{JSONName: "paid", GoName: "Paid", Type: FieldBool, GoType: "bool"},
		},
		{
			name: "text",
			spec: "body:text",
			want: Field{JSONName: "body", GoName: "Body", Type: FieldText, GoType: "string"},
		},
		{
			name: "int64",
			spec: "price:int64",
			want: Field{JSONName: "price", GoName: "Price", Type: FieldInt64, GoType: "int64"},
		},
		{
			name: "decimal required (default precision)",
			spec: "amount:decimal:required",
			want: Field{JSONName: "amount", GoName: "Amount", Type: FieldDecimal, GoType: "types.Decimal", Required: true},
		},
		{
			name: "decimal with precision (optional -> pointer)",
			spec: "price:decimal(10,2)",
			want: Field{JSONName: "price", GoName: "Price", Type: FieldDecimal, GoType: "*types.Decimal"},
		},
		{
			name: "optional time is a pointer",
			spec: "starts_at:time",
			want: Field{JSONName: "starts_at", GoName: "StartsAt", Type: FieldTime, GoType: "*time.Time"},
		},
		{
			name: "required time is a value",
			spec: "ends_at:time:required",
			want: Field{JSONName: "ends_at", GoName: "EndsAt", Type: FieldTime, GoType: "time.Time", Required: true},
		},
		{
			name: "enum",
			spec: "status:enum(requested,confirmed,active)",
			want: Field{JSONName: "status", GoName: "Status", Type: FieldEnum, GoType: "string"},
		},
		{
			name:    "unknown type",
			spec:    "amount:blob:required",
			wantErr: "unknown type",
		},
		{
			name:    "enum without values",
			spec:    "status:enum",
			wantErr: "needs values",
		},
		{
			name:    "decimal bad precision",
			spec:    "price:decimal(2,5)",
			wantErr: "invalid decimal",
		},
		{
			name:    "reserved gorm field",
			spec:    "id:uint",
			wantErr: "gorm.Model",
		},
		{
			name:    "unknown modifier",
			spec:    "name:string:blarg",
			wantErr: "unknown modifier",
		},
		{
			name:    "missing type",
			spec:    "name",
			wantErr: "name:type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fields, err := parseFields([]string{tt.spec}, "widget")
			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("parseFields() error = nil, want error")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("parseFields() error = %q, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFields() error = %v", err)
			}
			if len(fields) != 1 {
				t.Fatalf("len(fields) = %d, want 1", len(fields))
			}
			got := fields[0]
			if got.JSONName != tt.want.JSONName || got.GoName != tt.want.GoName || got.Type != tt.want.Type ||
				got.GoType != tt.want.GoType || got.Required != tt.want.Required ||
				got.Unique != tt.want.Unique || got.Index != tt.want.Index {
				t.Fatalf("field = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseConstraints(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{
		"age:int:required,min=0,max=150",
		"status:enum(draft,published):default=draft",
		"code:string:max_length=8,regex=^[a-z]+$",
	}, "person")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	age, status, code := fields[0], fields[1], fields[2]
	if age.Min != "0" || age.Max != "150" || !age.Required {
		t.Fatalf("age = %+v", age)
	}
	if status.Default != "draft" || len(status.EnumValues) != 2 {
		t.Fatalf("status = %+v", status)
	}
	if code.MaxLength != 8 || code.Pattern != "^[a-z]+$" {
		t.Fatalf("code = %+v", code)
	}
	hex, err := parseFields([]string{"mark:string:regex=\\x41"}, "person")
	if err != nil {
		t.Fatalf("two-digit hex escape: %v", err)
	}
	if hex[0].Pattern != `\x41` {
		t.Fatalf("pattern = %q", hex[0].Pattern)
	}
	if !strings.Contains(age.gormTag(), "check:age >= 0 AND age <= 150") {
		t.Fatalf("gorm tag = %q", age.gormTag())
	}
	if strings.Contains(status.gormTag(), "default:") {
		t.Fatalf("gorm tag must not replace an explicit zero: %q", status.gormTag())
	}
	if !strings.Contains(code.gormTag(), "size:8") {
		t.Fatalf("gorm tag = %q", code.gormTag())
	}
	short, err := parseFields([]string{
		"name:string:max_length=1,default=é",
		"emoji:string:max_length=1,default=👍",
	}, "person")
	if err != nil {
		t.Fatalf("one code point fits max_length: %v", err)
	}
	if short[0].Default != "é" || short[1].Default != "👍" {
		t.Fatalf("defaults = %q %q", short[0].Default, short[1].Default)
	}
	plain, err := parseFields([]string{"order:int"}, "person")
	if err != nil {
		t.Fatalf("order without a check is a column: %v", err)
	}
	if plain[0].JSONName != "order" || strings.Contains(plain[0].gormTag(), "check:") {
		t.Fatalf("order = %+v tag %q", plain[0], plain[0].gormTag())
	}
}

func TestParseConstraintsReject(t *testing.T) {
	t.Parallel()
	for _, spec := range []string{
		"name:string:min=1",
		"age:int:min=10,max=1",
		"age:uint:min=-1",
		"status:enum(draft,published):default=archived",
		"title:string:max_length=3,default=hello",
		"name:string:max_length=1,default=éé",
		"note:text:regex=^[a-z]+$,default=Hello",
		"when:time:default=now",
		"note:text:regex=(?i)^[a-z]+$",
		"note:text:regex=\\p{L}+",
		"count:int64:min=9007199254740993,max=9007199254740992",
		"price:decimal:min=NaN",
		"count:int64:max=9007199254740995",
		"count:int64:max=9007199254740992",
		"count:int64:max=18014398509481984",
		"count:int64:min=-9007199254740992",
		"count:int64:min=9007199254740993",
		"price:decimal:default=1e-2",
		"price:decimal:min=1e-2",
		"price:decimal:min=+1.5",
		"price:decimal:min=.5",
		"price:decimal:max=1.",
		"price:decimal:min=0.00001,default=0.00001",
		"price:decimal:max=0.99999",
		"price:decimal:min=1000000000000000",
		"price:decimal(10,2):min=0.001",
		"note:text:regex=^\\s+$",
		"note:text:regex=\\S+",
		"note:text:regex=\\x{00E9}",
		"note:text:regex=\\a",
		"note:text:regex=[]a]",
		"note:text:regex=\\141",
		"note:text:regex=a{",
		"note:text:regex=}",
		"note:text:regex=[[:alpha:]]",
		"note:text:regex=a]",
		"note:text:regex=a{01}",
		"note:text:regex=a{00}",
		"note:text:regex=a{0,01}",
		"note:text:regex=^+",
		"note:text:regex=$*",
		"note:text:regex=[\\d-9]",
		"note:text:regex=\\B",
		"note:text:regex=\\b",
		"order:int:min=0",
		"rank:int:min=1,max=100",
		"placing:int:min=1",
		"rows:uint:max=9",
		"interval:decimal:min=0",
		"group:int:max=1",
		"select:int:min=0,max=10",
		"order:decimal:min=0",
		"status:enum(on;off)",
	} {
		if _, err := parseFields([]string{spec}, "person"); err == nil {
			t.Fatalf("parseFields(%q) error = nil, want error", spec)
		}
	}
}

func TestBoundsMatchRequestSpelling(t *testing.T) {
	t.Parallel()
	// 9007199254740991 is 2^53-1, the last integer a number comparison and the
	// SQL check accept together. 2^53 round-trips and is still rejected.
	fields, err := parseFields([]string{
		"count:int64:max=9007199254740991",
		"price:decimal:min=0.0001,default=0.0001",
		"rate:decimal(10,2):max=12345678.99",
	}, "person")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fields[0].gormTag(), "count <= 9007199254740991") {
		t.Fatalf("gorm tag = %q", fields[0].gormTag())
	}
	if fields[1].Min != "0.0001" || fields[1].Default != "0.0001" {
		t.Fatalf("price = %+v", fields[1])
	}
	if fields[2].Max != "12345678.99" || fields[2].Precision != 10 || fields[2].Scale != 2 {
		t.Fatalf("rate = %+v", fields[2])
	}
}

func TestParseFieldsDuplicate(t *testing.T) {
	t.Parallel()
	_, err := parseFields([]string{"title:string", "title:int"}, "widget")
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("error = %v, want duplicate", err)
	}
}

func TestParseRelationFields(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{
		"engine:belongs_to:Engine",
		"parts:has_many:Part",
		"warehouses:many_to_many:Warehouse",
	}, "rental")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	want := []struct {
		name, kind, target, pkg, goType string
	}{
		{"engine", string(FieldBelongsTo), "Engine", "engine", "engine.Engine"},
		{"parts", string(FieldHasMany), "Part", "part", "[]part.Part"},
		{"warehouses", string(FieldManyToMany), "Warehouse", "warehouse", "[]warehouse.Warehouse"},
	}
	for i, w := range want {
		f := fields[i]
		if string(f.Type) != w.kind || f.Target != w.target || f.TargetPkg != w.pkg || f.GoType != w.goType {
			t.Fatalf("field[%d] = %+v, want kind=%s target=%s pkg=%s goType=%s", i, f, w.kind, w.target, w.pkg, w.goType)
		}
	}
	// belongs_to is in the DTO (as its FK); the collection relations are not.
	if !fields[0].inDTO() || fields[1].inDTO() || fields[2].inDTO() {
		t.Fatalf("inDTO = %v/%v/%v, want true/false/false", fields[0].inDTO(), fields[1].inDTO(), fields[2].inDTO())
	}
	if fields[0].fkGoName() != "EngineID" || fields[0].fkJSONName() != "engine_id" {
		t.Fatalf("belongs_to FK names = %s/%s, want EngineID/engine_id", fields[0].fkGoName(), fields[0].fkJSONName())
	}
}

func TestParseRelationErrors(t *testing.T) {
	t.Parallel()
	for _, spec := range []string{"engine:belongs_to", "warehouses:many_to_many:"} {
		if _, err := parseFields([]string{spec}, "rental"); err == nil {
			t.Fatalf("parseFields(%q) error = nil, want a missing-target error", spec)
		}
	}
}

func TestParseRelationSamePackage(t *testing.T) {
	t.Parallel()
	// A non-nullable self belongs_to would store 0 for a tree root, which
	// fails the self-FK. has_many and many_to_many still need join keys.
	for _, spec := range []string{
		"parent:belongs_to:Category",
		"children:has_many:Category",
		"related:many_to_many:Category",
	} {
		if _, err := parseFields([]string{spec}, "category"); err == nil {
			t.Fatalf("parseFields(%q) in its own package error = nil, want a self-reference rejection", spec)
		}
	}
	self, err := parseFields([]string{"parent:belongs_to:Category,nullable,on_delete=set_null"}, "category")
	if err != nil {
		t.Fatalf("nullable self belongs_to: %v", err)
	}
	if self[0].GoType != "*Category" || !self[0].Nullable || self[0].OnDelete != "SET NULL" || !self[0].Self {
		t.Fatalf("self belongs_to = %+v", self[0])
	}
	lines := modelFieldLines(self[0], "category")
	if !strings.Contains(lines, "ParentID *uint") || !strings.Contains(lines, "Parent *Category") || !strings.Contains(lines, "OnDelete:SET NULL") {
		t.Fatalf("self model lines:\n%s", lines)
	}
	// The same target from a different package is fine and stays qualified.
	other, err := parseFields([]string{"parent:belongs_to:Category"}, "product")
	if err != nil {
		t.Fatalf("parseFields cross-pkg: %v", err)
	}
	if other[0].GoType != "category.Category" {
		t.Fatalf("cross-pkg belongs_to GoType = %q, want category.Category", other[0].GoType)
	}
}

func TestOneToOneAndDeleteRule(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{
		"profile:one_to_one:Profile",
		"author:belongs_to:Author,nullable",
	}, "account")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	profile := modelFieldLines(fields[0], "account")
	if !strings.Contains(profile, "ProfileID uint `gorm:\"uniqueIndex\"") || !strings.Contains(profile, "OnDelete:RESTRICT") {
		t.Fatalf("one_to_one lines:\n%s", profile)
	}
	author := modelFieldLines(fields[1], "account")
	if !strings.Contains(author, "AuthorID *uint") || !strings.Contains(author, "OnDelete:RESTRICT") {
		t.Fatalf("nullable belongs_to lines:\n%s", author)
	}
	if _, err := parseFields([]string{"author:belongs_to:Author,on_delete=set_null"}, "account"); err == nil {
		t.Fatal("set_null without nullable was accepted")
	}
	if _, err := parseFields([]string{"author:belongs_to:Author,on_delete=nope"}, "account"); err == nil {
		t.Fatal("unknown on_delete was accepted")
	}
	if _, err := parseFields([]string{"comments:has_many:Comment,on_delete=cascade"}, "account"); err == nil {
		t.Fatal("on_delete on has_many was accepted")
	}
	if _, err := parseFields([]string{"tags:many_to_many:Tag,nullable"}, "account"); err == nil {
		t.Fatal("nullable on many_to_many was accepted")
	}
}

func TestParseBelongsToFKCollision(t *testing.T) {
	t.Parallel()
	// belongs_to:Engine synthesizes EngineID/engine_id; a separate engine_id
	// column would emit the field twice. Both orderings must be rejected.
	for _, specs := range [][]string{
		{"engine:belongs_to:Engine", "engine_id:uint"},
		{"engine_id:uint", "engine:belongs_to:Engine"},
	} {
		if _, err := parseFields(specs, "rental"); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("parseFields(%v) error = %v, want duplicate", specs, err)
		}
	}
}

func TestParseEnumFieldDetails(t *testing.T) {
	t.Parallel()
	// Enum values are case-sensitive and preserve declared order.
	fields, err := parseFields([]string{"status:enum(Draft,Published,Archived)"}, "widget")
	if err != nil {
		t.Fatalf("parseFields() error = %v", err)
	}
	f := fields[0]
	want := []string{"Draft", "Published", "Archived"}
	if strings.Join(f.EnumValues, ",") != strings.Join(want, ",") {
		t.Fatalf("EnumValues = %v, want %v", f.EnumValues, want)
	}
	if got := f.gormTag(); !strings.Contains(got, "size:") {
		t.Fatalf("gormTag = %q, want a sized varchar column", got)
	}
	if strings.Join(f.EnumLabels, ",") != strings.Join(want, ",") {
		t.Fatalf("EnumLabels = %v, want the stored values", f.EnumLabels)
	}
	labeled, err := parseFields([]string{"status:enum(draft=Draft,published=Published):default=draft"}, "widget")
	if err != nil {
		t.Fatalf("labeled enum: %v", err)
	}
	status := labeled[0]
	if strings.Join(status.EnumValues, ",") != "draft,published" || strings.Join(status.EnumLabels, ",") != "Draft,Published" {
		t.Fatalf("labeled = values %v labels %v", status.EnumValues, status.EnumLabels)
	}
	tag := modelStructTag(status)
	if !strings.Contains(tag, "enum=draft,published") || !strings.Contains(tag, "label=Draft,Published") || !strings.Contains(tag, "default=draft") {
		t.Fatalf("validate tag = %s", tag)
	}
	if _, err := parseFields([]string{"status:enum(draft=Draft):default=Published"}, "widget"); err == nil {
		t.Fatal("default used the label instead of the stored value")
	}
	if _, err := parseFields([]string{"status:enum(draft=Draft{1})"}, "widget"); err == nil {
		t.Fatal("enum label Draft{1} was accepted")
	}
}

func TestParseDecimalPrecision(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{"amount:decimal", "price:decimal(10,2):required"}, "widget")
	if err != nil {
		t.Fatalf("parseFields() error = %v", err)
	}
	if fields[0].Precision != 19 || fields[0].Scale != 4 {
		t.Fatalf("default decimal = (%d,%d), want (19,4)", fields[0].Precision, fields[0].Scale)
	}
	if got := fields[0].gormTag(); !strings.Contains(got, "type:decimal(19,4)") {
		t.Fatalf("gormTag = %q, want type:decimal(19,4)", got)
	}
	if fields[1].Precision != 10 || fields[1].Scale != 2 {
		t.Fatalf("decimal(10,2) = (%d,%d)", fields[1].Precision, fields[1].Scale)
	}
	if got := fields[1].gormTag(); !strings.Contains(got, "type:decimal(10,2)") || !strings.Contains(got, "not null") {
		t.Fatalf("gormTag = %q, want type:decimal(10,2);not null", got)
	}
}

func TestParseDuplicateEnumValueRejected(t *testing.T) {
	t.Parallel()
	_, err := parseFields([]string{"status:enum(a,b,a)"}, "widget")
	if err == nil || !strings.Contains(err.Error(), "duplicate enum value") {
		t.Fatalf("error = %v, want duplicate enum value", err)
	}
}

func TestParseResourceName(t *testing.T) {
	t.Parallel()
	got, err := parseResourceName("Book")
	if err != nil {
		t.Fatalf("parseResourceName() error = %v", err)
	}
	if got.Package != "book" || got.TypeName != "Book" || got.HTTPPath != "/books" {
		t.Fatalf("got %+v", got)
	}

	widget, err := parseResourceName("Widget")
	if err != nil {
		t.Fatalf("Widget: %v", err)
	}
	if widget.HTTPPath != "/widgets" || widget.Package != "widget" {
		t.Fatalf("widget = %+v", widget)
	}

	bus, err := parseResourceName("Bus")
	if err != nil {
		t.Fatalf("Bus: %v", err)
	}
	buse, err := parseResourceName("Buse")
	if err != nil {
		t.Fatalf("Buse: %v", err)
	}
	if bus.HTTPPath != "/buses" || buse.HTTPPath != "/buses" {
		t.Fatalf("Bus HTTPPath = %q, Buse HTTPPath = %q, want both /buses", bus.HTTPPath, buse.HTTPPath)
	}
	if bus.Package == buse.Package {
		t.Fatalf("Bus and Buse must stay distinct packages, got %q", bus.Package)
	}

	box, err := parseResourceName("Box")
	if err != nil {
		t.Fatalf("Box: %v", err)
	}
	boxe, err := parseResourceName("Boxe")
	if err != nil {
		t.Fatalf("Boxe: %v", err)
	}
	if box.HTTPPath != "/boxes" || boxe.HTTPPath != "/boxes" {
		t.Fatalf("Box HTTPPath = %q, Boxe HTTPPath = %q, want both /boxes", box.HTTPPath, boxe.HTTPPath)
	}

	// Irregular nouns: the route pluralizer must agree with GORM's table
	// pluralizer (both go through jinzhu/inflection). See #225 item 4.
	for _, tc := range []struct {
		name     string
		wantPath string
	}{
		{"Mouse", "/mice"},
		{"Person", "/people"},
		{"Analysis", "/analyses"},
		{"Category", "/categories"},
	} {
		got, err := parseResourceName(tc.name)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.HTTPPath != tc.wantPath {
			t.Fatalf("%s HTTPPath = %q, want %q (must match GORM table name)", tc.name, got.HTTPPath, tc.wantPath)
		}
	}

	_, err = parseResourceName("platform")
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("platform error = %v, want reserved", err)
	}

	_, err = parseResourceName("web")
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("web error = %v, want reserved", err)
	}

	_, err = parseResourceName("Product")
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("Product error = %v, want reserved package product", err)
	}
	_, err = parseResourceName("product")
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("product error = %v, want reserved package product", err)
	}
}

// TestParseResourceNameRejectsNonASCII covers issue #217: a resource name
// becomes both a Go package name and an import path segment
// (internal/<pkg>). Go package names may be Unicode, but Go import paths may
// not, so a name like "Café" used to pass parseResourceName, get every file
// written and main.go/database.go edited, and only fail deep inside
// makemigrations — after which the tree no longer compiled and every later
// `make resource` was wedged on the same invalid model. The fix rejects any
// non-ASCII rune here, before anything is written, the same way Go keywords
// and reserved packages already are.
func TestParseResourceNameRejectsNonASCII(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		in      string
		wantErr string
	}{
		// Exact message on this one case pins the actionable guidance
		// ("only ASCII letters, digits...") so a future edit can't quietly
		// regress it back to a bare "invalid character" with no next step.
		{name: "accented letter", in: "Café", wantErr: `resource name "Café" contains invalid character "é" (only ASCII letters, digits, "_", and "-" are allowed)`},
		{name: "non-Latin script", in: "Pokémon", wantErr: "invalid character"},
		{name: "entirely non-Latin", in: "日本語", wantErr: "invalid character"},
		// Unicode digits satisfy unicode.IsDigit but are not valid in a Go
		// import path any more than accented letters are.
		{name: "full-width digit", in: "Order１", wantErr: "invalid character"},
		{name: "arabic-indic digit", in: "Order١", wantErr: "invalid character"},
		// A combining mark rides on the preceding ASCII letter and is
		// invisible in a casual read of the name ("café" via NFD instead of
		// NFC), but it is still a distinct, non-ASCII rune the loop must
		// catch on its own, not something toPascal/toSnake silently drops.
		{name: "combining diacritic (NFD)", in: "Café", wantErr: "invalid character"},
		// Non-letter, non-digit non-ASCII (emoji) was already rejected
		// before #217 (not unicode.IsLetter/IsDigit) — kept as a regression
		// guard now that the character check was rewritten.
		{name: "emoji", in: "Widget🎉", wantErr: "invalid character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseResourceName(tt.in)
			if err == nil {
				t.Fatalf("parseResourceName(%q) succeeded, want error containing %q", tt.in, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("parseResourceName(%q) error = %q, want it to contain %q", tt.in, err, tt.wantErr)
			}
		})
	}

	// Regression guard: legitimate ASCII names (including ones that happen
	// to be common real-world nouns like "Order") must keep working — #217
	// found no evidence that these break generation (Atlas quotes every
	// identifier it emits), so this fix must not reject them.
	for _, ok := range []string{"Widget", "part-2", "part_2", "Order", "Status"} {
		if _, err := parseResourceName(ok); err != nil {
			t.Fatalf("parseResourceName(%q) = %v, want success", ok, err)
		}
	}
}

func TestCanonicalCLIAliases(t *testing.T) {
	t.Parallel()
	cases := []struct {
		spec string
		want Field
	}{
		{"n:integer", Field{JSONName: "n", GoName: "N", Type: FieldInt, GoType: "int"}},
		{"n:integer64", Field{JSONName: "n", GoName: "N", Type: FieldInt64, GoType: "int64"}},
		{"n:unsigned:required", Field{JSONName: "n", GoName: "N", Type: FieldUint, GoType: "uint", Required: true}},
		{"paid:boolean", Field{JSONName: "paid", GoName: "Paid", Type: FieldBool, GoType: "bool"}},
		{"at:datetime:required", Field{JSONName: "at", GoName: "At", Type: FieldTime, GoType: "time.Time", Required: true}},
		{"at:time", Field{JSONName: "at", GoName: "At", Type: FieldTime, GoType: "*time.Time"}},
		{"n:float", Field{JSONName: "n", GoName: "N", Type: FieldFloat, GoType: "float64"}},
		{"n:float64", Field{JSONName: "n", GoName: "N", Type: FieldFloat, GoType: "float64"}},
		{"born:date:required", Field{JSONName: "born", GoName: "Born", Type: FieldDate, GoType: "types.Date", Required: true}},
		{"born:date", Field{JSONName: "born", GoName: "Born", Type: FieldDate, GoType: "*types.Date"}},
		{"opens:time_of_day:required", Field{JSONName: "opens", GoName: "Opens", Type: FieldTimeOfDay, GoType: "types.TimeOfDay", Required: true}},
		{"opens:time_of_day", Field{JSONName: "opens", GoName: "Opens", Type: FieldTimeOfDay, GoType: "*types.TimeOfDay"}},
		{"length:duration:required", Field{JSONName: "length", GoName: "Length", Type: FieldDuration, GoType: "types.Duration", Required: true}},
		{"length:duration", Field{JSONName: "length", GoName: "Length", Type: FieldDuration, GoType: "*types.Duration"}},
		{"token:uuid:required", Field{JSONName: "token", GoName: "Token", Type: FieldUUID, GoType: "uuid.UUID", Required: true}},
		{"token:uuid", Field{JSONName: "token", GoName: "Token", Type: FieldUUID, GoType: "*uuid.UUID"}},
		{"meta:json", Field{JSONName: "meta", GoName: "Meta", Type: FieldJSON, GoType: "types.NullJSON"}},
	}
	for _, tc := range cases {
		t.Run(tc.spec, func(t *testing.T) {
			t.Parallel()
			got, err := parseFields([]string{tc.spec}, "widget")
			if err != nil {
				t.Fatalf("parseFields(%q) error = %v", tc.spec, err)
			}
			if len(got) != 1 {
				t.Fatalf("parseFields(%q) fields = %d, want 1", tc.spec, len(got))
			}
			g := got[0]
			if g.JSONName != tc.want.JSONName || g.GoName != tc.want.GoName || g.Type != tc.want.Type || g.GoType != tc.want.GoType || g.Required != tc.want.Required {
				t.Fatalf("parseFields(%q) = %+v, want %+v", tc.spec, g, tc.want)
			}
		})
	}
}

func TestPatternThatMatchesEmptyStaysAString(t *testing.T) {
	t.Parallel()
	open, err := parseFields([]string{`code:string:regex=^[a-z]*$`}, "person")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	if open[0].GoType != "string" {
		t.Fatalf("pattern that matches empty GoType = %s, want string", open[0].GoType)
	}
	closed, err := parseFields([]string{`code:string:regex=^[a-z]+$`}, "person")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	if closed[0].GoType != "*string" {
		t.Fatalf("pattern that rejects empty GoType = %s, want *string", closed[0].GoType)
	}
}

func TestSemanticStringsArePlainStrings(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{
		"contact:email:required",
		"site:url",
		"handle:slug",
		"addr:ip",
	}, "person")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	want := []struct {
		format  string
		pattern string
	}{
		{format: "email"},
		{format: "uri"},
		{pattern: `^[-a-zA-Z0-9_]+$`},
		{format: "ip"},
	}
	for i, f := range fields {
		wantType := "string"
		if !f.Required {
			wantType = "*string"
		}
		if f.GoType != wantType {
			t.Fatalf("%s GoType = %s, want %s", f.JSONName, f.GoType, wantType)
		}
		if !strings.Contains(f.gormTag(), "size:255") {
			t.Fatalf("%s gorm tag = %q", f.JSONName, f.gormTag())
		}
		if f.openAPIFormat() != want[i].format || f.semanticPattern() != want[i].pattern {
			t.Fatalf("%s format %q pattern %q", f.JSONName, f.openAPIFormat(), f.semanticPattern())
		}
		tag := modelStructTag(f)
		if want[i].format != "" && !strings.Contains(tag, `format:"`+want[i].format+`"`) {
			t.Fatalf("%s tag = %s", f.JSONName, tag)
		}
		if want[i].pattern != "" && !strings.Contains(tag, `pattern:"`+want[i].pattern+`"`) {
			t.Fatalf("%s tag = %s", f.JSONName, tag)
		}
	}
}

func TestSemanticDefaultMustMatchFormat(t *testing.T) {
	t.Parallel()
	bad := []string{
		"contact:email:default=not-an-email",
		"site:url:default=example.com",
		"handle:slug:default=has space",
		"addr:ip:default=nope",
	}
	for _, spec := range bad {
		if _, err := parseFields([]string{spec}, "person"); err == nil {
			t.Fatalf("parseFields(%q) accepted a default the format rejects", spec)
		}
	}
	fields, err := parseFields([]string{
		"contact:email:default=ada@example.com",
		"site:url:default=https://example.com",
		"handle:slug:default=ada_lovelace",
		"addr:ip:default=127.0.0.1",
	}, "person")
	if err != nil {
		t.Fatalf("valid defaults: %v", err)
	}
	if len(fields) != 4 {
		t.Fatalf("fields = %d", len(fields))
	}
}

func TestSemanticStringMaxLength(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{"site:url:max_length=2048"}, "page")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	if fields[0].MaxLength != 2048 || !strings.Contains(fields[0].gormTag(), "size:2048") {
		t.Fatalf("url max_length = %+v tag %q", fields[0].MaxLength, fields[0].gormTag())
	}
	if _, err := parseFields([]string{"n:int:max_length=4"}, "page"); err == nil || !strings.Contains(err.Error(), "cannot take max_length") {
		t.Fatalf("int max_length error = %v", err)
	}
}

func TestTimeOfDayDefaultUsesTheTypeGrammar(t *testing.T) {
	t.Parallel()
	fields, err := parseFields([]string{"opens:time_of_day:default=09:05", "length:duration:required,default=30m"}, "shift")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	if fields[0].Default != "09:05" || !strings.Contains(modelStructTag(fields[0]), types.TimeOfDayPattern) {
		t.Fatalf("opens = %+v tag %s", fields[0], modelStructTag(fields[0]))
	}
	if !fields[1].Required || fields[1].Default != "30m" {
		t.Fatalf("length = %+v", fields[1])
	}
	if _, err := parseFields([]string{"opens:time_of_day:default=nope"}, "shift"); err == nil {
		t.Fatal("default=nope was accepted")
	}
}

// A comma after the type reads as a modifier list, but modifiers follow a
// second colon: the error spells the field the grammar wants instead of
// reporting an unknown type "text,searchable" (issue #446). Commas inside a
// type's own arguments are not modifiers.
func TestCommaModifierHint(t *testing.T) {
	for spec, want := range map[string]string{
		"notes:text,searchable":                "notes:text:searchable",
		"notes:text,searchable,sortable":       "notes:text:searchable,sortable",
		"notes:text,searchable:required":       "notes:text:searchable,required",
		"price:decimal(10,2),required":         "price:decimal(10,2):required",
		"state:enum(a,b),filterable":           "state:enum(a,b):filterable",
		"owner:belongs_to,nullable:User":       "name:belongs_to:Target",
		"notes:txt,searchable":                 `unknown type "txt" (supported: string,`,
		"site:url,default=https://example.com": "site:url:default=https://example.com",
	} {
		_, err := parseFields([]string{spec}, "probe")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want it to contain %q", spec, err, want)
		}
	}
	// Every suggestion parses, and a spec the parser accepts is never refused
	// for a comma: an enum label may hold an unbalanced parenthesis.
	for _, spec := range []string{"notes:text:searchable", "notes:text:searchable,required", "price:decimal(10,2):required",
		"state:enum(a,b):filterable", "label:enum(x=X,y=Y)", "label:enum(a=x),b=y)", "site:url:default=https://example.com"} {
		if _, err := parseFields([]string{spec}, "probe"); err != nil {
			t.Errorf("%s: %v", spec, err)
		}
	}
}

// A decimal bound is written into SQL and TypeScript as a number, where a
// leading zero is an octal literal or a syntax error (#474).
func TestDecimalBoundsHaveNoLeadingZeros(t *testing.T) {
	for raw, want := range map[string]string{
		"0": "0", "000": "0", "-0": "0", "-00.00": "0.00",
		"007": "7", "-007": "-7", "010.50": "10.50", "-010.50": "-10.50",
		"00.5": "0.5", "-0.5": "-0.5", "100": "100", "10.050": "10.050",
	} {
		fields, err := parseFields([]string{"low:decimal:min=" + raw, "high:decimal:max=" + raw}, "priced")
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := fields[0].Min; got != want {
			t.Errorf("min=%s is %q, want %q", raw, got, want)
		}
		if got := fields[1].Max; got != want {
			t.Errorf("max=%s is %q, want %q", raw, got, want)
		}
		if got := sqlCheck(fields[0]); got != "low >= "+want {
			t.Errorf("min=%s check is %q, want %q", raw, got, "low >= "+want)
		}
	}
}
