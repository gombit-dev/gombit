package framework

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/config"
)

const (
	aboutBody    = `<!doctype html><meta name="gombit-api-prefix" content="__GOMBIT_API_PREFIX__">about`
	notFoundBody = `<!doctype html>no such page`
)

func multiPageFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                {Data: []byte(embedIndexBody)},
		"404.html":                  {Data: []byte(notFoundBody)},
		"about/index.html":          {Data: []byte(aboutBody)},
		"guide/index.html":          {Data: []byte("<!doctype html>guide")},
		"guide/install/index.html":  {Data: []byte("<!doctype html>install")},
		"guide/install.md":          {Data: []byte("# Install\n")},
		"empty/logo.svg":            {Data: []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")},
		"assets/app-KkLO3uL1.js":    {Data: []byte("console.log('app')\n")},
		"assets/frame-aB3dE6gH.htm": {Data: []byte("<!doctype html>frame")},
		"assetsmanifest.json":       {Data: []byte("{}")},
	}
}

// eachFS runs fn over a seekable file system (go:embed's) and one whose files
// are not seekable, which serveEmbeddedFile serves by another path.
func eachFS(t *testing.T, fn func(t *testing.T, fsys fs.FS)) {
	t.Helper()
	for name, fsys := range map[string]fs.FS{"seekable": multiPageFS(), "non-seekable": nonSeekableFS{multiPageFS()}} {
		t.Run(name, func(t *testing.T) { fn(t, fsys) })
	}
}

func TestEmbeddedFrontendServesDirectoryIndex(t *testing.T) {
	eachFS(t, func(t *testing.T, fsys fs.FS) {
		cfg := config.Default()
		cfg.API.Prefix = "/svc/v2"
		app := newTestApp(t, WithConfig(cfg), WithEmbeddedFrontend(fsys))

		about := strings.ReplaceAll(aboutBody, apiPrefixPlaceholder, "/svc/v2")
		for path, want := range map[string]string{
			"/":                 embedIndexBody,
			"/about":            about,
			"/about/":           about,
			"/about/index.html": about,
			"/guide":            "<!doctype html>guide",
			"/guide/install":    "<!doctype html>install",
			"/guide/install.md": "# Install\n",
			"/empty":            embedIndexBody, // a directory without an index falls back
			"/client/route":     embedIndexBody,
		} {
			rec := serveEmbed(t, app, http.MethodGet, path, nil)
			if rec.Code != http.StatusOK || rec.Body.String() != want {
				t.Errorf("GET %s = %d %q, want 200 %q", path, rec.Code, rec.Body.String(), want)
			}
			head := serveEmbed(t, app, http.MethodHead, path, nil)
			if head.Code != http.StatusOK || head.Body.Len() != 0 {
				t.Errorf("HEAD %s = %d with %d body bytes, want 200 with none", path, head.Code, head.Body.Len())
			}
		}
		rec := serveEmbed(t, app, http.MethodGet, "/about", nil)
		if got := rec.Header().Get("Content-Security-Policy"); got != spaContentSecurityPolicy {
			t.Errorf("GET /about CSP = %q, want the browser policy", got)
		}
	})
}

func TestSPAFallbackLimitsIndexToItsPaths(t *testing.T) {
	eachFS(t, func(t *testing.T, fsys fs.FS) {
		app := newTestApp(t, WithEmbeddedFrontend(fsys), WithSPAFallback("/login", "/app/"))

		for _, path := range []string{"/", "/login", "/app", "/app/users/7"} {
			rec := serveEmbed(t, app, http.MethodGet, path, nil)
			if rec.Code != http.StatusOK || rec.Body.String() != embedIndexBody {
				t.Errorf("GET %s = %d %q, want 200 and index.html", path, rec.Code, rec.Body.String())
			}
		}
		for _, path := range []string{"/apple", "/nope", "/guide/nope", "/assets/gone.js", "/empty"} {
			rec := serveEmbed(t, app, http.MethodGet, path, nil)
			if rec.Code != http.StatusNotFound || rec.Body.String() != notFoundBody {
				t.Errorf("GET %s = %d %q, want 404 and 404.html", path, rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != spaContentSecurityPolicy {
				t.Errorf("GET %s CSP = %q, want the browser policy", path, got)
			}
			head := serveEmbed(t, app, http.MethodHead, path, nil)
			if head.Code != http.StatusNotFound || head.Body.Len() != 0 {
				t.Errorf("HEAD %s = %d with %d body bytes, want 404 with none", path, head.Code, head.Body.Len())
			}
		}
		if rec := serveEmbed(t, app, http.MethodGet, "/guide/install", nil); rec.Code != http.StatusOK {
			t.Errorf("GET /guide/install = %d, want 200: a page needs no fallback", rec.Code)
		}
		// API paths keep the JSON envelope whatever the build has.
		if rec := serveEmbed(t, app, http.MethodGet, "/api/v1/nope", nil); rec.Code != http.StatusNotFound ||
			!strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("GET /api/v1/nope = %d %q, want the 404 envelope", rec.Code, rec.Body.String())
		}
	})
}

func TestSPAFallbackWithoutPathsOrNotFoundPage(t *testing.T) {
	app := newTestApp(t, WithEmbeddedFrontend(spaFixtureFS()), WithSPAFallback())

	if rec := serveEmbed(t, app, http.MethodGet, "/", nil); rec.Code != http.StatusOK {
		t.Errorf("GET / = %d, want 200", rec.Code)
	}
	rec := serveEmbed(t, app, http.MethodGet, "/login", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("GET /login = %d %q, want the 404 envelope", rec.Code, rec.Body.String())
	}
}

func TestFrontendPathOptionsRejectRelativePaths(t *testing.T) {
	for name, option := range map[string]Option{
		"SPA fallback":     WithSPAFallback("app"),
		"immutable assets": WithImmutableAssets(""),
	} {
		if _, err := New(WithConfig(config.Default()), option); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s with a relative path: err = %v, want it refused", name, err)
		}
	}
}

func TestImmutableAssetsCacheControl(t *testing.T) {
	eachFS(t, func(t *testing.T, fsys fs.FS) {
		app := newTestApp(t, WithEmbeddedFrontend(fsys), WithImmutableAssets("/assets"))
		for path, want := range map[string]string{
			"/assets/app-KkLO3uL1.js":    immutableCacheControl,
			"/assets/frame-aB3dE6gH.htm": "", // HTML
			"/assets/gone-00000000.js":   "", // index.html, by the fallback
			"/assetsmanifest.json":       "",
			"/empty/logo.svg":            "",
			"/":                          "",
		} {
			rec := serveEmbed(t, app, http.MethodGet, path, nil)
			if got := rec.Header().Get("Cache-Control"); got != want {
				t.Errorf("GET %s Cache-Control = %q, want %q", path, got, want)
			}
		}
	})
	app := newTestApp(t, WithEmbeddedFrontend(multiPageFS()))
	if got := serveEmbed(t, app, http.MethodGet, "/assets/app-KkLO3uL1.js", nil).Header().Get("Cache-Control"); got != "" {
		t.Errorf("Cache-Control without WithImmutableAssets = %q, want none", got)
	}
}

// A static file carries no CSRF cookie, so a CDN stores it; a page still does,
// and so does a cookie the app itself sets on the file.
func TestEmbeddedAssetsCarryNoCSRFCookie(t *testing.T) {
	eachFS(t, func(t *testing.T, fsys fs.FS) {
		gin.SetMode(gin.TestMode)
		router := gin.New()
		cfg := config.Default()
		cfg.Auth.JWTSecret = "0123456789abcdef0123456789abcdef"
		router.Use(auth.CSRFMiddleware(cfg))
		router.Use(func(c *gin.Context) {
			if c.Query("lang") != "" {
				c.Writer.Header().Add("Set-Cookie", "lang=en")
			}
		})
		mountEmbeddedFrontend(router, embeddedFrontend{fsys: fsys, spaFallback: []string{"/"}})
		mountAdminSPA(router, fsys, "/api/v1")

		for path, want := range map[string][]string{
			"/":                               {auth.CSRFCookieName},
			"/about":                          {auth.CSRFCookieName},
			"/client/route":                   {auth.CSRFCookieName},
			"/assets/app-KkLO3uL1.js":         nil,
			"/empty/logo.svg":                 nil,
			"/assets/app-KkLO3uL1.js?lang=en": {"lang"},
			"/admin":                          {auth.CSRFCookieName},
			"/admin/products":                 {auth.CSRFCookieName},
			"/admin/assets/app-KkLO3uL1.js":   nil,
		} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			var got []string
			for _, cookie := range rec.Result().Cookies() {
				got = append(got, cookie.Name)
			}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("GET %s sets cookies %v, want %v", path, got, want)
			}
		}
	})
}
