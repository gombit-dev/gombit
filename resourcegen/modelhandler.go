package resourcegen

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// This file is the model-first CRUD handler + hooks engine for ADR-016 (issue
// #352), slice 4. It consumes the modelResource that modelgen.go derives and
// emits two files per resource:
//
//   - a generator-owned handler (renderModelHandler): the Huma input/output
//     wrappers, a Handler over GORM, and the list/get/create operations. It is
//     DO-NOT-EDIT — regeneration owns it.
//   - a human-owned hooks file (renderModelHooks): a default no-op implementation
//     of the resource's hooks interface, generated ONCE and then owned by the
//     developer. This is where server-managed columns are set (ADR-016 moves them
//     off an opt-out list and onto an explicit BeforeCreate hook).
//
// The handler owns the invariant create sequence — build the model from the
// request DTO, run the BeforeCreate hook, persist — so a server-derived value
// (tenant, owner) enters through the hook, never by editing generated plumbing.
// The hooks interface is per-resource and typed (BeforeCreate takes *Model and
// the create body), so the seam is compiler-checked, not a map of callbacks.
//
// Slice 4 is the pure emitter: nothing calls it yet. Wiring it into
// `gombit make resource` (replacing the human-owned handler.go) and the
// `gombit generate --check` drift gate is slice 5.

// hooksInterfaceType / defaultHooksType name the per-resource hooks interface
// (BookHooks) and the human-owned concrete type (Hooks) that implements it. The
// interface is generator-owned; the concrete type lives in the human-owned file
// and is what Register wires in, so editing BeforeCreate is the supported
// customization path.
func (r modelResource) hooksInterfaceType() string { return r.TypeName + "Hooks" }
func (r modelResource) defaultHooksType() string   { return "Hooks" }

// renderModelHandler emits the generator-owned CRUD handler for one resource: the
// hooks interface, the Handler over GORM, the Huma input/output wrappers, the
// list/get/create operations, and Register. The DTOs and mappers it references
// (bookData, bookCreateBody, toBookData, bookFromCreateBody) come from the
// model-first DTO file in the same package (renderModelDTOs).
func renderModelHandler(r modelResource) (string, error) {
	name, err := parseResourceName(r.TypeName)
	if err != nil {
		return "", fmt.Errorf("resourcegen: derive resource names for %q: %w", r.TypeName, err)
	}
	pk, err := r.primaryKey()
	if err != nil {
		return "", err
	}
	if err := r.checkFilterNames(); err != nil {
		return "", err
	}
	uuidPK := pk.Type == uuidType

	typ := r.TypeName
	data := r.dataType()
	body := r.createBodyType()
	hooks := r.hooksInterfaceType()
	singular := strings.ToLower(typ)
	listOut := "list" + name.Tag + "Output"
	listIn := "list" + name.Tag + "Input"

	var b strings.Builder
	b.WriteString(goBanner())
	b.WriteString("package " + r.Package + "\n\n")
	stdImports := []string{"context", "net/http"}
	thirdImports := []string{
		"github.com/danielgtaylor/huma/v2",
		"github.com/gombit-dev/gombit/contract",
		"github.com/gombit-dev/gombit/database",
		"github.com/gombit-dev/gombit/framework",
	}
	if uuidPK {
		thirdImports = append(thirdImports, "github.com/google/uuid")
	} else {
		stdImports = append(stdImports, "strconv")
	}
	if r.hasFiles() {
		thirdImports = append(thirdImports,
			"github.com/gombit-dev/gombit/storage",
			"github.com/gombit-dev/gombit/storage/claims",
			"github.com/gombit-dev/gombit/storage/filefield")
	}
	thirdImports = append(thirdImports, "gorm.io/gorm")
	b.WriteString(importBlock(stdImports, thirdImports))

	// Hooks interface: the resource's customization points. BeforeCreate receives
	// the model built from the request and the request body itself, so a hook can
	// set server-managed columns or derive values before the row is persisted.
	b.WriteString("// " + hooks + " are the customization points for the generated " + typ + " handler.\n")
	b.WriteString("// The generated handler owns the invariant CRUD sequence and calls these; set\n")
	b.WriteString("// server-managed columns (tenant, owner, …) in BeforeCreate rather than editing\n")
	b.WriteString("// generated plumbing.\n")
	b.WriteString("type " + hooks + " interface {\n")
	b.WriteString("\tBeforeCreate(ctx context.Context, row *" + typ + ", body " + body + ") error\n")
	b.WriteString("}\n\n")

	b.WriteString("// Handler serves " + typ + " HTTP operations over GORM. Register wires DB and Hooks.\n")
	b.WriteString("type Handler struct {\n")
	b.WriteString("\tDB    *gorm.DB\n")
	b.WriteString("\tHooks " + hooks + "\n")
	if r.hasFiles() {
		b.WriteString("\t// Store holds the files of the resource's file fields.\n")
		b.WriteString("\tStore storage.Storage\n")
		b.WriteString("\t// Claims owns them: a record holds its files' keys (storage/claims).\n")
		b.WriteString("\tClaims *claims.Claims\n")
	}
	b.WriteString("}\n\n")

	// The declared list-query surface, derived from resolved policy facts (never by
	// re-reading tags here) — same wire semantics as the legacy generated handler.
	filters := r.filterFields()
	searchCols := r.searchColumns()
	sortFields := r.sortFields()
	aggFields := r.aggregateFields()
	// Aggregatable fields return aggregates in meta (contract.ListMeta); without
	// them the plain contract.PageMeta keeps a no-query-surface resource identical.
	metaType := "contract.PageMeta"
	if len(aggFields) > 0 {
		metaType = "contract.ListMeta"
	}

	// Huma I/O wrappers (ADR-011: the request/response body nests under Body).
	b.WriteString("type " + listOut + " struct {\n")
	b.WriteString("\tBody contract.DataMeta[[]" + data + ", " + metaType + "]\n}\n\n")
	b.WriteString("type " + listIn + " struct {\n")
	for _, p := range r.listParams() {
		b.WriteString("\t" + p.GoName + " " + p.GoType + " `query:\"" + p.Query + "\" doc:\"" + p.Doc + "\"`\n")
	}
	for _, f := range filters {
		b.WriteString("\t" + f.GoName + " string `" + filterQueryTag(f) + "`\n")
	}
	b.WriteString("}\n\n")
	b.WriteString("type get" + typ + "Input struct {\n")
	if uuidPK {
		b.WriteString("\tID string `path:\"id\" format:\"uuid\" doc:\"" + typ + " identifier\"`\n}\n\n")
	} else {
		b.WriteString("\tID string `path:\"id\" doc:\"" + typ + " identifier\"`\n}\n\n")
	}
	b.WriteString("type get" + typ + "Output struct {\n")
	b.WriteString("\tBody contract.Data[" + data + "]\n}\n\n")
	b.WriteString("type create" + typ + "Input struct {\n")
	b.WriteString("\tBody " + body + "\n}\n\n")
	b.WriteString("type create" + typ + "Output struct {\n")
	b.WriteString("\tBody contract.Data[" + data + "]\n}\n\n")

	// list: paginated read with the declared filter/search/sort/aggregate surface.
	// Filters and search narrow the set before the count, so meta.total reflects the
	// filtered collection; aggregates run over that same set before pagination.
	b.WriteString("func (h *Handler) list(ctx context.Context, input *" + listIn + ") (*" + listOut + ", error) {\n")
	b.WriteString("\tpage, perPage := contract.ClampPage(input.Page, input.PerPage)\n")
	b.WriteString("\tq := h.DB.WithContext(ctx).Model(&" + typ + "{})\n")
	errDeclared := false
	for _, f := range filters {
		assign := "="
		if !errDeclared {
			assign = ":="
			errDeclared = true
		}
		b.WriteString("\tq, err " + assign + " " + filterCall(f) + ", " + filterKindExpr(f) + ", input." + f.GoName + ")\n")
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
	}
	if len(searchCols) > 0 {
		assign := "="
		if !errDeclared {
			assign = ":="
			errDeclared = true
		}
		b.WriteString("\tq, err " + assign + " database.Search(ctx, q, []string{\"" + strings.Join(searchCols, "\", \"") + "\"}, input.Search)\n")
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
	}
	b.WriteString("\tvar total int64\n")
	b.WriteString("\tif err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {\n")
	b.WriteString("\t\treturn nil, contract.WithContext(ctx, contract.Internal(\"list " + name.PluralSnake + "\"))\n")
	b.WriteString("\t}\n")
	if len(aggFields) > 0 {
		b.WriteString("\taggs, err := database.ParseAggregates(ctx, input.Aggregate, map[string]database.AggregateColumn{\n")
		for _, f := range aggFields {
			b.WriteString("\t\t\"" + f.jsonName() + "\": {Column: \"" + f.Column + "\"},\n")
		}
		b.WriteString("\t})\n")
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
		b.WriteString("\taggregates, err := database.Aggregate(ctx, q.Session(&gorm.Session{}), aggs)\n")
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
		errDeclared = true
	}
	if len(sortFields) > 0 {
		assign := "="
		if !errDeclared {
			assign = ":="
		}
		b.WriteString("\tq, err " + assign + " " + orderingCall(sortFields) + ", \"" + pk.Column + "\")\n")
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
	}
	b.WriteString("\tvar rows []" + typ + "\n")
	if len(sortFields) > 0 {
		b.WriteString("\tif err := q.Offset(contract.PageOffset(page, perPage)).Limit(perPage).Find(&rows).Error; err != nil {\n")
	} else {
		b.WriteString("\tif err := q.Order(\"" + pk.Column + "\").Offset(contract.PageOffset(page, perPage)).Limit(perPage).Find(&rows).Error; err != nil {\n")
	}
	b.WriteString("\t\treturn nil, contract.WithContext(ctx, contract.Internal(\"list " + name.PluralSnake + "\"))\n")
	b.WriteString("\t}\n")
	b.WriteString("\titems := make([]" + data + ", 0, len(rows))\n")
	if len(r.responseFiles()) > 0 {
		b.WriteString("\tfor _, row := range rows {\n\t\titems = append(items, to" + typ + "Data(row))\n\t}\n")
		b.WriteString("\t// One storage request per file: resolved in parallel, bounded.\n")
		b.WriteString("\tif err := filefield.ForEach(ctx, len(rows), func(ctx context.Context, i int) error {\n")
		b.WriteString("\t\treturn h.resolveFiles(ctx, rows[i], &items[i])\n")
		b.WriteString("\t}); err != nil {\n\t\treturn nil, err\n\t}\n")
	} else {
		b.WriteString("\tfor _, row := range rows {\n\t\titems = append(items, to" + typ + "Data(row))\n\t}\n")
	}
	b.WriteString("\treturn &" + listOut + "{\n")
	b.WriteString("\t\tBody: contract.DataMeta[[]" + data + ", " + metaType + "]{\n")
	b.WriteString("\t\t\tData: items,\n")
	if len(aggFields) > 0 {
		b.WriteString("\t\t\tMeta: &" + metaType + "{Page: page, PerPage: perPage, Total: total, Aggregates: aggregates},\n")
	} else {
		b.WriteString("\t\t\tMeta: &" + metaType + "{Page: page, PerPage: perPage, Total: total},\n")
	}
	b.WriteString("\t\t},\n\t}, nil\n}\n\n")

	// get: load one by id.
	b.WriteString("func (h *Handler) get(ctx context.Context, input *get" + typ + "Input) (*get" + typ + "Output, error) {\n")
	if uuidPK {
		b.WriteString("\tid, err := uuid.Parse(input.ID)\n")
	} else {
		// 63 bits: an id over MaxInt64 is no row's (PostgreSQL's bigint could
		// not even bind it, a 500), so it is a 404 with the other bad ids.
		b.WriteString("\tid, err := strconv.ParseUint(input.ID, 10, 63)\n")
	}
	b.WriteString("\tif err != nil {\n")
	b.WriteString("\t\treturn nil, contract.WithContext(ctx, contract.NotFound(\"" + singular + " not found\"))\n")
	b.WriteString("\t}\n")
	b.WriteString("\tvar row " + typ + "\n")
	if uuidPK {
		b.WriteString("\tif err := h.DB.WithContext(ctx).First(&row, \"" + pk.Column + " = ?\", id).Error; err != nil {\n")
	} else {
		b.WriteString("\tif err := h.DB.WithContext(ctx).First(&row, uint(id)).Error; err != nil {\n")
	}
	b.WriteString("\t\treturn nil, database.MapLoadError(ctx, err, \"" + singular + " not found\", \"load " + singular + "\")\n")
	b.WriteString("\t}\n")
	b.WriteString(r.respond("get"+typ+"Output", data, typ))

	// create: the invariant sequence — build from the request, run the hook, then
	// persist. bookFromCreateBody sets only request columns; server-managed columns
	// are the hook's responsibility, so they are never zero-filled silently. A nil
	// Hooks is a misconfigured Handler (Register always wires one), so fail closed
	// rather than skip the hook and persist a zero-filled server column — skipping
	// would silently reopen the exact zero-fill this design closes (#218).
	b.WriteString("func (h *Handler) create(ctx context.Context, input *create" + typ + "Input) (*create" + typ + "Output, error) {\n")
	b.WriteString("\tif h.Hooks == nil {\n")
	b.WriteString("\t\treturn nil, contract.WithContext(ctx, contract.Internal(\"create " + singular + ": Handler.Hooks is not set\"))\n")
	b.WriteString("\t}\n")
	b.WriteString("\trow := " + unexported(typ) + "FromCreateBody(input.Body)\n")
	b.WriteString("\tif err := h.Hooks.BeforeCreate(ctx, &row, input.Body); err != nil {\n")
	b.WriteString("\t\treturn nil, err\n")
	b.WriteString("\t}\n")
	if len(r.requestFiles()) > 0 {
		// The files named in the body must be uploads that pass their
		// fields' policies; the insert holds their claims in its
		// transaction, so a file another record holds (or an expired
		// upload) is refused, and a failed insert abandons the uploads.
		b.WriteString("\tif err := h.acceptFiles(ctx, row); err != nil {\n")
		b.WriteString("\t\treturn nil, err\n")
		b.WriteString("\t}\n")
		b.WriteString("\tif err := h.Claims.CreateWith(ctx, " + r.fileKeysExpr("row") + ", func(tx *gorm.DB) error {\n")
		b.WriteString("\t\treturn tx.Create(&row).Error\n")
		b.WriteString("\t}); err != nil {\n")
		b.WriteString("\t\treturn nil, filefield.MapCreateError(ctx, err, \"resource already exists\", \"create " + singular + "\")\n")
		b.WriteString("\t}\n")
	} else {
		b.WriteString("\tif err := h.DB.WithContext(ctx).Create(&row).Error; err != nil {\n")
		b.WriteString("\t\treturn nil, database.MapPersistError(ctx, err, \"resource already exists\", \"create " + singular + "\")\n")
		b.WriteString("\t}\n")
	}
	// Respond with what was stored, not what was sent (#440): the database may
	// normalize a value (a decimal's scale, a column default), and the create
	// response must be what a later get returns.
	b.WriteString("\t// Respond with the stored row, as get would return it.\n")
	if uuidPK {
		b.WriteString("\tif err := h.DB.WithContext(ctx).First(&row, \"" + pk.Column + " = ?\", row." + pk.AccessPath + ").Error; err != nil {\n")
	} else {
		b.WriteString("\tif err := h.DB.WithContext(ctx).First(&row, row." + pk.AccessPath + ").Error; err != nil {\n")
	}
	b.WriteString("\t\treturn nil, database.MapLoadError(ctx, err, \"" + singular + " not found\", \"reload created " + singular + "\")\n")
	b.WriteString("\t}\n")
	b.WriteString(r.respond("create"+typ+"Output", data, typ))
	if r.hasFiles() {
		b.WriteString(r.fileHandlers())
	}

	// Register mounts the routes and wires the human-owned Hooks. Gombit does not
	// discover feature packages by reflection; main calls this explicitly.
	b.WriteString("// Register mounts " + r.Package + " Huma routes, wiring the human-owned " + r.defaultHooksType() + ".\n")
	b.WriteString("func Register(app *framework.App) {\n")
	if r.hasFiles() {
		b.WriteString("\th := &Handler{DB: app.DB(), Hooks: " + r.defaultHooksType() + "{}, Store: app.Storage(), Claims: filefield.Claims(app.DB(), app.Storage(), app.Logger())}\n")
	} else {
		b.WriteString("\th := &Handler{DB: app.DB(), Hooks: " + r.defaultHooksType() + "{}}\n")
	}
	b.WriteString("\tprefix := app.Config().API.Prefix\n")
	b.WriteString("\tapi := app.API()\n\n")
	// Operation IDs match the legacy path: list is plural (list-books), get/create
	// singular (get-book, create-book). They come from reserved.go so the
	// generator and the framework-collision check cannot drift apart.
	writeHumaOp(&b, listOperationID(name), "http.MethodGet", "prefix + \""+name.HTTPPath+"\"", "List "+strings.ToLower(name.Tag), name.Tag, "h.list")
	writeHumaOp(&b, getOperationID(name), "http.MethodGet", "prefix + \""+name.HTTPPath+"/{id}\"", "Get a "+singular, name.Tag, "h.get")
	writeHumaOp(&b, createOperationID(name), "http.MethodPost", "prefix + \""+name.HTTPPath+"\"", "Create a "+singular, name.Tag, "h.create")
	for _, f := range r.requestFiles() {
		writeHumaOp(&b, uploadOperationID(name, f.jsonName()), "http.MethodPost",
			"prefix + \""+name.HTTPPath+"/uploads/"+f.jsonName()+"\"",
			"Grant an upload of a "+singular+" "+strings.ReplaceAll(f.jsonName(), "_", " "), name.Tag, "h.upload"+f.GoName)
	}
	b.WriteString("}\n")

	return b.String(), nil
}

// filterFields / aggregateFields return the resource's filterable / aggregatable
// columns in schema order (deterministic output). searchColumns / sortFields
// return the searchable columns / the sortable fields, in schema order.
//
// The API names a field by its wire name (jsonName) in the list query as in the
// DTOs. The column, which gorm:"column:..." or an embeddedPrefix can make
// another name, is only what the query is on (#732).
func (r modelResource) primaryKey() (modelField, error) {
	var keys []modelField
	for _, f := range r.Fields {
		if f.PrimaryKey {
			keys = append(keys, f)
		}
	}
	if len(keys) == 0 {
		return modelField{}, fmt.Errorf("resourcegen: %s has no primary key", r.TypeName)
	}
	if len(keys) > 1 {
		return modelField{}, fmt.Errorf("resourcegen: %s has a composite primary key, which is not supported", r.TypeName)
	}
	switch {
	case keys[0].GoType == "uint", keys[0].Type == uuidType && !strings.HasPrefix(keys[0].GoType, "*"):
		return keys[0], nil
	default:
		return modelField{}, fmt.Errorf("resourcegen: %s primary key type %s is not supported (supported: uint, uuid.UUID)", r.TypeName, keys[0].GoType)
	}
}

func (r modelResource) filterFields() []modelField {
	out := make([]modelField, 0, len(r.Fields))
	for _, f := range r.Fields {
		if f.Filterable {
			out = append(out, f)
		}
	}
	return out
}

// listParam is a query param the list handler has of its own, before the
// declared filters: a field of its input struct.
type listParam struct {
	GoName, GoType, Query, Doc string
}

// listParams are the list handler's own query params. Search, ordering and
// aggregate are there only when a field declares them.
func (r modelResource) listParams() []listParam {
	params := []listParam{
		{"Page", "int", "page", "1-based page"},
		{"PerPage", "int", "per_page", "Page size"},
	}
	if len(r.searchColumns()) > 0 {
		params = append(params, listParam{"Search", "string", "search", "Search term matched across searchable fields"})
	}
	if fields := r.sortFields(); len(fields) > 0 {
		params = append(params, listParam{"Ordering", "string", "ordering", "Field to order by; prefix with - for DESC (allowed: " + strings.Join(wireNames(fields), ", ") + ")"})
	}
	if fields := r.aggregateFields(); len(fields) > 0 {
		params = append(params, listParam{"Aggregate", "string", "aggregate", "Comma-separated <func>:<field> aggregates over the filtered set, e.g. sum:" + fields[0].jsonName() + " (funcs: sum, avg, min, max; fields: " + strings.Join(wireNames(fields), ", ") + ")"})
	}
	return params
}

// checkFilterNames refuses a filter that shares a name with one of the list
// handler's own query params (#475). The same Go name is declared twice in the
// input struct, which does not compile. The same query name compiles, and one
// ?page= then both picks the page and filters by it. The model is the
// developer's, so only a clash that is there is refused: a filterable Search on
// a model with no searchable field works. make resource refuses all of these
// names up front (reservedQueryFields).
func (r modelResource) checkFilterNames() error {
	for _, f := range r.filterFields() {
		for _, p := range r.listParams() {
			name := ""
			switch {
			case f.jsonName() == p.Query:
				name = p.Query
			case f.GoName == p.GoName:
				name = p.GoName
			default:
				continue
			}
			return fmt.Errorf("resourcegen: %s.%s (%q in the API) is filterable, and %q is reserved for the list-query params (page, per_page, search, ordering, aggregate); rename it or remove filterable", r.TypeName, f.GoName, f.jsonName(), name)
		}
	}
	return nil
}

func (r modelResource) aggregateFields() []modelField {
	out := make([]modelField, 0, len(r.Fields))
	for _, f := range r.Fields {
		if f.Aggregatable {
			out = append(out, f)
		}
	}
	return out
}

func (r modelResource) searchColumns() []string {
	var out []string
	for _, f := range r.Fields {
		if f.Searchable {
			out = append(out, f.Column)
		}
	}
	return out
}

func (r modelResource) sortFields() []modelField {
	var out []modelField
	for _, f := range r.Fields {
		if f.Sortable {
			out = append(out, f)
		}
	}
	return out
}

func wireNames(fs []modelField) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.jsonName()
	}
	return out
}

// filterCall is the start of f's filter call, up to the filter kind.
func filterCall(f modelField) string {
	if f.jsonName() == f.Column {
		return "database.FilterEq(ctx, q, " + strconv.Quote(f.Column)
	}
	return "database.FilterEqNamed(ctx, q, " + strconv.Quote(f.jsonName()) + ", " + strconv.Quote(f.Column)
}

// orderingCall is the start of the ordering call over the sortable fields, up
// to the fallback.
func orderingCall(fields []modelField) string {
	named := false
	names, columns := make([]string, len(fields)), make([]string, len(fields))
	for i, f := range fields {
		names[i] = strconv.Quote(f.jsonName())
		columns[i] = names[i] + ": " + strconv.Quote(f.Column)
		named = named || f.jsonName() != f.Column
	}
	if named {
		return "database.OrderingNamed(ctx, q, input.Ordering, map[string]string{" + strings.Join(columns, ", ") + "}"
	}
	return "database.Ordering(ctx, q, input.Ordering, []string{" + strings.Join(names, ", ") + "}"
}

// filterKindExpr maps the field's Go kind to the database.FilterKind the generated
// list handler passes to database.FilterEq to coerce the raw string query value —
// matching the legacy field-grammar mapping (int→FilterInt, int64→FilterInt64,
// unsigned→FilterUint, bool→FilterBool, uuid→FilterUUID, otherwise string).
// FilterUUID parses with uuid.Parse and binds the canonical lowercase text.
func filterKindExpr(f modelField) string {
	if isUUID(f.Type) {
		return "database.FilterUUID"
	}
	switch f.Kind {
	case reflect.Int:
		return "database.FilterInt"
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "database.FilterInt64"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "database.FilterUint"
	case reflect.Bool:
		return "database.FilterBool"
	default: // reflect.String
		return "database.FilterString"
	}
}

// filterQueryTag builds the Huma struct tag for a filter query param: the query
// name (the wire name), a true/false enum for a bool column so Huma rejects bad
// values, and a doc string. A string enum's allowed values live on the model's
// validate tag and are emitted on the create body; this filter param does not
// repeat them.
func filterQueryTag(f modelField) string {
	tag := `query:"` + f.jsonName() + `"`
	if f.Kind == reflect.Bool {
		tag += ` enum:"true,false"`
	}
	tag += ` doc:"Filter by ` + f.GoName + ` (exact match)"`
	return tag
}

// writeHumaOp writes one huma.Register(...) call for an operation.
func writeHumaOp(b *strings.Builder, opID, method, path, summary, tag, handler string) {
	b.WriteString("\thuma.Register(api, huma.Operation{\n")
	b.WriteString("\t\tOperationID: \"" + opID + "\",\n")
	b.WriteString("\t\tMethod:      " + method + ",\n")
	b.WriteString("\t\tPath:        " + path + ",\n")
	b.WriteString("\t\tSummary:     \"" + summary + "\",\n")
	b.WriteString("\t\tTags:        []string{\"" + tag + "\"},\n")
	b.WriteString("\t}, " + handler + ")\n\n")
}

// renderModelHooks emits the human-owned hooks file: a default no-op
// implementation of the resource's hooks interface. Unlike the handler, this file
// carries NO DO-NOT-EDIT banner — it is generated once and then owned by the
// developer, who sets server-managed columns here. (Slice 5's generator writes it
// only when absent, never overwriting a customized copy.)
func renderModelHooks(r modelResource) string {
	typ := r.TypeName
	body := r.createBodyType()
	hooksType := r.defaultHooksType()

	var b strings.Builder
	b.WriteString("package " + r.Package + "\n\n")
	b.WriteString("import \"context\"\n\n")
	b.WriteString("// " + hooksType + " implements " + r.hooksInterfaceType() + ". This file is generated once and\n")
	b.WriteString("// is yours to edit: set server-managed columns (tenant, owner, timestamps not\n")
	b.WriteString("// handled by GORM, …) on row in BeforeCreate. Regeneration does not overwrite it.\n")
	b.WriteString("type " + hooksType + " struct{}\n\n")
	b.WriteString("// BeforeCreate runs after the request is mapped onto row and before it is\n")
	b.WriteString("// persisted. The default is a no-op; add server-derived values here.\n")
	b.WriteString("func (" + hooksType + ") BeforeCreate(ctx context.Context, row *" + typ + ", body " + body + ") error {\n")
	b.WriteString("\treturn nil\n}\n")
	if len(r.requestFiles()) > 0 {
		b.WriteString("\n// BeforeUpload runs before an upload grant for a file field (its JSON\n")
		b.WriteString("// name). Decide here who may upload; an error refuses the grant. The\n")
		b.WriteString("// default lets anyone who may call the endpoint, as create does.\n")
		b.WriteString("func (" + hooksType + ") BeforeUpload(ctx context.Context, field string) error {\n")
		b.WriteString("\treturn nil\n}\n")
	}
	return b.String()
}

// respond emits the end of a get or create handler: the response DTO, with
// its files resolved when the resource has any.
func (r modelResource) respond(out, data, typ string) string {
	if len(r.responseFiles()) == 0 {
		return "\treturn &" + out + "{Body: contract.Data[" + data + "]{Data: to" + typ + "Data(row)}}, nil\n}\n\n"
	}
	return "\titem := to" + typ + "Data(row)\n" +
		"\tif err := h.resolveFiles(ctx, row, &item); err != nil {\n\t\treturn nil, err\n\t}\n" +
		"\treturn &" + out + "{Body: contract.Data[" + data + "]{Data: item}}, nil\n}\n\n"
}

// fileHandlers emits the file-field plumbing: resolving files for a
// response, accepting them on create, and one upload-grant operation per
// writable file field.
func (r modelResource) fileHandlers() string {
	typ := r.TypeName
	data := r.dataType()
	var b strings.Builder
	if files := r.responseFiles(); len(files) > 0 {
		b.WriteString("// resolveFiles describes the row's files in its response (key, filename,\n")
		b.WriteString("// size, type, download URL).\n")
		b.WriteString("func (h *Handler) resolveFiles(ctx context.Context, row " + typ + ", item *" + data + ") error {\n")
		b.WriteString("\tvar err error\n")
		for _, f := range files {
			b.WriteString("\tif item." + f.GoName + ", err = filefield.Resolve(ctx, h.Store, " + f.fileKeyExpr("row") + "); err != nil {\n")
			b.WriteString("\t\treturn filefield.MapError(ctx, err)\n\t}\n")
		}
		b.WriteString("\treturn nil\n}\n\n")
	}

	files := r.requestFiles()
	if len(files) == 0 {
		return b.String()
	}
	b.WriteString("// acceptFiles checks the files a new row names: each an upload that passes\n")
	b.WriteString("// its field's policy (by its bytes). The insert then holds their claims.\n")
	b.WriteString("func (h *Handler) acceptFiles(ctx context.Context, row " + typ + ") error {\n")
	for _, f := range files {
		b.WriteString("\tif err := filefield.Accept(ctx, h.Store, h.Claims, " + f.fileKeyExpr("row") + ", " + f.policyName(typ) + "); err != nil {\n")
		b.WriteString("\t\treturn filefield.MapError(ctx, err)\n\t}\n")
	}
	b.WriteString("\treturn nil\n}\n\n")

	b.WriteString("type upload" + typ + "FileOutput struct {\n")
	b.WriteString("\tBody contract.Data[filefield.UploadGrant]\n}\n\n")
	for _, f := range files {
		in := "upload" + typ + f.GoName + "Input"
		b.WriteString("type " + in + " struct {\n")
		b.WriteString("\tBody filefield.UploadGrantRequest\n}\n\n")
		b.WriteString("// upload" + f.GoName + " grants the client one direct upload for the " + f.jsonName() + " field:\n")
		b.WriteString("// it sends the returned request, then creates the " + strings.ToLower(typ) + " with the key.\n")
		b.WriteString("// Hooks with a BeforeUpload(ctx, field) method decide who may upload.\n")
		b.WriteString("func (h *Handler) upload" + f.GoName + "(ctx context.Context, input *" + in + ") (*upload" + typ + "FileOutput, error) {\n")
		b.WriteString("\tif hk, ok := h.Hooks.(interface {\n\t\tBeforeUpload(ctx context.Context, field string) error\n\t}); ok {\n")
		b.WriteString("\t\tif err := hk.BeforeUpload(ctx, \"" + f.jsonName() + "\"); err != nil {\n\t\t\treturn nil, err\n\t\t}\n\t}\n")
		b.WriteString("\tg, err := filefield.Authorize(ctx, h.Store, h.Claims, " + f.policyName(typ) + ", input.Body)\n")
		b.WriteString("\tif err != nil {\n\t\treturn nil, filefield.MapError(ctx, err)\n\t}\n")
		b.WriteString("\treturn &upload" + typ + "FileOutput{Body: contract.Data[filefield.UploadGrant]{Data: g}}, nil\n}\n\n")
	}
	return b.String()
}
