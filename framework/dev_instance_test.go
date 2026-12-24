package framework

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/internal/devinstance"
)

func TestOpenAPIDocumentNamesTheDevInstance(t *testing.T) {
	for _, tc := range []struct {
		name, env, path, want string
	}{
		{"started by gombit dev", "abc123", "/openapi.json", "abc123"},
		{"another path", "abc123", "/livez", ""},
		{"started any other way", "", "/openapi.json", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(devinstance.Env, tc.env)
			app, err := New(WithConfig(config.Default()))
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			rec := httptest.NewRecorder()
			app.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", tc.path, rec.Code)
			}
			if got := rec.Header().Get(devinstance.Header); got != tc.want {
				t.Fatalf("%s = %q, want %q", devinstance.Header, got, tc.want)
			}
		})
	}
}
