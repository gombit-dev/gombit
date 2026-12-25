package framework

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/contract"
)

// headTestClient sends requests to app through a real net/http server, which is
// what leaves out the body of a HEAD response.
func headTestClient(t *testing.T, app *App) func(method, path string) (*http.Response, string) {
	t.Helper()
	srv := httptest.NewServer(app.Router())
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return func(method, path string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		// The same IDs on every request, so whole responses can be compared.
		req.Header.Set(RequestIDHeader, "req-head")
		req.Header.Set(TraceparentHeader, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("%s %s: read body: %v", method, path, err)
		}
		return res, string(body)
	}
}

// TestHeadAnswersAsGet is issue #502: HEAD on a path answers with the status and
// headers of a GET, and no body.
func TestHeadAnswersAsGet(t *testing.T) {
	app := newTestApp(t)
	prefix := app.Config().API.Prefix
	huma.Register(app.API(), huma.Operation{
		OperationID: "get-engine-head",
		Method:      http.MethodGet,
		Path:        prefix + "/engines/{id}",
	}, func(_ context.Context, input *struct {
		ID int `path:"id" minimum:"1"`
	}) (*struct {
		ETag string `header:"ETag"`
		Body contract.Data[int]
	}, error) {
		out := &struct {
			ETag string `header:"ETag"`
			Body contract.Data[int]
		}{ETag: `"v1"`}
		out.Body.Data = input.ID
		return out, nil
	})
	app.Router().POST("/hooks", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	app.Router().GET("/silent", func(*gin.Context) {})
	app.Router().GET("/raw", func(c *gin.Context) { _, _ = c.Writer.WriteString("raw") })
	app.Router().GET("/panics", func(*gin.Context) { panic("boom") })
	do := headTestClient(t, app)

	for path, want := range map[string]int{
		"/livez":              http.StatusOK,
		"/readyz":             http.StatusOK,
		"/openapi.json":       http.StatusOK,
		prefix + "/engines/7": http.StatusOK,
		prefix + "/engines/0": http.StatusUnprocessableEntity,
		"/silent":             http.StatusOK,
		"/raw":                http.StatusOK,
		"/panics":             http.StatusInternalServerError,
		"/livez/":             http.StatusMovedPermanently,
		"/nope":               http.StatusNotFound,
		prefix + "/nope?q=1":  http.StatusNotFound,
		"/hooks":              http.StatusMethodNotAllowed,
	} {
		get, _ := do(http.MethodGet, path)
		head, body := do(http.MethodHead, path)
		if get.StatusCode != want || head.StatusCode != want {
			t.Errorf("%s: GET = %d, HEAD = %d, want %d", path, get.StatusCode, head.StatusCode, want)
		}
		if body != "" {
			t.Errorf("HEAD %s has a body: %q", path, body)
		}
		get.Header.Del("Date")
		head.Header.Del("Date")
		if get.Header.Get("Content-Length") == "0" {
			// net/http leaves this one out of a HEAD response, because it cannot
			// know that the GET would have no body. RFC 9110 §9.3.2 allows that.
			get.Header.Del("Content-Length")
		}
		if !reflect.DeepEqual(get.Header, head.Header) {
			t.Errorf("%s: headers differ\n GET %v\nHEAD %v", path, get.Header, head.Header)
		}
	}

	// The body of /metrics changes with every request, and its length with it.
	if res, body := do(http.MethodHead, "/metrics"); res.StatusCode != http.StatusOK || body != "" ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("HEAD /metrics = %d %v %q, want 200 text/plain and no body", res.StatusCode, res.Header, body)
	}
}

// TestHeadRunsTheChainOnce checks that the second pass through the router is
// not visible: each middleware runs once, a route group's included, all of them
// see the method the client sent, and the metrics count one HEAD request.
func TestHeadRunsTheChainOnce(t *testing.T) {
	app := newTestApp(t)
	var calls []string
	record := func(name string) gin.HandlerFunc {
		return func(c *gin.Context) {
			calls = append(calls, name+" "+c.Request.Method+" "+c.FullPath()+" "+c.Param("id"))
		}
	}
	app.Router().Use(record("global"))
	group := app.Router().Group("/things", record("group"), func(c *gin.Context) {
		if c.GetHeader(RequestIDHeader) != "req-head" || c.Query("deny") != "" {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	})
	group.GET("/:id", record("handler"))
	do := headTestClient(t, app)

	if res, _ := do(http.MethodHead, "/things/7"); res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	want := []string{"global HEAD /things/:id 7", "group HEAD /things/:id 7", "handler HEAD /things/:id 7"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}

	calls = nil
	if res, _ := do(http.MethodHead, "/things/7?deny=1"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want the group middleware's 401", res.StatusCode)
	}
	if !reflect.DeepEqual(calls, want[:2]) {
		t.Fatalf("calls = %q, want %q", calls, want[:2])
	}

	_, metrics := do(http.MethodGet, "/metrics")
	for _, line := range []string{
		`method="HEAD",route="/things/:id",status="200"} 1`,
		`method="HEAD",route="/things/:id",status="401"} 1`,
	} {
		if !strings.Contains(metrics, line) {
			t.Errorf("metrics have no %s:\n%s", line, metrics)
		}
	}
	if strings.Contains(metrics, `status="405"`) || strings.Contains(metrics, "unmatched") {
		t.Errorf("metrics counted the first pass:\n%s", metrics)
	}
}

// TestHeadRouteWins checks that an app can still answer HEAD on its own.
func TestHeadRouteWins(t *testing.T) {
	app := newTestApp(t)
	app.Router().GET("/export", func(c *gin.Context) { t.Error("HEAD ran the GET handler") })
	app.Router().HEAD("/export", func(c *gin.Context) { c.Status(http.StatusAccepted) })
	if res, _ := headTestClient(t, app)(http.MethodHead, "/export"); res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want the HEAD route's 202", res.StatusCode)
	}
}

// TestHeadQueryIsSanitized checks that the opt-in sanitizer cleans the query of
// a HEAD, which runs the same handler as the GET.
func TestHeadQueryIsSanitized(t *testing.T) {
	cfg := config.Default()
	cfg.Environment = config.EnvironmentTest
	cfg.Security.SanitizeInput = true
	app := newTestApp(t, WithConfig(cfg))
	var got string
	app.Router().GET("/search", func(c *gin.Context) { got = c.Query("q") })
	headTestClient(t, app)(http.MethodHead, "/search?q=%3Cb%3Ehi%3C%2Fb%3E")
	if got != "hi" {
		t.Fatalf("q = %q, want it sanitized to %q", got, "hi")
	}
}

func TestAllowHead(t *testing.T) {
	for allow, want := range map[string]string{
		"GET":             "GET, HEAD",
		"GET, POST":       "GET, HEAD, POST",
		"POST, GET":       "POST, GET, HEAD",
		"GET, HEAD, POST": "GET, HEAD, POST",
		"POST, DELETE":    "POST, DELETE",
		"":                "",
	} {
		if got := allowHead(allow); got != want {
			t.Errorf("allowHead(%q) = %q, want %q", allow, got, want)
		}
	}
}

// TestMethodNotAllowedListsHead checks the Allow header of a real 405.
func TestMethodNotAllowedListsHead(t *testing.T) {
	res, _ := headTestClient(t, newTestApp(t))(http.MethodDelete, "/livez")
	if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("DELETE /livez = %d, Allow %q; want 405, %q", res.StatusCode, res.Header.Get("Allow"), "GET, HEAD")
	}
}
