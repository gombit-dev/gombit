package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/auth/authtest"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/contract"
	"github.com/gombit-dev/gombit/framework"
)

const bearerChallenge = `Bearer realm="api"` // #nosec G101 -- a challenge, not a credential

// TestHandler401CarriesTheChallenge: behind the Bearer gate a 401 has one
// WWW-Authenticate, the Bearer challenge, also when the handler returns it
// (#720): in the framework's routes and in the app's own ones, which may send
// another. Other statuses have none, and neither has a cookie-mode 401.
func TestHandler401CarriesTheChallenge(t *testing.T) {
	db := openSQLite(t)
	if err := auth.Migrate(db.DB); err != nil {
		t.Fatal(err)
	}
	const own = `DPoP algs="ES256"`
	results := map[string]error{
		"unauthorized": contract.Authentication("session has ended"),
		"own":          huma.ErrorWithHeaders(contract.Authentication("session has ended"), http.Header{"Www-Authenticate": {own}}),
		"forbidden":    contract.Authorization("no"),
		"ok":           nil,
	}
	for _, mode := range []struct {
		name string
		app  *framework.App
		gate func(*auth.Service) func(huma.Context, func(huma.Context))
		send func(*http.Request, string)
		want map[string][]string
	}{
		{"bearer", newAuthAppWithDB(t, db), (*auth.Service).RequireBearer,
			func(req *http.Request, access string) { req.Header.Set("Authorization", "Bearer "+access) },
			map[string][]string{"unauthorized": {bearerChallenge}, "own": {own}, "password": {bearerChallenge}}},
		{"cookie", newCookieAuthAppWithDB(t, db), (*auth.Service).RequireCookieSession,
			func(req *http.Request, access string) {
				req.AddCookie(&http.Cookie{Name: auth.AccessCookieName, Value: access}) //nolint:gosec // G124: request Cookie header only carries name/value.
			},
			map[string][]string{"own": {own}}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			e := newSessionsEnv(t, db, fmt.Sprintf("challenge-%s-%d", mode.name, time.Now().UnixNano()), time.Minute, time.Hour)
			user, pairs := e.user(t, "challenge", 1)
			for name, err := range results {
				huma.Register(mode.app.API(), huma.Operation{
					OperationID: "challenge-" + name, Method: http.MethodGet, Path: "/challenge/" + name,
					Middlewares: huma.Middlewares{mode.gate(e.svc), func(ctx huma.Context, next func(huma.Context)) {
						if humagin.Unwrap(ctx) == nil {
							t.Error("humagin.Unwrap finds no Gin context behind the gate")
						}
						next(ctx)
					}},
				}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
					if u, ok := auth.UserFromContext(ctx); !ok || u.ID != user.ID {
						t.Errorf("UserFromContext = %d, %v", u.ID, ok)
					}
					return nil, err
				})
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/challenge/"+name, nil)
				mode.send(req, pairs[0].AccessToken)
				mode.app.Router().ServeHTTP(rec, req)
				if got := rec.Result().Header.Values("WWW-Authenticate"); !slices.Equal(got, mode.want[name]) {
					t.Errorf("%s: %d with WWW-Authenticate %q, want %q", name, rec.Code, got, mode.want[name])
				}
			}
		})
	}

	// A route of the framework, whose session ends while it runs.
	t.Run("password change", func(t *testing.T) {
		cfg := config.DefaultFor(config.EnvironmentTest)
		cfg.Auth.JWTSecret = testJWTSecret
		cfg.Auth.BcryptCost = bcrypt.MinCost
		app := gin.New()
		svc, err := auth.Mount(humagin.New(app, huma.DefaultConfig("x", "1.0.0")), db.DB, cfg, auth.WithMailer(&authtest.Mailer{}))
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		user, err := svc.Register(ctx, "challenge-change@example.com", testPassword)
		if err != nil {
			t.Fatal(err)
		}
		pair, err := svc.IssueTokens(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		auth.SetPasswordChangeVerifiedHook(svc, func() {
			if err := svc.RevokeAllSessions(ctx, user.ID); err != nil {
				t.Error(err)
			}
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password/change", strings.NewReader(`{"current_password":"`+testPassword+`","new_password":"another-horse"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		app.ServeHTTP(rec, req)
		assertError(t, rec, http.StatusUnauthorized, "authentication")
		if got := rec.Result().Header.Values("WWW-Authenticate"); !slices.Equal(got, []string{bearerChallenge}) {
			t.Errorf("WWW-Authenticate = %q, want %q", got, bearerChallenge)
		}
	})
}
