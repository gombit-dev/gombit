package database

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/gombit-dev/gombit/contract"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type lqItem struct {
	ID       uint `gorm:"primaryKey"`
	Title    string
	AuthorID uint
	Views    int
}

// TestListQueryHelpersSQLite exercises FilterEq / Search / SortBy on SQLite.
// The same assertions run against Postgres and MySQL from the integration suite
// (see TestListQueryHelpers{Postgres,MySQL}) so the SQLite+PG+MySQL matrix the
// working agreement requires is covered.
func TestListQueryHelpersSQLite(t *testing.T) {
	assertListQueryHelpers(t, openSQLite(t))
}

func assertListQueryHelpers(t *testing.T, db *DB) {
	t.Helper()
	seedListQuery(t, db)

	t.Run("FilterEq", func(t *testing.T) {
		ctx := context.Background()
		// Empty raw value is a no-op.
		q, err := FilterEq(ctx, db.Model(&lqItem{}), "author_id", FilterUint, "  ")
		if err != nil {
			t.Fatalf("empty filter: %v", err)
		}
		var all []lqItem
		if err := q.Find(&all).Error; err != nil {
			t.Fatalf("empty filter find: %v", err)
		}
		if len(all) != 3 {
			t.Fatalf("empty filter returned %d rows, want 3 (no-op)", len(all))
		}
		// Coerced uint match (surrounding whitespace is trimmed for non-string kinds).
		q, err = FilterEq(ctx, db.Model(&lqItem{}), "author_id", FilterUint, " 1 ")
		if err != nil {
			t.Fatalf("author filter: %v", err)
		}
		var byAuthor []lqItem
		if err := q.Find(&byAuthor).Error; err != nil {
			t.Fatalf("author filter find: %v", err)
		}
		if len(byAuthor) != 2 {
			t.Fatalf("author_id=' 1 ' returned %d rows, want 2", len(byAuthor))
		}
		// Empty string filter is a no-op.
		q, err = FilterEq(ctx, db.Model(&lqItem{}), "title", FilterString, "")
		if err != nil {
			t.Fatalf("empty string filter: %v", err)
		}
		var emptyStringRows []lqItem
		if err := q.Find(&emptyStringRows).Error; err != nil {
			t.Fatalf("empty string filter find: %v", err)
		}
		if len(emptyStringRows) != 3 {
			t.Fatalf("empty string filter returned %d rows, want 3 (no-op)", len(emptyStringRows))
		}
		// String filter preserves whitespace byte for byte (issue #694).
		for _, raw := range []string{" sku", "sku ", " "} {
			dry, err := FilterEq(ctx, db.Session(&gorm.Session{DryRun: true}).Model(&lqItem{}), "code", FilterString, raw)
			if err != nil {
				t.Fatalf("FilterString(%q) error: %v", raw, err)
			}
			stmt := dry.Find(&[]lqItem{}).Statement
			if !reflect.DeepEqual(stmt.Vars, []any{raw}) {
				t.Fatalf("FilterString(%q) vars = %#v, want %#v", raw, stmt.Vars, []any{raw})
			}
		}
		// In-database exact match: leading/trailing space does not match untrimmed row,
		// and whitespace-only string is an exact filter rather than a no-op.
		for _, raw := range []string{"Beta 50% off ", " Beta 50% off", " "} {
			q, err = FilterEq(ctx, db.Model(&lqItem{}), "title", FilterString, raw)
			if err != nil {
				t.Fatalf("FilterEq(%q): %v", raw, err)
			}
			var rows []lqItem
			if err := q.Find(&rows).Error; err != nil {
				t.Fatalf("find: %v", err)
			}
			if len(rows) != 0 {
				t.Fatalf("FilterEq(%q) returned %d rows, want 0", raw, len(rows))
			}
		}
		// A value that does not parse as the kind is a 422 on the column.
		_, err = FilterEq(ctx, db.Model(&lqItem{}), "author_id", FilterUint, "not-a-number")
		assertValidationField(t, err, "author_id")
	})

	search := func(t *testing.T, term string) *gorm.DB {
		t.Helper()
		q, err := Search(context.Background(), db.Model(&lqItem{}), []string{"title"}, term)
		if err != nil {
			t.Fatalf("Search(%q): %v", term, err)
		}
		return q
	}
	t.Run("SearchEscapesWildcards", func(t *testing.T) {
		var matches []lqItem
		if err := search(t, "report").Find(&matches).Error; err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(matches) != 1 || matches[0].Title != "Alpha report" {
			t.Fatalf("search 'report' = %+v, want the Alpha row", matches)
		}
		// A literal "%" must not act as a wildcard.
		var literal []lqItem
		if err := search(t, "50%").Find(&literal).Error; err != nil {
			t.Fatalf("search literal percent: %v", err)
		}
		if len(literal) != 1 || literal[0].Title != "Beta 50% off" {
			t.Fatalf("search '50%%' = %+v, want only the Beta row (wildcard escaped)", literal)
		}
		// Empty term is a no-op.
		var none []lqItem
		if err := search(t, "  ").Find(&none).Error; err != nil {
			t.Fatalf("empty search: %v", err)
		}
		if len(none) != 3 {
			t.Fatalf("empty search returned %d rows, want 3 (no-op)", len(none))
		}
	})

	// A term or string filter no text column can hold is a 422 on every
	// driver, not a PostgreSQL 500 (issue #444).
	t.Run("RefusesTermsNoTextColumnHolds", func(t *testing.T) {
		ctx := context.Background()
		for _, bad := range []string{"a\x00b", "a\xffb"} {
			_, err := Search(ctx, db.Model(&lqItem{}), []string{"title"}, bad)
			assertValidationField(t, err, "search")
			_, err = FilterEq(ctx, db.Model(&lqItem{}), "title", FilterString, bad)
			assertValidationField(t, err, "title")
		}
		// A uint over MaxInt64 cannot be bound to PostgreSQL's bigint.
		_, err := FilterEq(ctx, db.Model(&lqItem{}), "author_id", FilterUint, "18446744073709551615")
		assertValidationField(t, err, "author_id")
		if _, err := FilterEq(ctx, db.Model(&lqItem{}), "author_id", FilterUint, "9223372036854775807"); err != nil {
			t.Fatalf("MaxInt64 filter: %v", err)
		}
	})

	t.Run("Ordering", func(t *testing.T) {
		ctx := context.Background()
		allowed := []string{"views"}
		firstView := func(ordering string) int {
			t.Helper()
			q, err := Ordering(ctx, db.Model(&lqItem{}), ordering, allowed, "id")
			if err != nil {
				t.Fatalf("Ordering(%q) error = %v", ordering, err)
			}
			var rows []lqItem
			if err := q.Find(&rows).Error; err != nil {
				t.Fatalf("find: %v", err)
			}
			return rows[0].Views
		}
		if got := firstView("views"); got != 10 {
			t.Fatalf("ascending 'views' first Views = %d, want 10", got)
		}
		if got := firstView("-views"); got != 30 {
			t.Fatalf("descending '-views' first Views = %d, want 30", got)
		}
		// Fallback ordering when ordering is empty.
		q, err := Ordering(ctx, db.Model(&lqItem{}), "", allowed, "id")
		if err != nil {
			t.Fatalf("fallback Ordering error = %v", err)
		}
		var rows []lqItem
		if err := q.Find(&rows).Error; err != nil {
			t.Fatalf("fallback find: %v", err)
		}
		if rows[0].ID != 1 {
			t.Fatalf("fallback first row ID = %d, want 1 (order by id)", rows[0].ID)
		}
	})

	// A requested ordering ends on the fallback, in its direction, so rows with
	// equal sort keys keep one order across pages (issue #455); ordering by the
	// fallback itself does not repeat it. The fallback is a parameter, not "id":
	// a resource whose key column is "code" passes "code".
	t.Run("OrderingTiebreaksOnFallback", func(t *testing.T) {
		ctx := context.Background()
		allowed := []string{"author_id", "id"}
		for ordering, want := range map[string][]clause.OrderByColumn{
			"":           {{Column: clause.Column{Name: "id"}}},
			"author_id":  {{Column: clause.Column{Name: "author_id"}}, {Column: clause.Column{Name: "id"}}},
			"-author_id": {{Column: clause.Column{Name: "author_id"}, Desc: true}, {Column: clause.Column{Name: "id"}, Desc: true}},
			"-id":        {{Column: clause.Column{Name: "id"}, Desc: true}},
		} {
			q, err := Ordering(ctx, db.Model(&lqItem{}), ordering, allowed, "id")
			if err != nil {
				t.Fatalf("Ordering(%q) error = %v", ordering, err)
			}
			var rows []lqItem
			stmt := q.Session(&gorm.Session{DryRun: true}).Find(&rows).Statement
			got, _ := stmt.Clauses["ORDER BY"].Expression.(clause.OrderBy)
			if !reflect.DeepEqual(got.Columns, want) {
				t.Errorf("Ordering(%q) ORDER BY = %+v, want %+v", ordering, got.Columns, want)
			}
		}
		q, err := Ordering(ctx, db.Model(&lqItem{}), "-author_id", allowed, "title")
		if err != nil {
			t.Fatalf("Ordering error = %v", err)
		}
		var titled []lqItem
		got, _ := q.Session(&gorm.Session{DryRun: true}).Find(&titled).Statement.Clauses["ORDER BY"].Expression.(clause.OrderBy)
		if want := []clause.OrderByColumn{{Column: clause.Column{Name: "author_id"}, Desc: true}, {Column: clause.Column{Name: "title"}, Desc: true}}; !reflect.DeepEqual(got.Columns, want) {
			t.Fatalf("fallback title ORDER BY = %+v, want %+v", got.Columns, want)
		}
		q, err = Ordering(ctx, db.Model(&lqItem{}), "-author_id", allowed, "id")
		if err != nil {
			t.Fatalf("Ordering error = %v", err)
		}
		var rows []lqItem
		if err := q.Find(&rows).Error; err != nil {
			t.Fatalf("find: %v", err)
		}
		if len(rows) != 3 || rows[0].AuthorID != 2 || rows[1].ID <= rows[2].ID {
			t.Fatalf("-author_id rows = %+v, want author 2 first, then author 1 by descending id", rows)
		}
	})

	// The API's name of a field need not be its column's (issue #732).
	t.Run("Named", func(t *testing.T) {
		ctx := context.Background()
		q, err := FilterEqNamed(ctx, db.Model(&lqItem{}), "author", "author_id", FilterUint, "1")
		if err != nil {
			t.Fatal(err)
		}
		q, err = OrderingNamed(ctx, q, "-hits", map[string]string{"hits": "views"}, "id")
		if err != nil {
			t.Fatal(err)
		}
		var rows []lqItem
		if err := q.Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0].Views != 30 || rows[1].Views != 10 {
			t.Fatalf("rows = %+v, want author 1's, by descending views", rows)
		}
		_, err = FilterEqNamed(ctx, db.Model(&lqItem{}), "author", "author_id", FilterUint, "x")
		assertValidationField(t, err, "author")
		_, err = OrderingNamed(ctx, db.Model(&lqItem{}), "views", map[string]string{"hits": "views"}, "id")
		assertValidationField(t, err, "ordering")
	})

	t.Run("OrderingRejectsUndeclared", func(t *testing.T) {
		ctx := context.Background()
		_, err := Ordering(ctx, db.Model(&lqItem{}), "author_id", []string{"views"}, "id")
		assertValidationField(t, err, "ordering")
		_, err = Ordering(ctx, db.Model(&lqItem{}), "-author_id", []string{"views"}, "id")
		assertValidationField(t, err, "ordering")
	})
}

func seedListQuery(t *testing.T, db *DB) {
	t.Helper()
	if err := db.AutoMigrate(&lqItem{}); err != nil {
		t.Fatalf("AutoMigrate() error = %v", err)
	}
	if err := db.Where("1 = 1").Delete(&lqItem{}).Error; err != nil {
		t.Fatalf("reset table: %v", err)
	}
	rows := []lqItem{
		{Title: "Alpha report", AuthorID: 1, Views: 30},
		{Title: "Beta 50% off", AuthorID: 1, Views: 10},
		{Title: "Gamma memo", AuthorID: 2, Views: 20},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func assertValidationField(t *testing.T, err error, field string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want validation error on %q", field)
	}
	env, ok := err.(*contract.ErrorEnvelope)
	if !ok {
		t.Fatalf("error type = %T, want *contract.ErrorEnvelope", err)
	}
	if env.Body.Code != contract.CodeValidationError {
		t.Fatalf("error code = %q, want %q", env.Body.Code, contract.CodeValidationError)
	}
	if _, ok := env.Body.Fields[field]; !ok {
		t.Fatalf("validation fields = %v, want a %q entry", env.Body.Fields, field)
	}
}

// --- Runtime contract test -------------------------------------------------
// TestGeneratedListContractRuntime mirrors the exact input struct and handler
// the resource generator emits for a resource declaring searchable / sortable /
// filterable fields (plus a belongs_to, filterable by default), and drives it
// through Huma end to end. It proves the generated shape registers with Huma
// (string query params, no unsupported pointers) and that filter+search+sort+
// pagination behave over a real SQLite database.

type ctItem struct {
	ID       uint `gorm:"primaryKey"`
	Title    string
	AuthorID uint
	Done     bool
}

type ctListInput struct {
	Page     int    `query:"page" doc:"1-based page"`
	PerPage  int    `query:"per_page" doc:"Page size"`
	Search   string `query:"search" doc:"Search"`
	Ordering string `query:"ordering" doc:"Order field; - prefix for DESC"`
	Done     string `query:"done" enum:"true,false" doc:"Filter by Done"`
	AuthorID string `query:"author_id" doc:"Filter by AuthorID"`
}

type ctListOutput struct {
	Body contract.DataMeta[[]ctItem, contract.PageMeta]
}

func TestGeneratedListContractRuntime(t *testing.T) {
	db := openSQLite(t)
	if err := db.AutoMigrate(&ctItem{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Where("1 = 1").Delete(&ctItem{}).Error; err != nil {
		t.Fatalf("reset: %v", err)
	}
	rows := []ctItem{
		{Title: "Zulu", AuthorID: 1, Done: true},
		{Title: "Alpha", AuthorID: 1, Done: false},
		{Title: "Mike", AuthorID: 2, Done: true},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	list := func(ctx context.Context, in *ctListInput) (*ctListOutput, error) {
		page, perPage := contract.ClampPage(in.Page, in.PerPage)
		q := db.WithContext(ctx).Model(&ctItem{})
		q, err := FilterEq(ctx, q, "done", FilterBool, in.Done)
		if err != nil {
			return nil, err
		}
		q, err = FilterEq(ctx, q, "author_id", FilterUint, in.AuthorID)
		if err != nil {
			return nil, err
		}
		q, err = Search(ctx, q, []string{"title"}, in.Search)
		if err != nil {
			return nil, err
		}
		var total int64
		if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return nil, contract.WithContext(ctx, contract.Internal("count"))
		}
		q, err = Ordering(ctx, q, in.Ordering, []string{"title"}, "id")
		if err != nil {
			return nil, err
		}
		var out []ctItem
		if err := q.Offset(contract.PageOffset(page, perPage)).Limit(perPage).Find(&out).Error; err != nil {
			return nil, contract.WithContext(ctx, contract.Internal("list"))
		}
		return &ctListOutput{Body: contract.DataMeta[[]ctItem, contract.PageMeta]{Data: out, Meta: &contract.PageMeta{Page: page, PerPage: perPage, Total: total}}}, nil
	}

	_, api := humatest.New(t)
	huma.Register(api, huma.Operation{OperationID: "list-ct", Method: http.MethodGet, Path: "/items"}, list)

	// Filter by FK: author_id=1 -> 2 rows.
	if got := decodeList(t, api.Get("/items?author_id=1")); len(got.Meta) == 0 || got.total() != 2 || len(got.Data) != 2 {
		t.Fatalf("author_id=1 total=%d rows=%d", got.total(), len(got.Data))
	}
	// Filter by bool: done=true -> 2 rows.
	if got := decodeList(t, api.Get("/items?done=true")); got.total() != 2 {
		t.Fatalf("done=true total=%d, want 2", got.total())
	}
	// Search: search=al -> Alpha only.
	if got := decodeList(t, api.Get("/items?search=al")); got.total() != 1 || got.Data[0].Title != "Alpha" {
		t.Fatalf("search=al = %+v", got.Data)
	}
	// Order desc by title (-title) -> Zulu first.
	if got := decodeList(t, api.Get("/items?ordering=-title")); got.Data[0].Title != "Zulu" {
		t.Fatalf("ordering=-title first = %q, want Zulu", got.Data[0].Title)
	}
	// Default order (no ?ordering) is by id -> first inserted (Zulu) first.
	if got := decodeList(t, api.Get("/items")); got.Data[0].Title != "Zulu" {
		t.Fatalf("default first = %q, want Zulu (id order)", got.Data[0].Title)
	}
	// Undeclared ordering field -> 422.
	if resp := api.Get("/items?ordering=author_id"); resp.Code != 422 {
		t.Fatalf("ordering=author_id code = %d, want 422; body=%s", resp.Code, resp.Body.String())
	}
	// Bad filter value -> 422.
	if resp := api.Get("/items?author_id=nope"); resp.Code != 422 {
		t.Fatalf("author_id=nope code = %d, want 422; body=%s", resp.Code, resp.Body.String())
	}
}

type ctDecoded struct {
	Data []ctItem       `json:"data"`
	Meta map[string]any `json:"meta"`
}

func (d ctDecoded) total() int {
	if v, ok := d.Meta["total"].(float64); ok {
		return int(v)
	}
	return -1
}

func TestFilterEqUUIDCanonical(t *testing.T) {
	db := openSQLite(t)
	ctx := context.Background()
	if _, err := FilterEq(ctx, db.Model(&lqItem{}), "id", FilterUUID, "nope"); err == nil {
		t.Fatal("invalid uuid filter accepted")
	}
	q, err := FilterEq(ctx, db.Session(&gorm.Session{DryRun: true}).Model(&lqItem{}), "id", FilterUUID, "550E8400-E29B-41D4-A716-446655440000")
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Find(&[]lqItem{}).Error; err != nil {
		t.Fatal(err)
	}
	if len(q.Statement.Vars) != 1 || q.Statement.Vars[0] != "550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("vars = %#v", q.Statement.Vars)
	}
}

func decodeList(t *testing.T, resp *httptest.ResponseRecorder) ctDecoded {
	t.Helper()
	if resp.Code != 200 {
		t.Fatalf("code = %d, want 200; body=%s", resp.Code, resp.Body.String())
	}
	var out ctDecoded
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", resp.Body.String(), err)
	}
	return out
}

type narrowRow struct {
	ID    uint `gorm:"primaryKey"`
	Small int16
	Mid   *int32
	Tiny  uint8
	Typed int64 `gorm:"type:smallint"`
	Big   int64
	Money int `gorm:"type:decimal(12,0)"`
}

// TestFilterEqBeyondTheColumn is issue #707: PostgreSQL failed the query for a
// number that does not fit the column, where the others find no row.
func TestFilterEqBeyondTheColumn(t *testing.T) {
	assertFilterEqBeyondTheColumn(t, openSQLite(t))
}

func assertFilterEqBeyondTheColumn(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	_ = db.Migrator().DropTable(&narrowRow{})
	t.Cleanup(func() { _ = db.Migrator().DropTable(&narrowRow{}) })
	if err := db.AutoMigrate(&narrowRow{}); err != nil {
		t.Fatal(err)
	}
	five := int32(5)
	if err := db.Create(&narrowRow{Small: 5, Mid: &five, Tiny: 5, Typed: 5, Big: 5, Money: 5}).Error; err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"small", "mid", "tiny", "typed", "big", "money"} {
		for _, kind := range []FilterKind{FilterInt, FilterInt64, FilterUint} {
			for raw, want := range map[string]int64{"5": 1, "6": 0, "40000": 0, "3000000000": 0, "9223372036854775807": 0} {
				q, err := FilterEq(ctx, db.Model(&narrowRow{}), column, kind, raw)
				if err != nil {
					t.Fatal(err)
				}
				var total int64
				var rows []narrowRow
				if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil || total != want {
					t.Errorf("%s = %s (kind %d): count = %d, %v, want %d", column, raw, kind, total, err, want)
				}
				if err := q.Order("id").Limit(10).Find(&rows).Error; err != nil || int64(len(rows)) != want {
					t.Errorf("%s = %s (kind %d): %d rows, %v, want %d", column, raw, kind, len(rows), err, want)
				}
			}
		}
	}
}
