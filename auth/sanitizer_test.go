package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/framework"
)

// TestSanitizerKeepsPasswords: with the input sanitizer on, a password with
// markup in it is checked and stored as the user typed it (#721).
func TestSanitizerKeepsPasswords(t *testing.T) {
	db := openSQLite(t)
	if err := auth.Migrate(db.DB); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultFor(config.EnvironmentTest)
	cfg.HTTP.Addr = "127.0.0.1:0"
	cfg.Auth.JWTSecret = testJWTSecret
	cfg.Auth.BcryptCost = bcrypt.MinCost
	cfg.Auth.AccessTokenTTL = time.Minute
	cfg.Security.SanitizeInput = true
	app, err := framework.New(framework.WithConfig(cfg), framework.WithDatabase(db), framework.WithLogger(zap.NewNop()))
	if err != nil {
		t.Fatal(err)
	}
	const email, before, after = "ada@example.com", "<b>bold</b>-horse-1", "<i>it</i>-horse-2"
	registerUser(t, app, email, before)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password/change", strings.NewReader(`{"current_password":"`+before+`","new_password":"`+after+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+loginUser(t, app, email, before).AccessToken)
	app.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	loginUser(t, app, email, after)
	if rec := postJSON(t, app, "/api/v1/auth/login", `{"email":"`+email+`","password":"it-horse-2"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("login with the stripped password = %d, want 401", rec.Code)
	}

	// A password field with a new name has to be exempt too.
	exempt := map[string]bool{"password": true, "current_password": true, "new_password": true}
	for name, schema := range app.API().OpenAPI().Components.Schemas.Map() {
		for property := range schema.Properties {
			if strings.Contains(property, "password") && !exempt[property] {
				t.Errorf("%s.%s: add it to xssPasswordField (framework/xss.go) if it holds a password, and here", name, property)
			}
		}
	}
}
