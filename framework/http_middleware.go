package framework

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gombit-dev/gombit/contract"
)

// TraceparentHeader is the W3C trace context header.
const TraceparentHeader = "Traceparent"

// TraceIDHeader exposes the active trace ID for logs, diagnostics, and tests.
const TraceIDHeader = "X-Trace-Id"

// traceIDLen is the W3C trace-id textual length: 16 bytes as lowercase hex.
const traceIDLen = 32

var traceparentPattern = regexp.MustCompile(`^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$`)

// maxRequestBodyBytes bounds a JSON request body (8 MiB). It caps the memory a
// single request can force the framework — or a raw app.Router() handler that
// calls ShouldBindJSON — to allocate. This size bound used to live incidentally
// inside the input sanitizer's buffering; issue #271 / PERF-13 made
// sanitization opt-in, so the bound now stands on its own in
// requestBodyLimitMiddleware, in the default runtime stack, whether or not
// sanitization is enabled. A first-class, per-route configurable body-size
// middleware remains future work (docs/router.md); this is the fixed default
// cap. contract.HumaConfigFor raises Huma's per-operation default to the same
// value for root-API operations that are not Hidden; Hidden and huma.NewGroup
// operations need an explicit MaxBodyBytes (#499).
const maxRequestBodyBytes = contract.MaxRequestBodyBytes

// requestBodyLimitMiddleware rejects an oversized JSON request body with a D10
// 413 before any handler runs, bounding the memory a single request can force.
// It never decodes or re-encodes the body — size enforcement is independent of
// the opt-in input sanitizer (issue #271 / PERF-13), so an app gets the bound
// without opting into input rewriting. It applies to every JSON POST/PUT/PATCH
// route on the framework's default router, including raw app.Router() handlers
// and WithRawBodyPaths webhooks: bounding the read does not alter the accepted
// bytes, so a signature still verifies over the exact body the handler reads.
//
// This layer lives in runtimeMiddlewareStack, which framework.New installs only
// on the router it builds. An application that supplies its own router with
// framework.WithRouter owns its entire middleware stack — this limit, and the
// rest of the runtime stack, are not installed for it. See docs/router.md.
//
// Scope: this bounds JSON bodies only (Content-Type application/json). A
// non-JSON body — a multipart upload, text/plain, or a request with no
// Content-Type — is NOT size-limited here; a raw handler that reads such a body
// owns its own bound. Bounding every content type by default would break
// legitimate large uploads, so a first-class, per-route configurable body-size
// middleware is deferred (docs/router.md, build plan §13.3); this is the fixed
// JSON default cap.
//
// Two paths, both enforcing the cap through this layer rather than trusting the
// caller: a known Content-Length is checked directly and the accepted body is
// then wrapped in http.MaxBytesReader (cheap, no buffering) so a lying small
// length still cannot make a handler read past the cap; a chunked body (unknown
// length) is buffered up to the cap+1 to decide before dispatch. Do NOT
// "optimize" the chunked buffering away — it is what makes the pre-dispatch 413
// deterministic on the streamed path.
func requestBodyLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
		default:
			c.Next()
			return
		}
		if c.Request.Body == nil || c.Request.Body == http.NoBody {
			c.Next()
			return
		}
		if !isJSONContentType(c.Request.Header.Get("Content-Type")) {
			c.Next()
			return
		}

		// Known length (the common path): an over-cap declared length is rejected
		// without reading a byte. An at/under-cap body needs no buffering, but it
		// is wrapped in MaxBytesReader so the bound is enforced by this layer — a
		// lying small Content-Length cannot make a handler read past the cap. For
		// a well-behaved request (delivered bytes <= declared length <= cap) the
		// wrapper never fires, so this stays allocation-cheap.
		if c.Request.ContentLength >= 0 {
			if c.Request.ContentLength > maxRequestBodyBytes {
				abortWithErrorEnvelope(c, contract.PayloadTooLarge("JSON body exceeds the 8MiB limit"))
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestBodyBytes)
			c.Next()
			return
		}

		// Unknown length (chunked transfer, ContentLength == -1): the declared
		// check cannot fire, so read up to the cap + 1 to decide before dispatch.
		// A body within the cap is restored byte-for-byte for the handler; an
		// oversized one is rejected with a D10 413 before c.Next(), so the
		// framework owns the response instead of leaving the handler to notice a
		// read error it may ignore.
		buf, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRequestBodyBytes+1))
		_ = c.Request.Body.Close()
		if err != nil {
			// The middleware consumed (part of) the stream and it failed mid-read
			// — a truncated or broken request body. Having taken the read, the
			// middleware owns the failure: abort with a stable D10 client error
			// before any handler runs, rather than fabricating an empty body and
			// letting a handler treat a broken request as a valid empty one (a raw
			// handler that does not validate would otherwise answer 2xx).
			abortWithErrorEnvelope(c, contract.Validation("The request body could not be read.", nil))
			return
		}
		if int64(len(buf)) > maxRequestBodyBytes {
			abortWithErrorEnvelope(c, contract.PayloadTooLarge("JSON body exceeds the 8MiB limit"))
			return
		}
		// The body is fully buffered now, so the request is a fixed-length one:
		// set ContentLength and clear the chunked Transfer-Encoding so the handler
		// does not observe the impossible ContentLength>=0 + chunked framing.
		c.Request.Body = io.NopCloser(bytes.NewReader(buf))
		c.Request.ContentLength = int64(len(buf))
		c.Request.TransferEncoding = nil
		c.Next()
	}
}

// applyTimeout returns ctx bounded by a timeout deadline, along with a cancel to
// run when the request completes. It is a no-op in two cases, returning ctx
// unchanged and a cancel that is safe to call:
//
//   - a non-positive timeout — the per-handler deadline is disabled;
//   - a context that already carries a deadline at or before the one we would
//     impose — wrapping it again only allocates a second timer and timerCtx that
//     can never fire first, since context honors the earliest deadline (#242).
//
// requestContextMiddleware calls this so the per-handler deadline shares that
// middleware's single Request.WithContext instead of a second layer's (#268).
func applyTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && !deadline.After(time.Now().Add(timeout)) {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// GetTraceID returns the trace ID for the current request. It reads the value
// requestContextMiddleware propagated through the request context, so it agrees
// with GetTraceIDFromContext by construction.
func GetTraceID(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	return GetTraceIDFromContext(c.Request.Context())
}

// GetTraceIDFromContext reads the trace ID from a request context.
func GetTraceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	meta, _ := ctx.Value(requestMetaKey{}).(*requestMeta)
	if meta == nil {
		return ""
	}
	return meta.traceID
}

// Security-header values are request-invariant. Rather than allocate a fresh
// []string per header on every response (what http.Header.Set does), the
// middleware assigns these shared, read-only backing slices directly into the
// response header map (keys are already in canonical MIME form). That saves an
// allocation per header on the hot path.
//
// http.Header is a mutable map of mutable slices, so sharing is safe only
// under its documented mutation APIs, and that constraint is load-bearing:
//   - Set and Del replace or delete the map entry, never writing through the
//     shared slice.
//   - Add appends, but these slices have len == cap == 1, so it must
//     reallocate rather than grow one in place.
//
// These slices MUST be treated as read-only. An in-place write —
// Header.Values(k)[0] = ... or append(h[k][:0], ...) — writes straight through
// to the process-global value, corrupting it for every other request and
// racing with them. Override a security header with Set (as
// applyBrowserSecurityHeaders does), never an in-place slice write.
// TestSecurityHeaderSharedValueContract locks all three paths.
var (
	// apiContentSecurityPolicy is the JSON/API default (issue #267 / PERF-9):
	// the OWASP REST minimum. default-src 'none' forbids the response from
	// loading or executing anything (a JSON body needs no resources), and
	// frame-ancestors 'none' is the modern anti-clickjacking directive that
	// subsumes X-Frame-Options: DENY — so an API response needs neither
	// X-Frame-Options nor Referrer-Policy, keeping it well under the 8-header
	// swiss-map threshold that used to cost the layer ~5 allocs/op.
	apiContentSecurityPolicyValue = []string{"default-src 'none'; frame-ancestors 'none'"}
	// browserContentSecurityPolicy is the policy for HTML documents the
	// framework itself serves but whose handler cannot set its own headers —
	// today only Huma's interactive docs at /docs. It matches the pre-#267
	// full browser policy so nothing about the docs page regresses.
	browserContentSecurityPolicyValue = []string{"default-src 'self'"}
	referrerPolicyValue               = []string{"strict-origin-when-cross-origin"}
	hstsHeaderValue                   = []string{"max-age=315360000; includeSubDomains"}
	contentTypeOptionsValue           = []string{"nosniff"}
	frameOptionsValue                 = []string{"DENY"}
)

// securityHeadersMiddleware sets the framework's baseline security headers on
// every response, scoped by response kind (issue #267 / PERF-9). See
// docs/security.md for the full per-response-kind header table.
//
// X-Content-Type-Options and (in production) Strict-Transport-Security apply
// to every response. The Content-Security-Policy differs by kind:
//
//   - API/JSON (the default, and the hot path): default-src 'none';
//     frame-ancestors 'none'. Nothing else — this holds the common JSON
//     response with correlation IDs and Content-Type at <= 6 headers, one
//     under the swiss-map 8-slot group boundary, so the layer allocates
//     nothing (the map and net/http's WriteHeader Header.Clone no longer grow).
//   - Interactive docs (/docs), only when docs are enabled: the full browser
//     policy, applied here by path because Huma owns that handler. Huma's docs
//     renderer sets its own Content-Security-Policy (it must allow the Swagger
//     UI assets), so it overrides the CSP set here; what this branch
//     contributes that Huma does not is Referrer-Policy and the legacy
//     X-Frame-Options: DENY. When docs are disabled (the production default)
//     no /docs route exists, so a /docs request is an ordinary API/not-found
//     response and gets the API policy — the classification follows the
//     response that will actually be served, not the URL alone.
//
// HTML documents the framework serves through its own handlers — the admin SPA
// and the embedded frontend — start from the API baseline set here and then
// override to the browser policy via applyBrowserSecurityHeaders (see embed.go
// and adminui.go), which is where the richer SPA CSP, Referrer-Policy, and
// X-Frame-Options are added. X-Download-Options ("noopen") is IE8-only and set
// nowhere: no supported browser honors it (issue #267).
func securityHeadersMiddleware(includeHSTS, docsEnabled bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.Writer.Header()
		header["X-Content-Type-Options"] = contentTypeOptionsValue
		if includeHSTS {
			header["Strict-Transport-Security"] = hstsHeaderValue
		}
		if docsEnabled && isDocsPath(c.Request.URL.Path) {
			header["Content-Security-Policy"] = browserContentSecurityPolicyValue
			header["Referrer-Policy"] = referrerPolicyValue
			header["X-Frame-Options"] = frameOptionsValue
		} else {
			header["Content-Security-Policy"] = apiContentSecurityPolicyValue
		}
		c.Next()
	}
}

// isDocsPath reports whether urlPath is Huma's interactive docs UI. Huma
// registers exactly one route, contract.DocsPath ("/docs") — not the "/docs/"
// subtree — so only that exact path is an HTML document. A descendant like
// /docs/not-a-route is served by no handler (404) and is an ordinary API
// response, not HTML; matching the whole prefix would hand those 404s the
// browser policy. The caller additionally gates this on docsEnabled: with docs
// disabled the route is not registered at all.
func isDocsPath(urlPath string) bool {
	return urlPath == contract.DocsPath
}

// httpMetrics accumulates request metrics without locking the request path.
// The per-request writers (addActive, observe) use atomics only, so the
// metrics middleware no longer serializes concurrent requests on a single
// process-global mutex (issue #239). The label set — method × route × status —
// is bounded (normalizeMetricsMethod caps method cardinality, FullPath caps
// route), so the sync.Map holding the per-series counters reaches a steady
// state after warmup and the hot path settles into a lock-free Load.
type httpMetrics struct {
	active   atomic.Int64
	counters sync.Map // metricsKey -> *metricCounter
}

// metricCounter holds the two accumulators for a single metrics series. Both
// are updated with atomic adds and take no lock. latency is stored as int64
// nanoseconds (time.Duration's underlying unit) so render can convert it back
// with time.Duration(ns).Seconds() exactly as before.
type metricCounter struct {
	requests atomic.Int64
	latency  atomic.Int64
}

type metricsKey struct {
	method string
	route  string
	status int
}

// knownHTTPMethods bounds the cardinality of the metrics `method` label. The
// raw request method is an arbitrary RFC 7230 token that an unauthenticated
// client can vary without limit, and the metrics maps are never evicted, so
// recording it verbatim lets a remote caller mint unbounded distinct series
// and exhaust memory (issue #197). The metrics middleware runs on every
// request — including unmatched routes and unregistered methods — so any
// method outside this set collapses to metricsMethodOther.
var knownHTTPMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodHead:    {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodPatch:   {},
	http.MethodDelete:  {},
	http.MethodOptions: {},
	http.MethodConnect: {},
	http.MethodTrace:   {},
}

const metricsMethodOther = "other"

// normalizeMetricsMethod maps any non-standard HTTP method to a single bucket
// so the metrics `method` label stays bounded by a small constant. See
// knownHTTPMethods.
func normalizeMetricsMethod(method string) string {
	if _, ok := knownHTTPMethods[method]; ok {
		return method
	}
	return metricsMethodOther
}

func newHTTPMetrics() *httpMetrics {
	// The zero value is ready: atomic.Int64 starts at 0 and sync.Map needs no
	// initialization. Counters are created lazily by observe on first sight of
	// a series.
	return &httpMetrics{}
}

func metricsMiddleware(metrics *httpMetrics) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		metrics.addActive(1)
		defer metrics.addActive(-1)

		// The observation is deferred so a handler that panics is still
		// counted: recovery sits outside this layer, so the panic unwinds past
		// anything after c.Next() (issue #432). The panic is not recovered here,
		// so recovery still answers it and logs the original stack.
		completed := false
		defer func() {
			status := c.Writer.Status()
			if !completed && !c.Writer.Written() {
				// The handler did not complete and sent nothing: count it as a
				// server failure. gin.Recovery answers such a panic with 500;
				// for a broken-connection panic it sends no meaningful
				// response, and http.ErrAbortHandler cuts the connection:
				// those are failures too.
				status = http.StatusInternalServerError
			}
			route := c.FullPath()
			if route == "" {
				route = "unmatched"
			}
			metrics.observe(metricsKey{
				method: normalizeMetricsMethod(c.Request.Method),
				route:  route,
				status: status,
			}, time.Since(start))
		}()

		c.Next()
		completed = true
	}
}

func (m *httpMetrics) addActive(delta int64) {
	m.active.Add(delta)
}

func (m *httpMetrics) observe(key metricsKey, duration time.Duration) {
	counter := m.counterFor(key)
	counter.requests.Add(1)
	counter.latency.Add(int64(duration))
}

// counterFor returns the per-series counter for key, creating it on first use.
// The common case (series already seen) is a lock-free sync.Map.Load; only the
// first request for a never-before-seen series takes the LoadOrStore slow path,
// and the bounded label set means that stops happening after warmup.
func (m *httpMetrics) counterFor(key metricsKey) *metricCounter {
	if existing, ok := m.counters.Load(key); ok {
		return existing.(*metricCounter)
	}
	actual, _ := m.counters.LoadOrStore(key, &metricCounter{})
	return actual.(*metricCounter)
}

// series returns the number of distinct metrics series recorded so far. It
// backs the cardinality-bounding tests, which previously read len() on the
// underlying map directly.
func (m *httpMetrics) series() int {
	count := 0
	m.counters.Range(func(_, _ any) bool {
		count++
		return true
	})
	return count
}

func (m *httpMetrics) render() string {
	active := m.active.Load()
	requests := make(map[metricsKey]int64)
	latency := make(map[metricsKey]time.Duration)
	m.counters.Range(func(k, v any) bool {
		key := k.(metricsKey)
		counter := v.(*metricCounter)
		requests[key] = counter.requests.Load()
		latency[key] = time.Duration(counter.latency.Load())
		return true
	})

	keys := make([]metricsKey, 0, len(requests))
	for key := range requests {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].route != keys[j].route {
			return keys[i].route < keys[j].route
		}
		if keys[i].method != keys[j].method {
			return keys[i].method < keys[j].method
		}
		return keys[i].status < keys[j].status
	})

	var b strings.Builder
	b.WriteString("# HELP gombit_http_active_requests Active HTTP requests currently in flight.\n")
	b.WriteString("# TYPE gombit_http_active_requests gauge\n")
	fmt.Fprintf(&b, "gombit_http_active_requests %d\n", active)
	b.WriteString("# HELP gombit_http_requests_total Total HTTP requests handled by Gombit.\n")
	b.WriteString("# TYPE gombit_http_requests_total counter\n")
	for _, key := range keys {
		fmt.Fprintf(
			&b,
			"gombit_http_requests_total{method=%q,route=%q,status=%q} %d\n",
			key.method,
			key.route,
			strconv.Itoa(key.status),
			requests[key],
		)
	}
	b.WriteString("# HELP gombit_http_request_duration_seconds_sum Total request latency observed by Gombit.\n")
	b.WriteString("# TYPE gombit_http_request_duration_seconds_sum counter\n")
	for _, key := range keys {
		fmt.Fprintf(
			&b,
			"gombit_http_request_duration_seconds_sum{method=%q,route=%q,status=%q} %.9f\n",
			key.method,
			key.route,
			strconv.Itoa(key.status),
			latency[key].Seconds(),
		)
	}
	return b.String()
}

func traceIDFromTraceparent(value string) string {
	// The empty header is the common case (no inbound trace context), so skip
	// the regexp entirely for it (issue #268, CPU only).
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	match := traceparentPattern.FindStringSubmatch(strings.ToLower(value))
	if len(match) != 2 {
		return ""
	}
	if match[1] == "00000000000000000000000000000000" {
		return ""
	}
	return match[1]
}

// encodeTraceID writes a W3C trace-id textual form into dst, which must be
// traceIDLen bytes long. It writes in place so the caller can share one backing
// buffer with encodeRequestID (issue #268).
func encodeTraceID(dst []byte) {
	b := randomBytes16()
	if b == [16]byte{} {
		b[15] = 1
	}
	hex.Encode(dst, b[:])
}

func newTraceID() string {
	var buf [traceIDLen]byte
	encodeTraceID(buf[:])
	return string(buf[:])
}
