package admin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/admin"
)

// TestResourceOptimisticLocking covers #224: a model with an integer "version"
// column gets optimistic-locking on the admin update path. A PATCH guarded on a
// stale version is rejected with 409 instead of silently last-write-wins, and a
// PATCH on the current version succeeds and bumps the version.
func TestResourceOptimisticLocking(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Account struct {
		ID      uint `gorm:"primaryKey" json:"id"`
		Balance int  `json:"balance"`
		Version int  `json:"version"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Account{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Account{}, admin.Options{
		Slug: "accounts",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "balance", Type: admin.TypeInteger},
			{Name: "version", Type: admin.TypeInteger, ReadOnly: true},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	acct := Account{Balance: 100, Version: 1}
	if err := app.DB().Create(&acct).Error; err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	jar := loginSuperuser(t, app)
	path := fmt.Sprintf("/api/v1/admin/resources/accounts/%d", acct.ID)

	// First writer, based on version 1, wins and bumps to 2.
	first := doRequest(app, jar, http.MethodPatch, path, `{"balance":110,"version":1}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first patch status = %d; body: %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if got := asInt(firstBody.Data["version"]); got != 2 {
		t.Fatalf("version after first patch = %d, want 2", got)
	}

	// Second writer still based on the stale version 1 must lose with 409.
	stale := doRequest(app, jar, http.MethodPatch, path, `{"balance":120,"version":1}`)
	assertError(t, stale, http.StatusConflict, "conflict")

	// The stale write must not have applied.
	var stored Account
	if err := app.DB().First(&stored, acct.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.Balance != 110 || stored.Version != 2 {
		t.Fatalf("stored = %+v, want balance 110 version 2 (stale write must not win)", stored)
	}

	// A writer on the current version 2 succeeds again.
	ok := doRequest(app, jar, http.MethodPatch, path, `{"balance":130,"version":2}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("current-version patch status = %d; body: %s", ok.Code, ok.Body.String())
	}
	if err := app.DB().First(&stored, acct.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.Balance != 130 || stored.Version != 3 {
		t.Fatalf("stored = %+v, want balance 130 version 3", stored)
	}
}

// TestResourceOptimisticLockingWithoutClientVersion verifies the loaded-version
// guard: even when the PATCH omits "version", the update still bumps the column
// so a genuinely concurrent writer would be rejected. Here we assert the happy
// path (no client version supplied) still increments.
func TestResourceOptimisticLockingWithoutClientVersion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Ledger struct {
		ID      uint `gorm:"primaryKey" json:"id"`
		Total   int  `json:"total"`
		Version int  `json:"version"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Ledger{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Ledger{}, admin.Options{
		Slug: "ledgers",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "total", Type: admin.TypeInteger},
			{Name: "version", Type: admin.TypeInteger, ReadOnly: true},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	row := Ledger{Total: 5, Version: 7}
	if err := app.DB().Create(&row).Error; err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	jar := loginSuperuser(t, app)
	path := fmt.Sprintf("/api/v1/admin/resources/ledgers/%d", row.ID)

	resp := doRequest(app, jar, http.MethodPatch, path, `{"total":9}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("patch status = %d; body: %s", resp.Code, resp.Body.String())
	}
	var stored Ledger
	if err := app.DB().First(&stored, row.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.Total != 9 || stored.Version != 8 {
		t.Fatalf("stored = %+v, want total 9 version 8 (loaded-version guard bumps)", stored)
	}
}

// TestResourceOptimisticLockingVersionNotInFields covers #696: a model with a
// "version" column keeps optimistic locking even when Options.Fields does not
// list it — the natural choice, since operators should not edit it. The meta
// still advertises the guard, so the row has to carry the loaded version
// (docs/admin.md: an edit sends it "as loaded"), otherwise the SPA's edit body
// is version-less, the server guards on the version it just loaded inside the
// PATCH, and a stale edit overwrites a concurrent one with 200 instead of 409.
func TestResourceOptimisticLockingVersionNotInFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type Wallet struct {
		ID      uint `gorm:"primaryKey" json:"id"`
		Balance int  `json:"balance"`
		Version int  `json:"version"`
	}
	app := newCookieApp(t)
	if err := app.DB().AutoMigrate(&Wallet{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	if err := admin.Register(app, Wallet{}, admin.Options{
		Slug: "wallets",
		Fields: []admin.Field{
			{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
			{Name: "balance", Type: admin.TypeInteger},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	wallet := Wallet{Balance: 100, Version: 1}
	if err := app.DB().Create(&wallet).Error; err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	jar := loginSuperuser(t, app)
	prefix := apiPrefix(app)

	// The guard is advertised, so the client is told to send the version.
	meta := doRequest(app, jar, http.MethodGet, fmt.Sprintf("%s/admin/meta/wallets", prefix), "")
	if meta.Code != http.StatusOK {
		t.Fatalf("meta status = %d; body: %s", meta.Code, meta.Body.String())
	}
	var metaEnv struct {
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(meta.Body.Bytes(), &metaEnv); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if metaEnv.Data.Version != "version" {
		t.Fatalf("meta version = %q, want %q", metaEnv.Data.Version, "version")
	}

	// The detail row carries the loaded version even though Fields omits it.
	detailPath := fmt.Sprintf("%s/admin/resources/wallets/%d", prefix, wallet.ID)
	detail := doRequest(app, jar, http.MethodGet, detailPath, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d; body: %s", detail.Code, detail.Body.String())
	}
	var detailEnv struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &detailEnv); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if got := asInt(detailEnv.Data["version"]); got != 1 {
		t.Fatalf("detail version = %v, want 1; the row must carry the loaded version so the edit body does. body: %s",
			detailEnv.Data["version"], detail.Body.String())
	}
	// The SPA keeps this value beside the field values and sends it back; the
	// Go side cannot exercise rowToFormValues, so build the bodies from the
	// loaded row rather than a literal, and check every row that carries it.
	loadedVersion := detailEnv.Data["version"]

	// B saves on version 1 and bumps to 2; A's form holds version 1 from before
	// that save and must lose with 409 rather than overwrite B.
	saveBody, err := json.Marshal(map[string]any{"balance": 120, "version": loadedVersion})
	if err != nil {
		t.Fatalf("marshal save body: %v", err)
	}
	saved := doRequest(app, jar, http.MethodPatch, detailPath, string(saveBody))
	if saved.Code != http.StatusOK {
		t.Fatalf("B patch status = %d; body: %s", saved.Code, saved.Body.String())
	}
	var savedEnv rowEnvelope
	if err := json.Unmarshal(saved.Body.Bytes(), &savedEnv); err != nil {
		t.Fatalf("decode patch response: %v", err)
	}
	if got := asInt(savedEnv.Data["version"]); got != 2 {
		t.Fatalf("patch response version = %v, want 2; body: %s", savedEnv.Data["version"], saved.Body.String())
	}

	list := doRequest(app, jar, http.MethodGet, fmt.Sprintf("%s/admin/resources/wallets", prefix), "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d; body: %s", list.Code, list.Body.String())
	}
	var listEnv listEnvelope
	if err := json.Unmarshal(list.Body.Bytes(), &listEnv); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listEnv.Data) != 1 {
		t.Fatalf("list rows = %d, want 1; body: %s", len(listEnv.Data), list.Body.String())
	}
	if got := asInt(listEnv.Data[0]["version"]); got != 2 {
		t.Fatalf("list row version = %v, want 2; body: %s", listEnv.Data[0]["version"], list.Body.String())
	}

	staleBody, err := json.Marshal(map[string]any{"balance": 110, "version": loadedVersion})
	if err != nil {
		t.Fatalf("marshal stale body: %v", err)
	}
	stale := doRequest(app, jar, http.MethodPatch, detailPath, string(staleBody))
	assertError(t, stale, http.StatusConflict, "conflict")

	var stored Wallet
	if err := app.DB().First(&stored, wallet.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.Balance != 120 || stored.Version != 2 {
		t.Fatalf("stored = %+v, want balance 120 version 2 (the stale edit must not win)", stored)
	}
}

// TestResourceVersionWireName pins the two edges of the rule in registry.toRow:
// the lock version is always on the row, whatever Fields says (a WriteOnly
// field included), while a version column hidden from JSON has no wire name and
// is left off rather than emitted under a literal "-" key (#696).
func TestResourceVersionWireName(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("write-only field still rides on the row", func(t *testing.T) {
		type Wallet struct {
			ID      uint `gorm:"primaryKey" json:"id"`
			Balance int  `json:"balance"`
			Version int  `json:"version"`
		}
		app := newCookieApp(t)
		if err := app.DB().AutoMigrate(&Wallet{}); err != nil {
			t.Fatalf("AutoMigrate: %v", err)
		}
		if err := admin.Register(app, Wallet{}, admin.Options{
			Slug: "wallets",
			Fields: []admin.Field{
				{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
				{Name: "balance", Type: admin.TypeInteger},
				{Name: "version", Type: admin.TypeInteger, WriteOnly: true},
			},
		}); err != nil {
			t.Fatalf("Register: %v", err)
		}
		wallet := Wallet{Balance: 100, Version: 1}
		if err := app.DB().Create(&wallet).Error; err != nil {
			t.Fatalf("create fixture: %v", err)
		}
		jar := loginSuperuser(t, app)
		prefix := apiPrefix(app)

		meta := doRequest(app, jar, http.MethodGet, fmt.Sprintf("%s/admin/meta/wallets", prefix), "")
		var metaEnv struct {
			Data struct {
				Version string `json:"version"`
			} `json:"data"`
		}
		if err := json.Unmarshal(meta.Body.Bytes(), &metaEnv); err != nil {
			t.Fatalf("decode meta: %v", err)
		}
		if metaEnv.Data.Version != "version" {
			t.Fatalf("meta version = %q, want %q", metaEnv.Data.Version, "version")
		}

		detail := doRequest(app, jar, http.MethodGet, fmt.Sprintf("%s/admin/resources/wallets/%d", prefix, wallet.ID), "")
		var rowEnv rowEnvelope
		if err := json.Unmarshal(detail.Body.Bytes(), &rowEnv); err != nil {
			t.Fatalf("decode detail: %v", err)
		}
		if got := asInt(rowEnv.Data["version"]); got != 1 {
			t.Fatalf("detail version = %v, want 1 (a WriteOnly field does not hide the lock token); body: %s",
				rowEnv.Data["version"], detail.Body.String())
		}
	})

	t.Run("json dash has no wire name", func(t *testing.T) {
		type Wallet struct {
			ID      uint `gorm:"primaryKey" json:"id"`
			Balance int  `json:"balance"`
			Version int  `json:"-"`
		}
		app := newCookieApp(t)
		if err := app.DB().AutoMigrate(&Wallet{}); err != nil {
			t.Fatalf("AutoMigrate: %v", err)
		}
		if err := admin.Register(app, Wallet{}, admin.Options{
			Slug: "wallets",
			Fields: []admin.Field{
				{Name: "id", Type: admin.TypeInteger, ReadOnly: true},
				{Name: "balance", Type: admin.TypeInteger},
			},
		}); err != nil {
			t.Fatalf("Register: %v", err)
		}
		wallet := Wallet{Balance: 100, Version: 1}
		if err := app.DB().Create(&wallet).Error; err != nil {
			t.Fatalf("create fixture: %v", err)
		}
		jar := loginSuperuser(t, app)
		prefix := apiPrefix(app)

		meta := doRequest(app, jar, http.MethodGet, fmt.Sprintf("%s/admin/meta/wallets", prefix), "")
		var metaEnv struct {
			Data struct {
				Version string `json:"version"`
			} `json:"data"`
		}
		if err := json.Unmarshal(meta.Body.Bytes(), &metaEnv); err != nil {
			t.Fatalf("decode meta: %v", err)
		}
		if metaEnv.Data.Version != "" {
			t.Fatalf("meta version = %q, want none for a json:\"-\" column", metaEnv.Data.Version)
		}

		detail := doRequest(app, jar, http.MethodGet, fmt.Sprintf("%s/admin/resources/wallets/%d", prefix, wallet.ID), "")
		var rowEnv rowEnvelope
		if err := json.Unmarshal(detail.Body.Bytes(), &rowEnv); err != nil {
			t.Fatalf("decode detail: %v", err)
		}
		if _, ok := rowEnv.Data["-"]; ok {
			t.Fatalf("detail carries a literal %q key; body: %s", "-", detail.Body.String())
		}
		if _, ok := rowEnv.Data["version"]; ok {
			t.Fatalf("detail carries a version key for a json:\"-\" column; body: %s", detail.Body.String())
		}
	})
}
