package framework

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gombit-dev/gombit/contract"
)

func TestStripHTML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		// Baseline: tags stripped, closed dangerous elements discarded.
		{name: "plain", in: "hello", want: "hello"},
		{name: "script discarded", in: `<script>alert(1)</script>hi`, want: "hi"},
		{name: "bold stripped", in: `<b>hi</b>`, want: "hi"},
		{name: "img stripped", in: `x<img src=x onerror=alert(0)>y`, want: "xy"},
		{name: "nested markup", in: `<div><b>a</b><i>b</i></div>`, want: "ab"},
		{name: "empty closed skip element", in: `<script></script>`, want: ""},

		// #201: a dangerous element that never closes strips the tag but
		// keeps the text that follows, instead of truncating the value.
		{name: "unclosed script keeps trailing text", in: `<script src=x>alert(1)`, want: "alert(1)"},
		{name: "unclosed script keeps surrounding text", in: `hi<script>bye`, want: "hibye"},
		{name: "unclosed textarea after closed script", in: `<script>a</script>b<textarea>c`, want: "bc"},
		{name: "doubled unclosed skip of same tag", in: `<script><script>x`, want: "x"},
		{name: "doubly unclosed wrapper still recovers the innermost plain text", in: `<textarea><script>alert(1)`, want: "alert(1)"},
		{name: "self-closing skip tag does not enter skip mode", in: `<script/>after`, want: "after"},
		{name: "stray end tag closes the real open, extra one is a no-op", in: `<textarea>a</textarea></textarea>b`, want: "b"},

		// The recovered text is re-parsed, so a dangerous element that does
		// find its own close inside it still loses its content — an unclosed
		// ancestor is not a way to smuggle a closed one's body out.
		{name: "nested skip: inner closes, its content is still discarded", in: `<script><textarea>x</textarea>y`, want: "y"},
		{name: "nested skip, outer closes, all content discarded", in: `<script><textarea>x</textarea>y</script>z`, want: "z"},
		{name: "unclosed wrapper: inner script that does close is still fully discarded", in: `<textarea><script>alert(1)</script>`, want: ""},

		// ...and live markup in that recovered text is stripped, never
		// emitted. completeHTMLTag must not gate this path: it misses a ">"
		// inside a quoted attribute value, and an attribute with no leading
		// whitespace (`<script/src=x>`, which HTML5 reads as `<script src=x>`).
		// Every case here is markup that regexp rejects or truncates and the
		// tokenizer parses correctly.
		{name: "unclosed wrapper cannot smuggle a live img onerror tag", in: `<noscript>x<img src=x onerror=alert(1)>y`, want: "xy"},
		{name: "unclosed wrapper: quoted attribute containing > does not defeat the strip", in: `<noscript><img src=x onerror="if(1>0){alert(document.cookie)}">`, want: ""},
		{name: "unclosed wrapper: slash-separated start tag is still stripped", in: `<textarea><script/src=x>body`, want: "body"},
		{name: "unclosed wrapper: slash-separated non-skip tag is still stripped", in: `<script><img/src=x>y`, want: "y"},
		{name: "unclosed wrapper: slash-separated tag with an event handler is still stripped", in: `<noscript><img/src=x onerror=alert(1)>y`, want: "y"},
		{name: "unclosed wrapper: slash-separated tag with a quoted > is still stripped", in: `<textarea><img/src=x onerror="if(1>0){alert(1)}">z`, want: "z"},
		{name: "unclosed wrapper: closed slash-separated skip element discards its body", in: `<textarea><script/src=x>a</script>b`, want: "b"},

		// object/embed are ordinary elements, not raw text, so they really
		// can nest: each open skip element needs its own checkpoint into
		// skipBuf, which one shared depth counter cannot provide.
		{name: "nested object, inner closes, outer closes: all discarded", in: `<object><object>x</object>y</object>z`, want: "z"},
		{name: "nested object, inner closes, outer never closes: inner content still discarded", in: `<object><object>x</object>y`, want: "y"},

		// maxUnclosedSkipRecursion (4) bounds the re-tokenizing, which would
		// otherwise be quadratic in a chain this deep. Past the cap the tail
		// reverts to the pre-#201 discard.
		{name: "unclosed chain within the recursion budget still recovers text", in: `<script><script><script><script>x`, want: "x"},
		{name: "unclosed chain past the recursion budget falls back to discard", in: `<script><script><script><script><script><script>x`, want: ""},

		// #118: `"<" + letter` without a complete tag is left alone, or the
		// tokenizer would eat the rest of the string ("a<b" → "a").
		{name: "comparison a<b", in: "a<b", want: "a<b"},
		{name: "comparison a<b>c without real tag name", in: "a < b", want: "a < b"},
		{name: "less-than number", in: "score < 10", want: "score < 10"},
		{name: "greater-than only", in: "a>b", want: "a>b"},
		{name: "complete tag still stripped", in: "foo <bar> baz", want: "foo  baz"},
		// That protection covers the submitted string only. Text recovered
		// from a raw-text element is unparsed markup, not something the user
		// typed, so it is re-parsed in full: `"<" + letter` through the next
		// ">" is a tag there, which can swallow more than a stray bracket.
		{name: "comparison text inside raw text is not protected by the #118 gate", in: `<textarea>a<b`, want: "a"},
		{name: "code-like text inside raw text loses what parses as a tag", in: `<script>if (a<b && c>d) return`, want: "if (ad) return"},
		// Only `"<" + letter` opens a tag, so the common comparison shapes
		// still survive the re-parse intact.
		{name: "comparison before a number inside raw text survives", in: `<textarea>score <10`, want: "score <10"},
		{name: "spaced comparison inside raw text survives", in: `<textarea>price < 10`, want: "price < 10"},

		// #433: an earlier complete tag sends the whole string through the
		// tokenizer, which used to drop everything from a "<" that never
		// forms a tag. That tail is judged as if submitted alone.
		{name: "comparison after a real tag survives", in: `<i>note</i>: if a<b then stop, else continue`, want: "note: if a<b then stop, else continue"},
		{name: "comparison without spaces after a real tag survives", in: `<b>Q3</b> revenue<cost so we lost money this quarter`, want: "Q3 revenue<cost so we lost money this quarter"},
		{name: "end-tag-like text after a real tag survives", in: `I <b>love</b> you </3 forever and ever`, want: "I love you </3 forever and ever"},
		{name: "open comment marker after a real tag survives", in: `<i>x</i> <!-- open comment`, want: "x <!-- open comment"},
		// The tail gets exactly the #118 gate, no more: one that holds a
		// complete tag is dropped, as it would be on its own.
		{name: "unterminated tail holding a complete tag is dropped", in: `<i>x</i> <a title="x>y`, want: "x "},
		{name: "unterminated comment holding a tag is dropped", in: `<i>x</i> <!-- <script>alert(1)</script>`, want: "x "},
		{name: "terminated comment is still dropped", in: `<i>x</i><!-- c --> y`, want: "x y"},
		// The comment's own kind decides whether it ended: "<!--" closes only
		// at "-->"/"--!>", so one ending in a bare ">" is still open, and an
		// open doctype is a tail like any other.
		{name: "open comment ending in > is still a tail", in: `<i>x</i> see <!-- a ->`, want: "x see <!-- a ->"},
		{name: "open doctype after a real tag survives", in: `<i>x</i> <!DOCTYPE is old`, want: "x <!DOCTYPE is old"},
		// What the tail guarantee is worth, pinned deliberately: the tail is
		// returned as stripHTML returns it alone, which is only the #118
		// regexp's judgement. An unterminated tag keeps its attributes, and a
		// tag the regexp misses stays in, exactly as when submitted alone.
		{name: "attribute-bearing unterminated tail is kept as it would be alone", in: `<i>x</i> a<b onclick=f() c`, want: "x a<b onclick=f() c"},
		{name: "tail holding a tag the regexp misses is kept as it would be alone", in: `<i>x</i> <p/title="<a/b>c`, want: `x <p/title="<a/b>c`},
		// The tail is raw input: its entities stay encoded while the text
		// before it is decoded by the tokenizer.
		{name: "kept tail is not entity-decoded", in: `<b>A&amp;B</b> if x<y &amp; z`, want: "A&B if x<y &amp; z"},
		// Inside an unclosed skip element the tail is recovered markup, not
		// submitted text, so it is not kept.
		{name: "tail inside an unclosed skip element is not kept", in: `<object>x a<b`, want: "x a"},
		// Complete tags are tags to the tokenizer and to a browser, whatever
		// they were meant as; only text that never forms a tag is spared.
		{name: "bracketed email is a complete tag and is stripped", in: `<br> email me at <john@example.com> please`, want: " email me at  please"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stripHTML(tt.in); got != tt.want {
				t.Fatalf("stripHTML(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestSanitizerLeavesPasswordsAlone: every password field of the auth routes
// reaches the handler as it was sent, in a body and in a query (#721).
func TestSanitizerLeavesPasswordsAlone(t *testing.T) {
	t.Parallel()
	payload := map[string]any{ // #nosec G101 -- test values
		"password": "<b>a</b>", "current_password": "<b>b</b>", "new_password": "<script>c</script>d",
		"Password": "<b>e</b>", "password_hint": "<b>f</b>",
	}
	if !sanitizeJSONValue(payload, "") {
		t.Fatal("nothing changed; want the other fields stripped")
	}
	want := map[string]any{ // #nosec G101 -- test values
		"password": "<b>a</b>", "current_password": "<b>b</b>", "new_password": "<script>c</script>d",
		"Password": "e", "password_hint": "f",
	}
	if !reflect.DeepEqual(payload, want) {
		t.Errorf("body = %v, want %v", payload, want)
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/?new_password=%3Cb%3Ea%3C%2Fb%3E&note=%3Cb%3Ea%3C%2Fb%3E", nil)
	sanitizeQuery(c)
	if q := c.Request.URL.Query(); q.Get("new_password") != "<b>a</b>" || q.Get("note") != "a" {
		t.Errorf("query = %v", q)
	}
}

func TestSanitizeJSONValueNestedArray(t *testing.T) {
	t.Parallel()

	payload := map[string]any{ // #nosec G101 -- test values
		"items": []any{
			map[string]any{"name": `<b>one</b>`},
			`<script>x</script>two`,
		},
	}
	sanitizeJSONValue(payload, "")

	items, ok := payload["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v", payload["items"])
	}
	first, ok := items[0].(map[string]any)
	if !ok || first["name"] != "one" {
		t.Fatalf("items[0] = %#v, want name=one", items[0])
	}
	if items[1] != "two" {
		t.Fatalf("items[1] = %#v, want two", items[1])
	}
}

func TestIsJSONContentType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "exact", in: "application/json", want: true},
		{name: "charset parameter", in: "application/json; charset=utf-8", want: true},
		{name: "charset parameter without space", in: "application/json;charset=utf-8", want: true},
		{name: "space before parameters", in: "application/json ; charset=utf-8", want: true},
		{name: "uppercase", in: "Application/JSON", want: true},
		{name: "uppercase with parameter", in: "APPLICATION/JSON; charset=utf-8", want: true},
		{name: "leading space", in: " application/json", want: true},
		{name: "trailing tab", in: "application/json\t", want: true},
		// Fails checkMediaTypeDisposition outright and is accepted only by the
		// prefix fallback. Pinned because that is precisely why the fast path
		// does not accelerate a space delimiter: this case must keep being
		// decided by isJSONContentTypeSlow alone.
		{name: "unparseable tail after subtype", in: "application/json bogus", want: true},
		{name: "longer subtype", in: "application/jsonx", want: false},
		{name: "structured suffix", in: "application/vnd.api+json", want: false},
		{name: "not json", in: "text/plain", want: false},
		{name: "form encoded", in: "application/x-www-form-urlencoded", want: false},
		{name: "empty", in: "", want: false},
		// A parameter with no "=" fails mime.ParseMediaType, so the fallback
		// prefix-matches the raw header and still sanitizes the body.
		{name: "malformed parameter on json", in: "application/json; charset", want: true},
		// Characterization, not a guarantee: the same fallback also accepts a
		// subtype the exact-parse path rejects ("application/jsonx" alone is
		// false above). Fail-safe, per isJSONContentTypeSlow. Pinned here so
		// the issue #269 fast path cannot shift it by accident — not because
		// the asymmetry is desirable.
		{name: "malformed parameter widens the match", in: "application/jsonx; charset", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := isJSONContentType(tt.in)
			if got != tt.want {
				t.Fatalf("isJSONContentType(%q) = %v, want %v", tt.in, got, tt.want)
			}
			// Issue #269's contract: the fast path only short-circuits, it never
			// decides a case differently from the full parse behind it.
			if slow := isJSONContentTypeSlow(tt.in); got != slow {
				t.Fatalf("isJSONContentType(%q) = %v but isJSONContentTypeSlow = %v: fast path diverged", tt.in, got, slow)
			}
		})
	}
}

// FuzzIsJSONContentType is the machine-checked form of issue #269's acceptance
// criterion. That criterion is a universal claim — the fast path must return
// what the full parse would return for *any* header value — and a finite table
// is evidence, not proof. Keeping isJSONContentTypeSlow as a callable function
// is what makes the differential property expressible at all; the seed corpus
// alone runs under a plain `go test`.
func FuzzIsJSONContentType(f *testing.F) {
	seeds := []string{
		"application/json",
		"application/json; charset=utf-8",
		"APPLICATION/JSON;charset=utf-8",
		"application/json ; charset=utf-8",
		"application/json bogus",
		"application/json; charset",
		"application/jsonx",
		"application/jsonx; charset",
		"application/vnd.api+json",
		" application/json",
		"application/json\t",
		"application/json;",
		"application/json; a=b; a=c",
		"text/plain",
		"",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, contentType string) {
		if fast, slow := isJSONContentType(contentType), isJSONContentTypeSlow(contentType); fast != slow {
			t.Fatalf("isJSONContentType(%q) = %v, isJSONContentTypeSlow(%q) = %v: fast path diverged", contentType, fast, contentType, slow)
		}
	})
}

func TestSanitizeJSONBodyInvalidJSONPassthrough(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"comment":`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("body = %q, want original invalid JSON %q", got, raw)
	}
}

func TestSanitizeJSONBodyEmptyBodyNoop(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("   "))
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(got) != "   " {
		t.Fatalf("body = %q, want unchanged whitespace", got)
	}
}

func TestSanitizeJSONBodyRejectsOversized(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := bytes.Repeat([]byte("x"), int(maxRequestBodyBytes)+1)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
	if !c.IsAborted() {
		t.Fatal("expected XSS sanitizer to abort an oversized JSON body")
	}
	assertXSSPayloadTooLarge(t, rec)
}

type infiniteJSONReader struct{}

func (infiniteJSONReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestSanitizeJSONBodyDoesNotBlockOnInfiniteBody(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", infiniteJSONReader{})
	c.Request.Header.Set("Content-Type", "application/json")

	done := make(chan struct{})
	go func() {
		sanitizeJSONBody(c)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("sanitizeJSONBody blocked on unbounded ReadAll")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
	if !c.IsAborted() {
		t.Fatal("expected XSS sanitizer to abort an unbounded JSON body")
	}
	assertXSSPayloadTooLarge(t, rec)
}

type errJSONReader struct{}

func (errJSONReader) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}

func TestSanitizeJSONBodyReadErrorLeavesEmptyBody(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", errJSONReader{})
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	if c.IsAborted() {
		t.Fatal("read error should not abort; Huma/Gin emit D10 for the empty body")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want recorder default %d (no abort)", rec.Code, http.StatusOK)
	}
	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("body = %q, want empty so handlers can reject it", got)
	}
}

func assertXSSPayloadTooLarge(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	var env contract.ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode D10 envelope: %v; body: %s", err, rec.Body.String())
	}
	if env.Body.Code != contract.CodePayloadTooLarge {
		t.Fatalf("error.code = %q, want %q; body: %s", env.Body.Code, contract.CodePayloadTooLarge, rec.Body.String())
	}
	if env.Body.Message == "" {
		t.Fatalf("error.message empty; body: %s", rec.Body.String())
	}
}

func TestSanitizeJSONBodyUpdatesContentLengthHeader(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"comment":"<b>hi</b>"}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("Content-Length", "999")

	sanitizeJSONBody(c)

	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload map[string]string
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatalf("unmarshal sanitized body: %v (%s)", err, got)
	}
	if payload["comment"] != "hi" {
		t.Fatalf("comment = %q, want hi", payload["comment"])
	}
	if c.Request.ContentLength != int64(len(got)) {
		t.Fatalf("ContentLength = %d, want %d", c.Request.ContentLength, len(got))
	}
	if gotHeader := c.Request.Header.Get("Content-Length"); gotHeader != strconv.Itoa(len(got)) {
		t.Fatalf("Content-Length header = %q, want %d", gotHeader, len(got))
	}
}

func TestSanitizeJSONBodyPreservesComparisonText(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"name":"a<b","price":1}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatalf("unmarshal sanitized body: %v (%s)", err, got)
	}
	if payload["name"] != "a<b" {
		t.Fatalf("name = %#v, want a<b (not truncated)", payload["name"])
	}
}

// TestSanitizeJSONBodyFastPathDoesNotBypassEscapedTags is the safety lock for
// the issue #241 fast path. A tag delivered through "\uXXXX" escapes contains a
// backslash in the raw bytes, so it must NOT take the no-'<'/'>'/'\\' fast path
// — it must be decoded and stripped like a literal tag. If the fast-path guard
// ever drops its backslash check, this test fails instead of silently opening
// an XSS bypass.
func TestSanitizeJSONBodyFastPathDoesNotBypassEscapedTags(t *testing.T) {
	t.Parallel()

	// No literal '<' or '>' anywhere; the tag is entirely \uXXXX-escaped.
	raw := []byte(`{"comment":"<script>alert(1)</script>"}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload map[string]string
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatalf("unmarshal sanitized body: %v (%s)", err, got)
	}
	if strings.ContainsAny(payload["comment"], "<>") {
		t.Fatalf("comment = %q still contains tag markup — escaped-tag XSS bypass", payload["comment"])
	}
	// script element body is discarded by stripHTML (strict mode).
	if payload["comment"] != "" {
		t.Fatalf("comment = %q, want empty (script body discarded)", payload["comment"])
	}
}

// TestSanitizeJSONBodyCleanBodyPassesThroughVerbatim locks the fast path's
// other half: a body with no markup reaches the handler byte-for-byte, with no
// JSON re-encoding (issue #241). The Content-Length header the client sent is
// left untouched because the bytes are unchanged.
func TestSanitizeJSONBodyCleanBodyPassesThroughVerbatim(t *testing.T) {
	t.Parallel()

	// Deliberately non-normalized: spaces after colons, '&' in a value. If the
	// body were decoded and re-marshaled, these bytes would change.
	raw := []byte(`{"name": "Ada Lovelace", "note": "tea & cake"}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")

	sanitizeJSONBody(c)

	got, err := io.ReadAll(c.Request.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("body = %q, want verbatim %q (clean body must not be re-encoded)", got, raw)
	}
}

func TestXSSMiddlewareRawBodyPathSkipsSanitization(t *testing.T) {
	// A body that json re-encoding would change (< / & escaped, <b> stripped).
	const raw = `{"tag":"v1","body":"<b>notes</b> a < b & c"}`

	newEngine := func() (*gin.Engine, *string) {
		var got string
		eng := gin.New()
		eng.Use(xssMiddleware("/api/v1/webhooks/github"))
		read := func(c *gin.Context) {
			b, _ := io.ReadAll(c.Request.Body)
			got = string(b)
			c.Status(http.StatusOK)
		}
		eng.POST("/api/v1/webhooks/github", read)
		eng.POST("/api/v1/other", read)
		return eng, &got
	}

	// Exempt raw-body path: the handler receives the original bytes verbatim.
	eng, got := newEngine()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/github", strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	eng.ServeHTTP(rec, req)
	if *got != raw {
		t.Fatalf("exempt-path body = %q, want unmodified %q", *got, raw)
	}

	// Non-exempt path: the body is sanitized/re-encoded (control).
	eng2, got2 := newEngine()
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/other", strings.NewReader(raw))
	req2.Header.Set("Content-Type", "application/json")
	eng2.ServeHTTP(rec2, req2)
	if *got2 == raw {
		t.Fatalf("non-exempt path body was not sanitized: %q", *got2)
	}
}

// FuzzStripHTMLKeptTailIsTheStandaloneAnswer pins the #433 contract. Whatever
// stripHTML keeps beyond the plain tokenized output must be a suffix of the
// input that stripHTML returns unchanged on its own, so a value carrying a real
// tag never admits more than its tail submitted alone would (the #118 gate's
// answer, no stronger). A value with no complete tag is the gate's own case.
func FuzzStripHTMLKeptTailIsTheStandaloneAnswer(f *testing.F) {
	for _, seed := range []string{
		`<i>note</i>: if a<b then stop`, `I <b>love</b> you </3 forever`, `<i>x</i> <!-- open`,
		`<i>x</i> see <!-- a ->`, `<i>x</i> <!DOCTYPE is old`, `<i>x</i> a<b onclick=f() c`,
		`<i>x</i> <p/title="<a/b>c`, `<i>x</i> <a title="x>y`, `<object>x a<b`, `<textarea>a<b`,
		`<script>if (a<b && c>d) return`, `<b>A&amp;B</b> if x<y &amp; z`, "<b>a</b>\r\nb c<d\r\ne",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := stripHTML(s)
		if !strings.ContainsAny(s, "<>") || !completeHTMLTag.MatchString(s) {
			if out != s {
				t.Fatalf("stripHTML(%q) = %q, want the input unchanged (#118 gate)", s, out)
			}
			return
		}
		base := stripHTMLUnclosed(s, maxUnclosedSkipRecursion, false)
		if !strings.HasPrefix(out, base) {
			t.Fatalf("stripHTML(%q) = %q, want the tokenized output %q plus at most a kept tail", s, out, base)
		}
		kept := out[len(base):]
		if kept == "" {
			return
		}
		if !strings.HasSuffix(s, kept) {
			t.Fatalf("stripHTML(%q) kept %q, which is not a suffix of the input", s, kept)
		}
		if alone := stripHTML(kept); alone != kept {
			t.Fatalf("stripHTML(%q) kept tail %q, but alone it sanitizes to %q", s, kept, alone)
		}
	})
}
