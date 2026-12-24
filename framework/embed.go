package framework

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/auth"
)

// immutableCacheControl is what a file under WithImmutableAssets is served
// with: a year, and no revalidation, because its name changes with its content.
const immutableCacheControl = "public, max-age=31536000, immutable"

// WithEmbeddedFrontend stores fsys and, when it contains index.html at its
// root, installs a Gin NoRoute handler after framework routes so unmatched
// GET paths serve the SPA. Huma /api/*, /openapi.json, /docs, and the
// probe routes still win because they are registered before NoRoute runs.
//
// A path that names a directory with its own index.html serves that document
// (/about serves about/index.html), so a prerendered or multi-page build has a
// page per URL. Every other path serves the root index.html, for the client's
// router to handle; WithSPAFallback limits that to the paths it owns.
//
// If fsys has no index.html (the gombit new placeholder embed), NoRoute is
// not installed and unknown paths keep their current 404. Split deploy is
// the default (C5); embedding is opt-in via gombit build --embed.
func WithEmbeddedFrontend(fsys fs.FS) Option {
	return func(app *App) error {
		if fsys == nil {
			return errors.New("framework: nil embedded frontend")
		}
		app.embeddedFrontend = fsys
		return nil
	}
}

// WithSPAFallback limits which unmatched paths the embedded frontend answers
// with the root index.html: those at or under one of paths. Any other path the
// build has no file or page for is a 404, with the build's 404.html as its body
// when there is one and the D10 not-found envelope when not.
//
// Without this option every unmatched path is a 200 with index.html, because
// the server cannot tell a client-side route from a mistyped URL. That is right
// for an SPA whose client owns every route, and wrong for a site with real pages
// (see WithEmbeddedFrontend), where search engines read it as a soft 404.
//
//	framework.WithSPAFallback("/login", "/app") // /app, /app/users/7, not /apple
//
// Each path must be absolute. With none, no path falls back. No effect without
// an embedded frontend.
func WithSPAFallback(paths ...string) Option {
	return func(app *App) error {
		cleaned, err := cleanFrontendPaths("SPA fallback", paths)
		if err != nil {
			return err
		}
		app.spaFallback = append(app.spaFallback, cleaned...)
		app.spaFallbackSet = true
		return nil
	}
}

// WithImmutableAssets serves the embedded frontend's files at or under paths
// with a one-year immutable Cache-Control, so browsers and CDNs never ask for
// them again. Only name directories where a file's name changes with its
// content, such as Vite's /assets: a file replaced under the same name stays
// stale in every cache that has it. Files a Vite app keeps in public/assets are
// copied there without a hash. HTML documents are never marked immutable.
//
// Each path must be absolute. No effect without an embedded frontend.
func WithImmutableAssets(paths ...string) Option {
	return func(app *App) error {
		cleaned, err := cleanFrontendPaths("immutable assets", paths)
		if err != nil {
			return err
		}
		app.immutableAssets = append(app.immutableAssets, cleaned...)
		return nil
	}
}

func cleanFrontendPaths(what string, paths []string) ([]string, error) {
	cleaned := make([]string, 0, len(paths))
	for _, p := range paths {
		if !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("framework: %s path %q must start with /", what, p)
		}
		cleaned = append(cleaned, path.Clean(p))
	}
	return cleaned, nil
}

// underAny reports whether urlPath is one of paths or below one of them, on
// segment boundaries: /app covers /app/x and not /apple.
func underAny(urlPath string, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool {
		return p == "/" || urlPath == p || strings.HasPrefix(urlPath, p+"/")
	})
}

// embeddedFrontend is what mountEmbeddedFrontend serves, and how.
type embeddedFrontend struct {
	fsys            fs.FS
	apiPrefix       string
	csp             []string
	spaFallback     []string // paths that fall back to index.html
	immutableAssets []string // see WithImmutableAssets
}

func mountEmbeddedFrontend(router *gin.Engine, frontend embeddedFrontend) {
	if router == nil || frontend.fsys == nil {
		return
	}
	if !hasIndexHTML(frontend.fsys) {
		return
	}
	router.NoRoute(frontend.serve)
}

func hasIndexHTML(fsys fs.FS) bool {
	info, err := fs.Stat(fsys, "index.html")
	return err == nil && info != nil && !info.IsDir()
}

func (f embeddedFrontend) serve(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		abortNotFound(c)
		return
	}

	urlPath := path.Clean("/" + c.Request.URL.Path)
	if isReservedFrontendPath(urlPath, f.apiPrefix) {
		abortNotFound(c)
		return
	}

	name := strings.TrimPrefix(urlPath, "/")
	if name == "" {
		name = "index.html"
	}
	if fs.ValidPath(name) {
		// index.html documents go through serveHTMLDocument, wherever they
		// are, for the API prefix.
		if path.Base(name) == "index.html" && serveHTMLDocument(c, f.fsys, name, f.apiPrefix, f.csp, http.StatusOK) {
			return
		}
		cacheControl := ""
		if underAny(urlPath, f.immutableAssets) {
			cacheControl = immutableCacheControl
		}
		if serveEmbeddedFile(c, f.fsys, name, f.csp, cacheControl) {
			return
		}
		if serveHTMLDocument(c, f.fsys, path.Join(name, "index.html"), f.apiPrefix, f.csp, http.StatusOK) {
			return
		}
	}

	// Only GET and HEAD reach this point (the guard above), and
	// serveHTMLDocument skips the body for HEAD, so no method check belongs here.
	if underAny(urlPath, f.spaFallback) &&
		serveHTMLDocument(c, f.fsys, "index.html", f.apiPrefix, f.csp, http.StatusOK) {
		return
	}
	if serveHTMLDocument(c, f.fsys, "404.html", f.apiPrefix, f.csp, http.StatusNotFound) {
		return
	}
	abortNotFound(c)
}

func isReservedFrontendPath(urlPath, apiPrefix string) bool {
	switch urlPath {
	case "/livez", "/readyz", "/metrics",
		"/openapi.json", "/openapi.yaml",
		"/openapi-3.0.json", "/openapi-3.0.yaml",
		"/docs":
		return true
	}
	if urlPath == "/api" || strings.HasPrefix(urlPath, "/api/") {
		return true
	}
	if urlPath == "/admin" || strings.HasPrefix(urlPath, "/admin/") {
		return true
	}
	if strings.HasPrefix(urlPath, "/docs/") {
		return true
	}
	prefix := path.Clean("/" + strings.TrimSpace(apiPrefix))
	if prefix != "/" && prefix != "." && prefix != "/api" {
		if urlPath == prefix || strings.HasPrefix(urlPath, prefix+"/") {
			return true
		}
	}
	return false
}

// spaContentSecurityPolicy is the Content-Security-Policy for HTML documents
// the framework serves through its own handlers — the embedded SPA index.html
// and the admin SPA. It is looser than the API default (which is
// default-src 'none'; frame-ancestors 'none') so --ui mui + --embed can load
// Roboto and Emotion-injected <style> tags. script-src stays 'self' (hashed
// Vite modules; no unsafe-inline scripts). JSON API and probe responses keep
// the strict API policy set in securityHeadersMiddleware.
const spaContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data:; connect-src 'self'"

var spaContentSecurityPolicyValue = []string{spaContentSecurityPolicy}

// spaCSP is the SPA Content-Security-Policy, with storageOrigins (where the
// store's URLs point, when that is another origin: an S3 bucket, a CDN)
// allowed for images and requests, so a page can show a stored image and
// upload directly to the store.
func spaCSP(storageOrigins []string) []string {
	if len(storageOrigins) == 0 {
		return spaContentSecurityPolicyValue
	}
	extra := " " + strings.Join(storageOrigins, " ")
	csp := strings.Replace(spaContentSecurityPolicy, "img-src 'self' data:", "img-src 'self' data:"+extra, 1)
	csp = strings.Replace(csp, "connect-src 'self'", "connect-src 'self'"+extra, 1)
	return []string{csp}
}

// applyBrowserSecurityHeaders promotes a response from the API/JSON security
// baseline (set by securityHeadersMiddleware) to the full browser policy that
// an HTML document rendered in a browser needs (issue #267 / PERF-9): the
// looser SPA Content-Security-Policy, plus Referrer-Policy and the legacy
// X-Frame-Options: DENY for user agents that do not honor frame-ancestors.
// X-Content-Type-Options and Strict-Transport-Security are already set by the
// middleware and carry through unchanged.
//
// It replaces map entries (never writing through the shared read-only slices),
// so the shared-value contract in securityHeadersMiddleware still holds. This
// is not on the JSON hot path, so the map growth it may cause past the 8-header
// threshold is acceptable here — the allocation budget in issue #267 is about
// the default API response, not HTML documents.
func applyBrowserSecurityHeaders(c *gin.Context, csp []string) {
	header := c.Writer.Header()
	header["Content-Security-Policy"] = csp
	header["Referrer-Policy"] = referrerPolicyValue
	header["X-Frame-Options"] = frameOptionsValue
}

// serveEmbeddedFile serves the file called name and reports whether there is
// one. cacheControl, when set, is the Cache-Control of a file that is not HTML.
func serveEmbeddedFile(c *gin.Context, fsys fs.FS, name string, csp []string, cacheControl string) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}

	// The security policy follows the content type actually served, not a file
	// name (issue #434): every HTML document in the embedded build (a
	// multi-page Vite app's /about/index.html, a static /legal.html) is a page
	// rendered in a browser and needs the browser policy, or the API policy's
	// default-src 'none' blocks its scripts, styles and images. The type is
	// decided here, the way http.ServeContent would decide it, and set on the
	// response so ServeContent uses it unchanged.
	ctype := mime.TypeByExtension(path.Ext(name))

	if rs, ok := f.(io.ReadSeeker); ok {
		if ctype == "" {
			sniffed, err := sniffContentType(rs)
			if err != nil {
				return false
			}
			ctype = sniffed
		}
		applyEmbeddedFileHeaders(c, ctype, csp, cacheControl)
		c.Writer.Header().Set("Content-Type", ctype)
		http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), rs)
		return true
	}

	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	applyEmbeddedFileHeaders(c, ctype, csp, cacheControl)
	writeBytes(c, http.StatusOK, ctype, data)
	return true
}

// applyEmbeddedFileHeaders gives an HTML document the browser security policy,
// and makes any other file one a shared cache may store.
func applyEmbeddedFileHeaders(c *gin.Context, ctype string, csp []string, cacheControl string) {
	if isHTMLContentType(ctype) {
		applyBrowserSecurityHeaders(c, csp)
		return
	}
	dropCSRFCookie(c.Writer.Header())
	if cacheControl != "" {
		c.Writer.Header().Set("Cache-Control", cacheControl)
	}
}

// dropCSRFCookie takes back the CSRF cookie the middleware adds to every safe
// request without one. A script, stylesheet or image is the same for every
// visitor, and a CDN does not store a response that sets a cookie. The page
// that loads the file sets the cookie, and GET /auth/csrf does.
func dropCSRFCookie(header http.Header) {
	cookies := slices.DeleteFunc(slices.Clone(header["Set-Cookie"]), func(cookie string) bool {
		return strings.HasPrefix(cookie, auth.CSRFCookieName+"=")
	})
	if len(cookies) == 0 {
		header.Del("Set-Cookie")
		return
	}
	header["Set-Cookie"] = cookies
}

// sniffContentType detects the type of a file with no recognised extension
// from its first 512 bytes, as http.ServeContent does, and rewinds it.
func sniffContentType(rs io.ReadSeeker) (string, error) {
	var buf [512]byte
	n, _ := io.ReadFull(rs, buf[:])
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return http.DetectContentType(buf[:n]), nil
}

// isHTMLContentType reports whether ctype is an HTML document type, the
// responses that need the browser security policy.
func isHTMLContentType(ctype string) bool {
	mediaType, _, err := mime.ParseMediaType(ctype)
	if err != nil {
		return false
	}
	return mediaType == "text/html" || mediaType == "application/xhtml+xml"
}

// serveHTMLDocument serves the build's document called name with the API prefix
// filled in, and reports whether there is one.
func serveHTMLDocument(c *gin.Context, fsys fs.FS, name, apiPrefix string, csp []string, status int) bool {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return false
	}
	applyBrowserSecurityHeaders(c, csp)
	writeBytes(c, status, "text/html; charset=utf-8", injectAPIPrefixHTML(data, apiPrefix))
	return true
}
