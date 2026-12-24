package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gombit-dev/gombit/admin"
	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/contract"
	"github.com/gombit-dev/gombit/framework"
	"github.com/gombit-dev/gombit/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type rowEnvelope struct {
	Data map[string]any `json:"data"`
}

type listEnvelope struct {
	Data []map[string]any   `json:"data"`
	Meta *contract.PageMeta `json:"meta"`
}

func TestAdminCreateKeepsExplicitZero(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Person struct {
		ID     uint          `gorm:"primaryKey" json:"id"`
		Count  int           `json:"count" validate:"min=0;default=1"`
		Active bool          `json:"active" validate:"default=true"`
		Price  types.Decimal `json:"price" validate:"max=10"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Person{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Person{}, admin.Options{
		Slug: "people",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "count", Type: admin.TypeInteger},
			{Name: "active", Type: admin.TypeBoolean},
			{Name: "price", Type: admin.TypeDecimal},
		},
		List: []string{"count"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	explicit := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/people", `{"count":0,"active":false,"price":"1"}`)
	if explicit.Code != http.StatusOK {
		t.Fatalf("explicit status = %d; body: %s", explicit.Code, explicit.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(explicit.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Data["count"] != float64(0) || created.Data["active"] != false {
		t.Fatalf("explicit zero was rewritten: %#v", created.Data)
	}

	omitted := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/people", `{"price":"1"}`)
	if omitted.Code != http.StatusOK {
		t.Fatalf("omitted status = %d; body: %s", omitted.Code, omitted.Body.String())
	}
	var filled rowEnvelope
	if err := json.Unmarshal(omitted.Body.Bytes(), &filled); err != nil {
		t.Fatalf("decode omitted: %v", err)
	}
	if filled.Data["count"] != float64(1) || filled.Data["active"] != true {
		t.Fatalf("omitted fields did not take the default: %#v", filled.Data)
	}

	over := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/people", `{"price":"11"}`)
	if over.Code != http.StatusUnprocessableEntity {
		t.Fatalf("over max status = %d; body: %s", over.Code, over.Body.String())
	}
}

func TestAdminSemanticStringWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Person struct {
		ID     uint    `gorm:"primaryKey" json:"id"`
		Work   string  `gorm:"not null" json:"work" format:"email"`
		Site   *string `json:"site" format:"uri"`
		Handle *string `json:"handle" pattern:"^[-a-zA-Z0-9_]+$"`
		Addr   *string `json:"addr" format:"ip"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Person{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Person{}, admin.Options{
		Slug: "people",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "work", Type: admin.TypeString, Required: true},
			{Name: "site", Type: admin.TypeString},
			{Name: "handle", Type: admin.TypeString},
			{Name: "addr", Type: admin.TypeString},
		},
		List: []string{"work"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	bad := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/people", `{"work":"not-an-email"}`)
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad email status = %d; body: %s", bad.Code, bad.Body.String())
	}
	blank := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/people", `{"work":"ada@example.com","site":"","handle":"","addr":""}`)
	if blank.Code != http.StatusOK {
		t.Fatalf("blank optional status = %d; body: %s", blank.Code, blank.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(blank.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Data["site"] != nil || created.Data["handle"] != nil || created.Data["addr"] != nil {
		t.Fatalf("blank optionals stored as values: %#v", created.Data)
	}
	badSlug := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/people", `{"work":"ada@example.com","handle":"has space"}`)
	if badSlug.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad slug status = %d; body: %s", badSlug.Code, badSlug.Body.String())
	}
}

func TestAdminBlankSemanticStringUsesDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Page struct {
		ID   uint    `gorm:"primaryKey" json:"id"`
		Site *string `json:"site" format:"uri" validate:"default=https://example.com"`
		Name string  `json:"name"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Page{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Page{}, admin.Options{Slug: "pages"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	meta := doRequest(app, jar, http.MethodGet, "/api/v1/admin/meta/pages", "")
	if strings.Contains(meta.Body.String(), `"search":["site"`) {
		t.Fatalf("url must not be searchable: %s", meta.Body.String())
	}
	if !strings.Contains(meta.Body.String(), `"search":["name"]`) {
		t.Fatalf("name must stay searchable: %s", meta.Body.String())
	}
	for _, body := range []string{`{"site":""}`, `{"site":null}`, `{}`} {
		rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/pages", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("body %s status = %d; body: %s", body, rec.Code, rec.Body.String())
		}
		var created rowEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if created.Data["site"] != "https://example.com" {
			t.Fatalf("body %s site = %#v", body, created.Data["site"])
		}
	}
	if err := admin.Register(app, Page{}, admin.Options{Slug: "pages-filter", Filter: []string{"site"}}); err == nil {
		t.Fatal("filtering a url by the string wire type must be rejected")
	}
}

func TestAdminSlugAlphabetRegexStaysAString(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Row struct {
		ID     uint   `gorm:"primaryKey" json:"id"`
		Token  string `json:"token" validate:"pattern=^[-a-zA-Z0-9_]+$"`
		Handle string `json:"handle" pattern:"^[-a-zA-Z0-9_]+$"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Row{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Row{}, admin.Options{
		Slug:   "tokens",
		Filter: []string{"token"},
	}); err != nil {
		t.Fatalf("user regex must stay filterable: %v", err)
	}
	if err := admin.Register(app, Row{}, admin.Options{
		Slug:   "handles",
		Filter: []string{"handle"},
	}); err == nil || !strings.Contains(err.Error(), "slug") {
		t.Fatalf("struct-tag slug filter error = %v", err)
	}
}

func TestAdminEmptyStringDoesNotClearOptionalNumber(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Item struct {
		ID   uint   `gorm:"primaryKey" json:"id"`
		Qty  *int   `json:"qty"`
		Note string `json:"note"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Item{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Item{}, admin.Options{
		Slug: "items",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "qty", Type: admin.TypeInteger},
			{Name: "note", Type: admin.TypeString},
		},
		List: []string{"note"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	blankQty := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/items", `{"qty":""}`)
	if blankQty.Code != http.StatusUnprocessableEntity {
		t.Fatalf("blank qty status = %d; body: %s", blankQty.Code, blankQty.Body.String())
	}
	note := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/items", `{"note":""}`)
	if note.Code != http.StatusOK {
		t.Fatalf("blank note status = %d; body: %s", note.Code, note.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(note.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Data["note"] != "" || created.Data["qty"] != nil {
		t.Fatalf("plain string blank = %#v", created.Data)
	}
}

func TestAdminHostnameBlankIsNull(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Row struct {
		ID   uint    `gorm:"primaryKey" json:"id"`
		Host *string `json:"host" format:"hostname"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Row{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Row{}, admin.Options{Slug: "hosts"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/hosts", `{"host":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("blank host status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Data["host"] != nil {
		t.Fatalf("hostname blank = %#v", created.Data["host"])
	}
	var got Row
	if err := app.DB().First(&got).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Host != nil {
		t.Fatalf("stored host = %#v", got.Host)
	}
}

func TestAdminURIReferenceBlankStaysEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Row struct {
		ID  uint    `gorm:"primaryKey" json:"id"`
		Ref *string `json:"ref" format:"uri-reference"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Row{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Row{}, admin.Options{Slug: "refs"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/refs", `{"ref":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("blank ref status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Data["ref"] != "" {
		t.Fatalf("uri-reference blank = %#v", created.Data["ref"])
	}
	var got Row
	if err := app.DB().First(&got).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Ref == nil || *got.Ref != "" {
		t.Fatalf("stored ref = %#v", got.Ref)
	}
}

func TestAdminNonPointerPatternRejectsEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Item struct {
		ID   uint    `gorm:"primaryKey" json:"id"`
		Code string  `json:"code" validate:"pattern=^[a-z]+$"`
		Site *string `json:"site" format:"uri"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Item{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Item{}, admin.Options{
		Slug: "codes",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "code", Type: admin.TypeString, Pattern: "^[a-z]+$"},
			{Name: "site", Type: admin.TypeString, Format: "uri"},
		},
		List: []string{"code"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	blank := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/codes", `{"code":""}`)
	if blank.Code != http.StatusUnprocessableEntity {
		t.Fatalf("blank code status = %d; body: %s", blank.Code, blank.Body.String())
	}
	site := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/codes", `{"code":"ab","site":""}`)
	if site.Code != http.StatusOK {
		t.Fatalf("blank site status = %d; body: %s", site.Code, site.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(site.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Data["code"] != "ab" || created.Data["site"] != nil {
		t.Fatalf("pointer blank = %#v", created.Data)
	}
	var got Item
	if err := app.DB().First(&got).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Code != "ab" || got.Site != nil {
		t.Fatalf("stored code=%q site=%v", got.Code, got.Site)
	}
}

func TestResourceCRUDAndAuthz(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)

	create := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"Alpha","sku":"a-1","price":10}`)
	if create.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", create.Code, create.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Data["name"] != "Alpha" {
		t.Fatalf("created name = %#v", created.Data["name"])
	}
	id := fmt.Sprint(asInt(created.Data["id"]))

	got := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets/"+id, "")
	if got.Code != http.StatusOK {
		t.Fatalf("detail status = %d; body: %s", got.Code, got.Body.String())
	}

	patch := doRequest(app, jar, http.MethodPatch, "/api/v1/admin/resources/widgets/"+id, `{"note":"updated"}`)
	if patch.Code != http.StatusOK {
		t.Fatalf("patch status = %d; body: %s", patch.Code, patch.Body.String())
	}
	var updated rowEnvelope
	if err := json.Unmarshal(patch.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if updated.Data["note"] != "updated" {
		t.Fatalf("note = %#v", updated.Data["note"])
	}

	list := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d; body: %s", list.Code, list.Body.String())
	}
	var listed listEnvelope
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Meta == nil || listed.Meta.Total != 1 {
		t.Fatalf("list meta = %+v", listed.Meta)
	}

	del := doRequest(app, jar, http.MethodDelete, "/api/v1/admin/resources/widgets/"+id, "")
	if del.Code != http.StatusOK {
		t.Fatalf("delete status = %d; body: %s", del.Code, del.Body.String())
	}
	missing := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets/"+id, "")
	assertError(t, missing, http.StatusNotFound, "not_found")
}

func TestResourcePatchClearsOptionalFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)

	create := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets",
		`{"name":"Alpha","sku":"keep-me","price":10,"note":"hello"}`)
	if create.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", create.Code, create.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	id := fmt.Sprint(asInt(created.Data["id"]))
	path := "/api/v1/admin/resources/widgets/" + id

	omit := doRequest(app, jar, http.MethodPatch, path, `{"price":99}`)
	if omit.Code != http.StatusOK {
		t.Fatalf("omit-key patch status = %d; body: %s", omit.Code, omit.Body.String())
	}
	assertStoredWidget(t, app, created.Data["id"], Widget{Name: "Alpha", SKU: "keep-me", Price: 99, Note: "hello"})

	clearNull := doRequest(app, jar, http.MethodPatch, path, `{"note":null}`)
	if clearNull.Code != http.StatusOK {
		t.Fatalf("null patch status = %d; body: %s", clearNull.Code, clearNull.Body.String())
	}
	assertStoredWidget(t, app, created.Data["id"], Widget{Name: "Alpha", SKU: "keep-me", Price: 99, Note: ""})

	setNote := doRequest(app, jar, http.MethodPatch, path, `{"note":"again"}`)
	if setNote.Code != http.StatusOK {
		t.Fatalf("restore patch status = %d; body: %s", setNote.Code, setNote.Body.String())
	}
	clearEmpty := doRequest(app, jar, http.MethodPatch, path, `{"note":""}`)
	if clearEmpty.Code != http.StatusOK {
		t.Fatalf("empty-string patch status = %d; body: %s", clearEmpty.Code, clearEmpty.Body.String())
	}
	assertStoredWidget(t, app, created.Data["id"], Widget{Name: "Alpha", SKU: "keep-me", Price: 99, Note: ""})

	required := doRequest(app, jar, http.MethodPatch, path, `{"name":null}`)
	assertError(t, required, http.StatusUnprocessableEntity, contract.CodeValidationError)
	env := decodeError(t, required)
	if len(env.Fields["name"]) == 0 {
		t.Fatalf("fields.name missing; %#v", env.Fields)
	}
	assertStoredWidget(t, app, created.Data["id"], Widget{Name: "Alpha", SKU: "keep-me", Price: 99, Note: ""})
}

func TestResourcePatchClearsNullablePointerAndJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Doc struct {
		ID      uint            `gorm:"primaryKey" json:"id"`
		Title   string          `json:"title"`
		Note    *string         `json:"note"`
		Payload json.RawMessage `json:"payload"`
		Due     *time.Time      `json:"due"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Doc{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Doc{}, admin.Options{
		Slug: "docs",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "title", Type: admin.TypeString, Required: true},
			{Name: "note", Type: admin.TypeText},
			{Name: "payload", Type: admin.TypeJSON},
			{Name: "due", Type: admin.TypeDateTime},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	note := "hello"
	due := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	doc := Doc{Title: "Memo", Note: &note, Payload: json.RawMessage(`{"k":1}`), Due: &due}
	if err := app.DB().Create(&doc).Error; err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	jar := loginSuperuser(t, app)
	path := fmt.Sprintf("/api/v1/admin/resources/docs/%d", doc.ID)

	clear := doRequest(app, jar, http.MethodPatch, path, `{"note":null,"payload":null,"due":null}`)
	if clear.Code != http.StatusOK {
		t.Fatalf("clear patch status = %d; body: %s", clear.Code, clear.Body.String())
	}

	var stored Doc
	if err := app.DB().First(&stored, doc.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.Title != "Memo" {
		t.Fatalf("title = %q, want Memo (omitted key must stay unchanged)", stored.Title)
	}
	if stored.Note != nil {
		t.Fatalf("note = %#v, want nil", stored.Note)
	}
	if len(stored.Payload) != 0 {
		t.Fatalf("payload = %#v, want nil/empty", stored.Payload)
	}
	if stored.Due != nil {
		t.Fatalf("due = %#v, want nil", stored.Due)
	}
}

// The admin data plane refuses a timestamp no supported database can store
// and return (issue #443) on create and update, through the same database
// callback as every other write: a 422 on the field, and nothing stored. On
// Postgres year 0 used to be kept as 1 BC, breaking every later read of the row.
func TestResourceWritesRefuseOutOfRangeTimestamps(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Deadline struct {
		ID    uint       `gorm:"primaryKey" json:"id"`
		Title string     `json:"title"`
		Due   *time.Time `json:"due"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Deadline{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Deadline{}, admin.Options{
		Slug: "deadlines",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "title", Type: admin.TypeString, Required: true},
			{Name: "due", Type: admin.TypeDateTime},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	created := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/deadlines", `{"title":"P-6","due":"0000-01-01T00:00:00Z"}`)
	assertError(t, created, http.StatusUnprocessableEntity, contract.CodeValidationError)
	if env := decodeError(t, created); len(env.Fields["due"]) == 0 {
		t.Fatalf("create: fields.due missing; %#v", env.Fields)
	}

	due := time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)
	row := Deadline{Title: "ok", Due: &due}
	if err := app.DB().Create(&row).Error; err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	patched := doRequest(app, jar, http.MethodPatch, fmt.Sprintf("/api/v1/admin/resources/deadlines/%d", row.ID), `{"due":"0000-01-01T00:00:00Z"}`)
	assertError(t, patched, http.StatusUnprocessableEntity, contract.CodeValidationError)

	var rows []Deadline
	if err := app.DB().Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Due == nil || !rows[0].Due.Equal(due) {
		t.Fatalf("a refused admin write changed the table: %+v", rows)
	}
}

func TestResourceJSONAndUUIDWrites(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Token struct {
		ID      uint            `gorm:"primaryKey" json:"id"`
		Token   uuid.UUID       `gorm:"type:uuid;not null" json:"token"`
		Payload json.RawMessage `json:"payload"`
		Title   string          `json:"title"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Token{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Token{}, admin.Options{
		Slug: "tokens",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "token", Type: admin.TypeUUID, Required: true},
			{Name: "payload", Type: admin.TypeJSON},
			{Name: "title", Type: admin.TypeString, Required: true},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	exampleUUID := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	create := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/tokens",
		fmt.Sprintf(`{"title":"k","token":"%s","payload":{"a":1}}`, exampleUUID))
	if create.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", create.Code, create.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	id := fmt.Sprint(asInt(created.Data["id"]))

	var stored Token
	if err := app.DB().First(&stored, created.Data["id"]).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.Token != exampleUUID {
		t.Fatalf("token = %s, want %s", stored.Token, exampleUUID)
	}
	if string(stored.Payload) != `{"a":1}` {
		t.Fatalf("payload = %s, want {\"a\":1}", stored.Payload)
	}

	patch := doRequest(app, jar, http.MethodPatch, "/api/v1/admin/resources/tokens/"+id, `{"payload":{"b":2}}`)
	if patch.Code != http.StatusOK {
		t.Fatalf("patch status = %d; body: %s", patch.Code, patch.Body.String())
	}
	if err := app.DB().First(&stored, created.Data["id"]).Error; err != nil {
		t.Fatalf("reload after patch: %v", err)
	}
	if string(stored.Payload) != `{"b":2}` {
		t.Fatalf("patched payload = %s, want {\"b\":2}", stored.Payload)
	}

	// A document of any JSON type is stored as sent and comes back as such: a
	// string stays one when its characters are JSON themselves (#697).
	for _, doc := range []string{`"hello"`, `"42"`, `"{\"a\":1}"`, `"null"`, `""`, `42`, `true`, `[1]`} {
		patch := doRequest(app, jar, http.MethodPatch, "/api/v1/admin/resources/tokens/"+id, `{"payload":`+doc+`}`)
		if patch.Code != http.StatusOK || !strings.Contains(patch.Body.String(), `"payload":`+doc) {
			t.Errorf("patch %s = %d %s", doc, patch.Code, patch.Body)
		}
		if err := app.DB().First(&stored, created.Data["id"]).Error; err != nil {
			t.Fatal(err)
		}
		if string(stored.Payload) != doc {
			t.Errorf("patched payload = %s, want %s", stored.Payload, doc)
		}
	}
}

// A plain []byte is a json field too, and a row carries it as base64. Saving
// that string back must keep the bytes, not store the base64 text.
func TestResourceByteSliceRoundTrips(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Blob struct {
		ID   uint   `gorm:"primaryKey" json:"id"`
		Data []byte `json:"data"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Blob{}); err != nil {
		t.Fatal(err)
	}
	if err := admin.Register(app, Blob{}, admin.Options{Slug: "blobs", Fields: []admin.Field{
		{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
		{Name: "data", Type: admin.TypeJSON},
	}}); err != nil {
		t.Fatal(err)
	}
	blob := Blob{Data: []byte(`{"a":1}`)}
	if err := app.DB().Create(&blob).Error; err != nil {
		t.Fatal(err)
	}
	jar := loginSuperuser(t, app)
	path := fmt.Sprintf("/api/v1/admin/resources/blobs/%d", blob.ID)
	stored := func() string {
		t.Helper()
		var row Blob
		if err := app.DB().First(&row, blob.ID).Error; err != nil {
			t.Fatal(err)
		}
		return string(row.Data)
	}

	var got rowEnvelope
	if err := json.Unmarshal(doRequest(app, jar, http.MethodGet, path, "").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"data": got.Data["data"]})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(app, jar, http.MethodPatch, path, string(body)); rec.Code != http.StatusOK || stored() != `{"a":1}` {
		t.Fatalf("saving %s back = %d, stored %q; want the bytes unchanged", body, rec.Code, stored())
	}
	if rec := doRequest(app, jar, http.MethodPatch, path, `{"data":"eyJhIjoyfQ=="}`); rec.Code != http.StatusOK || stored() != `{"a":2}` {
		t.Fatalf("patch = %d %s, stored %q", rec.Code, rec.Body, stored())
	}
	rec := doRequest(app, jar, http.MethodPatch, path, `{"data":"not base64"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "must be base64") || stored() != `{"a":2}` {
		t.Fatalf("plain text = %d %s, stored %q; want 422 and the bytes unchanged", rec.Code, rec.Body, stored())
	}
}

func TestResourceAnonymousUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	rec := doRequest(app, nil, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	assertError(t, rec, http.StatusUnauthorized, "authentication")
}

func TestResourceNonSuperuserForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginUser(t, app, "staff@example.com", testPassword)
	rec := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	assertError(t, rec, http.StatusForbidden, "authorization")
}

func TestResourceViewOnlyPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	widget := Widget{Name: "Read only", SKU: "ro-1"}
	if err := app.DB().Create(&widget).Error; err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	email := "resource-viewer@example.com"
	jar := loginUser(t, app, email, testPassword)
	grantGroupPermission(t, app, email, "admin.widgets.view")

	list := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	if list.Code != http.StatusOK {
		t.Fatalf("view-only list status = %d; body: %s", list.Code, list.Body.String())
	}
	detail := doRequest(app, jar, http.MethodGet, fmt.Sprintf("/api/v1/admin/resources/widgets/%d", widget.ID), "")
	if detail.Code != http.StatusOK {
		t.Fatalf("view-only detail status = %d; body: %s", detail.Code, detail.Body.String())
	}

	create := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"Denied"}`)
	assertError(t, create, http.StatusForbidden, "authorization")
	update := doRequest(
		app,
		jar,
		http.MethodPatch,
		fmt.Sprintf("/api/v1/admin/resources/widgets/%d", widget.ID),
		`{"name":"Denied"}`,
	)
	assertError(t, update, http.StatusForbidden, "authorization")
	del := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/widgets/%d", widget.ID), "")
	assertError(t, del, http.StatusForbidden, "authorization")
}

func TestResourceCustomPermissionKeyIsEnforced(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	const customView = "inventory.widgets.read"
	registerWidgets(t, app, func(opts *admin.Options) {
		opts.Permissions.View = customView
	})
	email := "custom-viewer@example.com"
	jar := loginUser(t, app, email, testPassword)

	defaultGrant, err := auth.EnsurePermission(
		context.Background(),
		app.DB(),
		"admin.widgets.view",
		"",
	)
	if err != nil {
		t.Fatalf("EnsurePermission(default): %v", err)
	}
	var user auth.User
	if err := app.DB().Where("email = ?", email).First(&user).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}
	if err := auth.GrantPermissionToUser(context.Background(), app.DB(), &user, &defaultGrant); err != nil {
		t.Fatalf("GrantPermissionToUser(default): %v", err)
	}
	denied := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	assertError(t, denied, http.StatusForbidden, "authorization")

	customGrant, err := auth.EnsurePermission(context.Background(), app.DB(), customView, "")
	if err != nil {
		t.Fatalf("EnsurePermission(custom): %v", err)
	}
	if err := auth.GrantPermissionToUser(context.Background(), app.DB(), &user, &customGrant); err != nil {
		t.Fatalf("GrantPermissionToUser(custom): %v", err)
	}
	allowed := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	if allowed.Code != http.StatusOK {
		t.Fatalf("custom permission list status = %d; body: %s", allowed.Code, allowed.Body.String())
	}
}

func TestResourceUnknownSlugNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)
	rec := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/missing", "")
	assertError(t, rec, http.StatusNotFound, "not_found")
}

func TestResourceUnknownIDNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)
	rec := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets/9999", "")
	assertError(t, rec, http.StatusNotFound, "not_found")
}

func TestResourceDuplicateUniqueReturnsConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	if err := app.DB().Exec("CREATE UNIQUE INDEX idx_widgets_sku ON widgets(sku)").Error; err != nil {
		t.Fatalf("CREATE UNIQUE INDEX error = %v", err)
	}
	jar := loginSuperuser(t, app)
	first := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"Alpha","sku":"dup","price":10}`)
	if first.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", first.Code, first.Body.String())
	}
	dup := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"Beta","sku":"dup","price":20}`)
	assertError(t, dup, http.StatusConflict, "conflict")
}

func TestResourceDisabledActionForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app, func(o *admin.Options) {
		o.Actions.Delete = false
	})
	jar := loginSuperuser(t, app)
	create := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"Keep"}`)
	if create.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", create.Code, create.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	id := fmt.Sprint(asInt(created.Data["id"]))
	rec := doRequest(app, jar, http.MethodDelete, "/api/v1/admin/resources/widgets/"+id, "")
	assertError(t, rec, http.StatusForbidden, "authorization")
}

func TestResourceValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)

	missing := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{}`)
	assertError(t, missing, http.StatusUnprocessableEntity, contract.CodeValidationError)
	env := decodeError(t, missing)
	if len(env.Fields["name"]) == 0 {
		t.Fatalf("fields.name missing; %#v", env.Fields)
	}

	readonly := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"id":9,"name":"X"}`)
	assertError(t, readonly, http.StatusUnprocessableEntity, contract.CodeValidationError)

	unknown := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"X","nope":1}`)
	assertError(t, unknown, http.StatusUnprocessableEntity, contract.CodeValidationError)
}

func TestResourceCreateInvalidRequiredFieldReportsCoercionError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app, func(o *admin.Options) {
		for i := range o.Fields {
			if o.Fields[i].Name == "price" {
				o.Fields[i].Required = true
			}
		}
	})
	jar := loginSuperuser(t, app)

	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets",
		`{"name":"X","price":"not-a-number"}`)
	assertError(t, rec, http.StatusUnprocessableEntity, contract.CodeValidationError)

	env := decodeError(t, rec)
	got := env.Fields["price"]
	if len(got) != 1 || got[0] != "must be an integer" {
		t.Fatalf("fields.price = %#v, want [\"must be an integer\"]", got)
	}
}

func TestResourceCreateMixedMissingAndInvalidRequiredFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app, func(o *admin.Options) {
		for i := range o.Fields {
			if o.Fields[i].Name == "price" {
				o.Fields[i].Required = true
			}
		}
	})
	jar := loginSuperuser(t, app)

	// "name" is required and absent; "price" is required and present but
	// invalid. Each must keep its own distinct message.
	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets",
		`{"price":"not-a-number"}`)
	assertError(t, rec, http.StatusUnprocessableEntity, contract.CodeValidationError)

	env := decodeError(t, rec)
	if got := env.Fields["name"]; len(got) != 1 || got[0] != "is required" {
		t.Fatalf("fields.name = %#v, want [\"is required\"]", got)
	}
	if got := env.Fields["price"]; len(got) != 1 || got[0] != "must be an integer" {
		t.Fatalf("fields.price = %#v, want [\"must be an integer\"]", got)
	}
}

func TestResourceListPaginationSearchOrderFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)

	fixtures := []string{
		`{"name":"Alpha","sku":"s-a","price":30}`,
		`{"name":"Beta","sku":"s-b","price":10}`,
		`{"name":"Gamma","sku":"s-a","price":20}`,
	}
	for _, body := range fixtures {
		rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("create %s status = %d; body: %s", body, rec.Code, rec.Body.String())
		}
	}

	page := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?page=1&per_page=2", "")
	if page.Code != http.StatusOK {
		t.Fatalf("page status = %d; body: %s", page.Code, page.Body.String())
	}
	var paged listEnvelope
	if err := json.Unmarshal(page.Body.Bytes(), &paged); err != nil {
		t.Fatalf("decode page: %v", err)
	}
	if paged.Meta == nil || paged.Meta.Page != 1 || paged.Meta.PerPage != 2 || paged.Meta.Total != 3 {
		t.Fatalf("page meta = %+v", paged.Meta)
	}
	if len(paged.Data) != 2 {
		t.Fatalf("page data len = %d, want 2", len(paged.Data))
	}

	// A page so far out that its offset would overflow is empty, not the
	// first page under a wrapped offset (issue #441).
	far := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?page=9223372036854775807&per_page=2", "")
	var farPaged listEnvelope
	if err := json.Unmarshal(far.Body.Bytes(), &farPaged); err != nil || far.Code != http.StatusOK {
		t.Fatalf("far page status = %d, err %v; body: %s", far.Code, err, far.Body.String())
	}
	if len(farPaged.Data) != 0 || farPaged.Meta == nil || farPaged.Meta.Total != 3 {
		t.Fatalf("far page = %+v, want no rows and total 3", farPaged)
	}

	search := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?search=Beta", "")
	var found listEnvelope
	if err := json.Unmarshal(search.Body.Bytes(), &found); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	if found.Meta == nil || found.Meta.Total != 1 || len(found.Data) != 1 || found.Data[0]["name"] != "Beta" {
		t.Fatalf("search = %+v", found)
	}

	// Search is ASCII case-insensitive regardless of driver collation — see
	// issue #200. (Not a full Django icontains equivalent: SQLite's LOWER()
	// only folds ASCII, so Unicode case-folding parity across drivers isn't
	// guaranteed for accented/non-Latin terms.)
	caseInsensitive := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?search=beta", "")
	var foundLower listEnvelope
	if err := json.Unmarshal(caseInsensitive.Body.Bytes(), &foundLower); err != nil {
		t.Fatalf("decode case-insensitive search: %v", err)
	}
	if foundLower.Meta == nil || foundLower.Meta.Total != 1 || len(foundLower.Data) != 1 || foundLower.Data[0]["name"] != "Beta" {
		t.Fatalf("case-insensitive search = %+v", foundLower)
	}

	ordered := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?ordering=-price", "")
	var ranked listEnvelope
	if err := json.Unmarshal(ordered.Body.Bytes(), &ranked); err != nil {
		t.Fatalf("decode order: %v", err)
	}
	if len(ranked.Data) != 3 {
		t.Fatalf("order len = %d", len(ranked.Data))
	}
	if ranked.Data[0]["name"] != "Alpha" {
		t.Fatalf("first ordered = %#v, want Alpha", ranked.Data[0]["name"])
	}

	createdOrder := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?ordering=-created_at", "")
	if createdOrder.Code != http.StatusOK {
		t.Fatalf("ordering created_at status = %d; body: %s", createdOrder.Code, createdOrder.Body.String())
	}

	filtered := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?sku=s-a", "")
	var matches listEnvelope
	if err := json.Unmarshal(filtered.Body.Bytes(), &matches); err != nil {
		t.Fatalf("decode filter: %v", err)
	}
	if matches.Meta == nil || matches.Meta.Total != 2 {
		t.Fatalf("filter meta = %+v data=%+v", matches.Meta, matches.Data)
	}

	badOrder := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets?ordering=note", "")
	assertError(t, badOrder, http.StatusUnprocessableEntity, contract.CodeValidationError)
}

// TestResourceListOrdersByPrimaryKey pages through rows with equal sort keys:
// every list query ends on the primary key, in the requested direction, so
// pages neither repeat nor skip a row whatever order the database scans in
// (issue #455). SQLite's reverse_unordered_selects stands in for a
// PostgreSQL/MySQL plan that does not return rows in insertion order.
func TestResourceListOrdersByPrimaryKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openSQLite(t)
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1) // the pragma is per connection
	app := newCookieAppWithDB(t, db)
	registerWidgets(t, app, func(o *admin.Options) {
		o.Ordering = append(o.Ordering, "id")
	})
	if err := db.AutoMigrate(&keyedGadget{}); err != nil {
		t.Fatalf("AutoMigrate(keyedGadget): %v", err)
	}
	if err := admin.Register(app, keyedGadget{}, admin.Options{
		Slug:     "gadgets",
		Ordering: []string{"name", "price"},
		Actions:  admin.Actions{List: true, Create: true},
	}); err != nil {
		t.Fatalf("admin.Register(keyedGadget): %v", err)
	}
	jar := loginSuperuser(t, app)
	for _, name := range []string{"A", "B", "C", "D", "E"} {
		if res := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"`+name+`","price":5}`); res.Code != http.StatusOK {
			t.Fatalf("create %s status = %d; body: %s", name, res.Code, res.Body.String())
		}
	}
	if err := db.Exec("PRAGMA reverse_unordered_selects = ON").Error; err != nil {
		t.Fatalf("pragma: %v", err)
	}

	for query, want := range map[string]string{
		"":                 "ABCDE",
		"&ordering=price":  "ABCDE",
		"&ordering=-price": "EDCBA",
		"&ordering=name":   "ABCDE",
		"&ordering=-id":    "EDCBA",
	} {
		var names []string
		for page := 1; page <= 3; page++ {
			res := doRequest(app, jar, http.MethodGet, fmt.Sprintf("/api/v1/admin/resources/widgets?page=%d&per_page=2%s", page, query), "")
			var env listEnvelope
			if err := json.Unmarshal(res.Body.Bytes(), &env); err != nil || res.Code != http.StatusOK {
				t.Fatalf("list %q page %d status = %d, err %v; body: %s", query, page, res.Code, err, res.Body.String())
			}
			for _, r := range env.Data {
				names = append(names, r["name"].(string))
			}
		}
		if got := strings.Join(names, ""); got != want {
			t.Errorf("list %q pages = %s, want %s", query, got, want)
		}
	}

	// SQLite's sorter happens to keep ties in rowid order, so pin the
	// tiebreaker on the statement itself.
	orderBy := map[string]string{}
	if err := db.Callback().Query().After("gorm:query").Register("test:order_by", func(tx *gorm.DB) {
		if c, ok := tx.Statement.Clauses["ORDER BY"].Expression.(clause.OrderBy); ok {
			var cols []string
			for _, col := range c.Columns {
				cols = append(cols, fmt.Sprintf("%s desc=%t", col.Column.Name, col.Desc))
			}
			orderBy[tx.Statement.Table] = strings.Join(cols, ",")
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	for _, tc := range []struct{ path, table, want string }{
		{"widgets", "widgets", "id desc=false"},
		{"widgets?ordering=price", "widgets", "price desc=false,id desc=false"},
		{"widgets?ordering=-price", "widgets", "price desc=true,id desc=true"},
		{"widgets?ordering=name", "widgets", "name desc=false,id desc=false"},
		// Ordering by the primary key itself is not repeated as the tiebreaker.
		{"widgets?ordering=id", "widgets", "id desc=false"},
		{"widgets?ordering=-id", "widgets", "id desc=true"},
		// The tiebreaker is the registry's primary-key column, not "id".
		{"gadgets", "keyed_gadgets", "code desc=false"},
		{"gadgets?ordering=-price", "keyed_gadgets", "price desc=true,code desc=true"},
	} {
		delete(orderBy, tc.table)
		res := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/"+tc.path, "")
		if res.Code != http.StatusOK {
			t.Fatalf("list %s status = %d; body: %s", tc.path, res.Code, res.Body.String())
		}
		if got := orderBy[tc.table]; got != tc.want {
			t.Errorf("list %s ORDER BY = %s, want %s", tc.path, got, tc.want)
		}
	}
}

// keyedGadget is a model whose primary key column is not "id".
type keyedGadget struct {
	Code  uint   `gorm:"primaryKey" json:"code"`
	Name  string `json:"name"`
	Price int    `json:"price"`
}

func TestResourceListIncludesImplicitCreatedAt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app, func(o *admin.Options) {
		o.List = []string{"name", "created_at"}
	})
	jar := loginSuperuser(t, app)

	create := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/widgets", `{"name":"Dated"}`)
	if create.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", create.Code, create.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	assertCreatedAtPresent(t, created.Data)

	list := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets", "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d; body: %s", list.Code, list.Body.String())
	}
	var listed listEnvelope
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Data) != 1 {
		t.Fatalf("list len = %d, want 1; body: %s", len(listed.Data), list.Body.String())
	}
	assertCreatedAtPresent(t, listed.Data[0])

	id := fmt.Sprint(asInt(created.Data["id"]))
	detail := doRequest(app, jar, http.MethodGet, "/api/v1/admin/resources/widgets/"+id, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d; body: %s", detail.Code, detail.Body.String())
	}
	var got rowEnvelope
	if err := json.Unmarshal(detail.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	assertCreatedAtPresent(t, got.Data)
}

func TestResourceCreateWithoutCSRFForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	registerWidgets(t, app)
	jar := loginSuperuser(t, app)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/resources/widgets", strings.NewReader(`{"name":"X"}`))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	app.Router().ServeHTTP(rec, req)
	assertError(t, rec, http.StatusForbidden, "authorization")
}

func TestResourceBelongsToStoresFK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Category struct {
		ID   uint   `gorm:"primaryKey" json:"id"`
		Name string `json:"name"`
	}
	type Item struct {
		ID         uint   `gorm:"primaryKey" json:"id"`
		Name       string `json:"name"`
		CategoryID uint   `json:"category_id"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Category{}, &Item{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Item{}, admin.Options{
		Slug: "items",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "name", Type: admin.TypeString, Required: true},
			{
				Name:    "category_id",
				Type:    admin.TypeRelation,
				Related: &admin.Relation{Slug: "categories", Kind: admin.RelBelongsTo, LabelField: "name"},
			},
		},
		List:   []string{"name", "category_id"},
		Filter: []string{"category_id"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/items", `{"name":"Nail","category_id":7}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if asInt(created.Data["category_id"]) != 7 {
		t.Fatalf("category_id = %#v, want 7", created.Data["category_id"])
	}
}

func TestResourceCreateForeignKeyViolationIsValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type FKCategory struct {
		ID uint `gorm:"primaryKey" json:"id"`
	}
	type FKItem struct {
		ID         uint       `gorm:"primaryKey" json:"id"`
		Name       string     `json:"name"`
		CategoryID uint       `json:"category_id"`
		Category   FKCategory `gorm:"constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&FKCategory{}, &FKItem{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, FKItem{}, admin.Options{
		Slug: "fk-items",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "name", Type: admin.TypeString},
			{
				Name:    "category_id",
				Type:    admin.TypeRelation,
				Related: &admin.Relation{Slug: "fk-categories", Kind: admin.RelBelongsTo, LabelField: "id"},
			},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	// Unlike TestResourceBelongsToStoresFK, FKItem.Category is a real GORM
	// association with a DB-level constraint, so a nonexistent category_id
	// reaches the database as an actual foreign-key violation, not just
	// stored as an opaque integer.
	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/fk-items", `{"name":"Nail","category_id":999}`)
	assertError(t, rec, http.StatusUnprocessableEntity, contract.CodeValidationError)
}

func TestResourceCreateNotNullViolationIsValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type StrictWidget struct {
		ID   uint    `gorm:"primaryKey" json:"id"`
		Name *string `gorm:"not null" json:"name"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&StrictWidget{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	// "name" is intentionally not marked Required in the admin metadata, to
	// reproduce the issue's actual scenario: the DB schema enforces NOT
	// NULL even where the admin Field options do not.
	if err := admin.Register(app, StrictWidget{}, admin.Options{
		Slug: "strict-widgets",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "name", Type: admin.TypeString},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/strict-widgets", `{}`)
	assertError(t, rec, http.StatusUnprocessableEntity, contract.CodeValidationError)
}

func TestResourceDeleteForeignKeyViolationIsConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type DelCategory struct {
		ID uint `gorm:"primaryKey" json:"id"`
	}
	type DelItem struct {
		ID         uint        `gorm:"primaryKey" json:"id"`
		CategoryID uint        `json:"category_id"`
		Category   DelCategory `gorm:"constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&DelCategory{}, &DelItem{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	category := DelCategory{}
	if err := app.DB().Create(&category).Error; err != nil {
		t.Fatalf("create fixture category: %v", err)
	}
	if err := app.DB().Create(&DelItem{CategoryID: category.ID}).Error; err != nil {
		t.Fatalf("create fixture item: %v", err)
	}
	if err := admin.Register(app, DelCategory{}, admin.Options{
		Slug: "del-categories",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	// The category is still referenced by DelItem (ON DELETE RESTRICT), so
	// this must be a 409 conflict, not the 422 validation error a bad
	// foreign key on create/update would produce, and not a 500.
	rec := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/del-categories/%d", category.ID), "")
	assertError(t, rec, http.StatusConflict, "conflict")
}

// TestResourceDeleteHardDeleteEnforcesRestrict pins the #220 fix: the admin
// delete is a hard delete, so the database's real ON DELETE RESTRICT fires
// atomically — a referenced parent is a 409 (not a soft delete that leaves a
// live child pointing at an API-404 row), and once the child is gone the parent
// is physically deleted.
func TestResourceDeleteHardDeleteEnforcesRestrict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type RParent struct {
		gorm.Model
		Name string `json:"name"`
	}
	type RChild struct {
		gorm.Model
		ParentID uint    `json:"parent_id"`
		Parent   RParent `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&RParent{}, &RChild{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	parent := RParent{Name: "p"}
	if err := app.DB().Create(&parent).Error; err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child := RChild{ParentID: parent.ID}
	if err := app.DB().Create(&child).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}
	for _, reg := range []struct {
		model any
		slug  string
		field string
	}{
		{RParent{}, "r-parents", "name"},
		{RChild{}, "r-children", "parent_id"},
	} {
		if err := admin.Register(app, reg.model, admin.Options{
			Slug: reg.slug,
			Fields: []admin.Field{
				{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
				{Name: reg.field, Type: admin.TypeString},
			},
		}); err != nil {
			t.Fatalf("Register %s: %v", reg.slug, err)
		}
	}
	jar := loginSuperuser(t, app)

	// Referenced: the database RESTRICT makes the delete a 409, and the parent
	// survives untouched (the failed DELETE changed nothing).
	rec := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/r-parents/%d", parent.ID), "")
	assertError(t, rec, http.StatusConflict, "conflict")
	var still RParent
	if err := app.DB().First(&still, parent.ID).Error; err != nil {
		t.Fatalf("parent must survive a blocked delete, got: %v", err)
	}

	// Remove the child, then the parent deletes and is PHYSICALLY gone — a hard
	// delete, so even Unscoped cannot find it (no dangling soft-deleted row).
	delChild := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/r-children/%d", child.ID), "")
	if delChild.Code != http.StatusOK {
		t.Fatalf("delete child status = %d; body: %s", delChild.Code, delChild.Body.String())
	}
	delParent := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/r-parents/%d", parent.ID), "")
	if delParent.Code != http.StatusOK {
		t.Fatalf("delete parent after child removed status = %d; body: %s", delParent.Code, delParent.Body.String())
	}
	if err := app.DB().Unscoped().First(&RParent{}, parent.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("parent must be physically deleted (hard delete), got: %v", err)
	}
}

// TestResourceDeleteCascadeRemovesChildren verifies that a declared
// ON DELETE CASCADE actually executes under the admin delete (the review's
// finding that "respecting" CASCADE by skipping did nothing): deleting the
// parent removes the child at the database.
func TestResourceDeleteCascadeRemovesChildren(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type CParent struct {
		gorm.Model
		Name string `json:"name"`
	}
	type CChild struct {
		gorm.Model
		ParentID uint    `json:"parent_id"`
		Parent   CParent `gorm:"constraint:OnDelete:CASCADE;" json:"-"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&CParent{}, &CChild{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	parent := CParent{Name: "p"}
	if err := app.DB().Create(&parent).Error; err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := app.DB().Create(&CChild{ParentID: parent.ID}).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := admin.Register(app, CParent{}, admin.Options{
		Slug:   "c-parents",
		Fields: []admin.Field{{Name: "id", Type: admin.TypeInteger, ReadOnly: true}, {Name: "name", Type: admin.TypeString}},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	rec := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/c-parents/%d", parent.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cascade delete status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var remaining int64
	if err := app.DB().Unscoped().Model(&CChild{}).Count(&remaining).Error; err != nil {
		t.Fatalf("count children: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("CASCADE did not remove the child: %d remain", remaining)
	}
}

// TestResourceDeleteSetNullClearsChildFK verifies a declared ON DELETE SET NULL
// actually nulls the child's FK under the admin delete, rather than leaving it
// pointing at a deleted parent.
func TestResourceDeleteSetNullClearsChildFK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type NParent struct {
		gorm.Model
		Name string `json:"name"`
	}
	type NChild struct {
		gorm.Model
		ParentID *uint    `json:"parent_id"` // nullable so SET NULL is legal
		Parent   *NParent `gorm:"constraint:OnDelete:SET NULL;" json:"-"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&NParent{}, &NChild{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	parent := NParent{Name: "p"}
	if err := app.DB().Create(&parent).Error; err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child := NChild{ParentID: &parent.ID}
	if err := app.DB().Create(&child).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := admin.Register(app, NParent{}, admin.Options{
		Slug:   "n-parents",
		Fields: []admin.Field{{Name: "id", Type: admin.TypeInteger, ReadOnly: true}, {Name: "name", Type: admin.TypeString}},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	rec := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/n-parents/%d", parent.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("set-null delete status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var reloaded NChild
	if err := app.DB().First(&reloaded, child.ID).Error; err != nil {
		t.Fatalf("reload child: %v", err)
	}
	if reloaded.ParentID != nil {
		t.Fatalf("SET NULL did not clear the child FK: %v", *reloaded.ParentID)
	}
}

// TestResourceDeleteSelfReferentialRespectsLiveChildren covers #220's self-
// referential repro (Engine.ParentEngineID): a parent with a live child is
// blocked by the database RESTRICT, but a row referencing only its (soon-gone)
// parent deletes fine.
func TestResourceDeleteSelfReferentialRespectsLiveChildren(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Engine struct {
		gorm.Model
		Name           string  `json:"name"`
		ParentEngineID *uint   `json:"parent_engine_id"`
		ParentEngine   *Engine `gorm:"foreignKey:ParentEngineID" json:"-"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Engine{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	parent := Engine{Name: "tower"}
	if err := app.DB().Create(&parent).Error; err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child := Engine{Name: "child", ParentEngineID: &parent.ID}
	if err := app.DB().Create(&child).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := admin.Register(app, Engine{}, admin.Options{
		Slug: "engines",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "name", Type: admin.TypeString},
			{Name: "parent_engine_id", Type: admin.TypeInteger},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	// The parent is referenced by the child: blocked.
	rec := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/engines/%d", parent.ID), "")
	assertError(t, rec, http.StatusConflict, "conflict")

	// The child references only the parent (and nothing references the child),
	// so deleting the child succeeds despite the self-referential FK.
	delChild := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/engines/%d", child.ID), "")
	if delChild.Code != http.StatusOK {
		t.Fatalf("delete child status = %d; body: %s", delChild.Code, delChild.Body.String())
	}
	delParent := doRequest(app, jar, http.MethodDelete, fmt.Sprintf("/api/v1/admin/resources/engines/%d", parent.ID), "")
	if delParent.Code != http.StatusOK {
		t.Fatalf("delete parent after child removed status = %d; body: %s", delParent.Code, delParent.Body.String())
	}
}

func TestJWTModeDoesNotMountAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newJWTApp(t)
	rec := doRequest(app, nil, http.MethodGet, "/api/v1/admin/meta", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("JWT admin meta status = %d, want 404; body: %s", rec.Code, rec.Body.String())
	}
	spec := doRequest(app, nil, http.MethodGet, "/openapi.json", "")
	if spec.Code != http.StatusOK {
		t.Fatalf("openapi status = %d", spec.Code)
	}
	if strings.Contains(spec.Body.String(), "/api/v1/admin/meta") {
		t.Fatal("JWT OpenAPI includes admin routes")
	}
}

func TestHandlersDoNotImportReflect(t *testing.T) {
	t.Parallel()
	// Request handlers must not walk arbitrary Go types. Registration-time
	// reflect lives in fields.go (and register.go constructors).
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(thisFile)
	forbidden := []string{
		"mount.go",
		"meta.go",
		"resources.go",
		"convert.go",
		"options.go",
		"errors.go",
		"registry.go",
	}
	fset := token.NewFileSet()
	for _, name := range forbidden {
		path := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, spec := range file.Imports {
			if spec.Path != nil && spec.Path.Value == `"reflect"` {
				t.Errorf("%s imports reflect; request-time / handler files must not", name)
			}
		}
	}
}

func asInt(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case int:
		return int64(n)
	case int64:
		return n
	case uint:
		if n > math.MaxInt64 {
			return math.MaxInt64
		}
		return int64(n)
	default:
		return 0
	}
}

func assertStoredWidget(t *testing.T, app *framework.App, id any, want Widget) {
	t.Helper()
	var stored Widget
	if err := app.DB().First(&stored, asInt(id)).Error; err != nil {
		t.Fatalf("reload widget: %v", err)
	}
	if stored.Name != want.Name || stored.SKU != want.SKU || stored.Price != want.Price || stored.Note != want.Note {
		t.Fatalf("stored widget = {name:%q sku:%q price:%d note:%q}, want {name:%q sku:%q price:%d note:%q}",
			stored.Name, stored.SKU, stored.Price, stored.Note,
			want.Name, want.SKU, want.Price, want.Note)
	}
}

func assertCreatedAtPresent(t *testing.T, row map[string]any) {
	t.Helper()
	v, ok := row["created_at"]
	if !ok || v == nil {
		t.Fatalf("row missing created_at: %#v", row)
	}
	s := fmt.Sprint(v)
	if s == "" || strings.HasPrefix(s, "0001-01-01") {
		t.Fatalf("created_at is empty/zero: %#v", v)
	}
}

type duplicateCode struct {
	ID         uint    `gorm:"primaryKey" json:"id"`
	Name       string  `json:"name"`
	UniqueCode *string `gorm:"not null" json:"unique_code"`
}

// TestResourceCreateNotNullOnUniqueNamedColumn: the first row of an empty
// table, missing a NOT NULL column named unique_code, is a 422 "missing a
// required value", not a 409 conflict with a row that does not exist
// (issue #456).
func TestResourceCreateNotNullOnUniqueNamedColumn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&duplicateCode{}); err != nil {
		t.Fatalf("AutoMigrate(duplicateCode): %v", err)
	}
	if err := admin.Register(app, duplicateCode{}, admin.Options{Slug: "duplicate-codes", Fields: []admin.Field{
		{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
		{Name: "name", Type: admin.TypeString},
		{Name: "unique_code", Type: admin.TypeString},
	}}); err != nil {
		t.Fatalf("admin.Register: %v", err)
	}
	jar := loginSuperuser(t, app)
	rec := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/duplicate-codes", `{"name":"first row ever"}`)
	assertError(t, rec, http.StatusUnprocessableEntity, contract.CodeValidationError)
}

type checkBooking struct {
	ID      uint  `gorm:"primaryKey" json:"id"`
	StartAt int64 `json:"start_at"`
	EndAt   int64 `gorm:"check:chk_booking_order,end_at > start_at" json:"end_at"`
}

func TestResourceCheckConstraintReturnsValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&checkBooking{}); err != nil {
		t.Fatalf("AutoMigrate(checkBooking): %v", err)
	}
	assertCheckConstraintAdmin(t, app)
}

func assertCheckConstraintAdmin(t *testing.T, app *framework.App) {
	t.Helper()
	if err := admin.Register(app, checkBooking{}, admin.Options{Slug: "check-bookings", Fields: []admin.Field{
		{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
		{Name: "start_at", Type: admin.TypeInteger, Required: true},
		{Name: "end_at", Type: admin.TypeInteger, Required: true},
	}}); err != nil {
		t.Fatalf("admin.Register: %v", err)
	}
	jar := loginSuperuser(t, app)

	badCreate := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/check-bookings", `{"start_at":10,"end_at":5}`)
	assertError(t, badCreate, http.StatusUnprocessableEntity, contract.CodeValidationError)

	okCreate := doRequest(app, jar, http.MethodPost, "/api/v1/admin/resources/check-bookings", `{"start_at":10,"end_at":20}`)
	if okCreate.Code != http.StatusOK {
		t.Fatalf("create valid booking status = %d; body: %s", okCreate.Code, okCreate.Body.String())
	}
	var created rowEnvelope
	if err := json.Unmarshal(okCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	id := fmt.Sprint(asInt(created.Data["id"]))

	badPatch := doRequest(app, jar, http.MethodPatch, "/api/v1/admin/resources/check-bookings/"+id, `{"end_at":5}`)
	assertError(t, badPatch, http.StatusUnprocessableEntity, contract.CodeValidationError)
}
