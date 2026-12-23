// Package sqlitedsn reads and writes the DSNs of the SQLite driver.
package sqlitedsn

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// DSN is what a SQLite DSN opens.
type DSN struct {
	// Path is the database file as the file system has it. It is empty for
	// SQLite's temporary database, and is only a name if Memory is set.
	Path string
	// Memory reports an in-memory database.
	Memory bool
	// Params are the parameters, as written. A DSN that is not a file: URI
	// has only the ones that work there: the driver's own, not SQLite's.
	Params string
}

// Parse reads a DSN as the driver and SQLite do: a file: URI has a
// percent-encoded path that a # ends, and any other DSN is the path itself, up
// to the first ?.
func Parse(dsn string) (DSN, error) {
	base, params := dsn, ""
	if i := strings.IndexByte(dsn, '?'); i > 0 {
		base, params = dsn[:i], dsn[i+1:]
	}
	uri, isURI := strings.CutPrefix(base, "file:")
	if !isURI {
		return DSN{Path: base, Memory: base == ":memory:", Params: DriverParams(params)}, nil
	}

	uri, _, _ = strings.Cut(uri, "#")
	if rest, ok := strings.CutPrefix(uri, "//"); ok {
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			slash = len(rest)
		}
		if host := rest[:slash]; host != "" && host != "localhost" {
			return DSN{}, fmt.Errorf("sqlite file URI has a host, %q: a path starts after file: or file://", host)
		}
		uri = rest[slash:]
	}
	path := unescape(uri)
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:] // /C:/app.db
	}
	return DSN{Path: path, Memory: path == ":memory:" || hasParam(params, "mode=memory"), Params: params}, nil
}

// FileURI returns the file: URI of a path, without parameters. Unlike the path
// itself, it can have any character.
func FileURI(path string) string {
	slashed := filepath.ToSlash(path)
	if !filepath.IsAbs(path) {
		return "file:" + EscapePath(slashed)
	}
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // C:/app.db
	}
	return "file://" + EscapePath(slashed)
}

// EscapePath percent-encodes what a URL's path cannot have.
func EscapePath(path string) string {
	return (&url.URL{Path: path}).EscapedPath()
}

// DriverParams returns the parameters that the driver handles itself, out of
// params. The others, such as cache and mode, are for SQLite, which reads them
// only in a file: URI.
func DriverParams(params string) string {
	var kept []string
	for _, param := range strings.Split(params, "&") {
		if strings.HasPrefix(param, "_") || strings.HasPrefix(param, "vfs=") {
			kept = append(kept, param)
		}
	}
	return strings.Join(kept, "&")
}

func hasParam(params, want string) bool {
	for _, param := range strings.Split(params, "&") {
		if param == want {
			return true
		}
	}
	return false
}

// unescape decodes the %HH of a path. As in SQLite, a % that does not start one
// is a %.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if c, err := url.PathUnescape(s[i : i+3]); err == nil {
				b.WriteString(c)
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
