// Package sqlscan splits migration SQL into statements by the quoting and
// comment rules of the database that runs it. The rules differ enough that one
// database executes what another reads as part of a string or a comment.
package sqlscan

import (
	"regexp"
	"strings"
)

// Dialect is the database whose rules apply. The values are the names of the
// Gombit database drivers.
type Dialect string

// The dialects.
const (
	SQLite   Dialect = "sqlite"
	MySQL    Dialect = "mysql"
	Postgres Dialect = "postgres"
)

// Dialects are all of them.
var Dialects = []Dialect{SQLite, MySQL, Postgres}

// Statements splits sql on ';' outside quotes and comments, and on the
// delimiter an `-- atlas:delimiter` line sets. Comments are removed, and
// statements that are empty without them dropped. The content of a MySQL
// `/*! ... */` comment, which the server runs, stays.
func Statements(d Dialect, sql string) []string {
	var out []string
	s := scanner{dialect: d, sql: sql, delimiter: delimiter(sql), end: func(stmt string) {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			out = append(out, stmt)
		}
	}}
	s.run()
	return out
}

// Mask empties every quoted region of a statement Statements returned, so that
// what is left is SQL.
func Mask(d Dialect, stmt string) string {
	var b strings.Builder
	s := scanner{dialect: d, sql: stmt, mask: true, end: func(part string) { b.WriteString(part) }}
	s.semicolon = func() { b.WriteByte(';') }
	s.run()
	return b.String()
}

// Actions splits a list, such as the actions of an ALTER TABLE, on the commas
// outside parentheses and quotes.
func Actions(d Dialect, list string) []string {
	var out []string
	depth, start := 0, 0
	add := func(end int) {
		if a := strings.TrimSpace(list[start:end]); a != "" {
			out = append(out, a)
		}
	}
	for i := 0; i < len(list); {
		if n := quoted(d, list, i); n > 0 {
			i += n
			continue
		}
		switch list[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				add(i)
				start = i + 1
			}
		}
		i++
	}
	add(len(list))
	return out
}

type scanner struct {
	dialect   Dialect
	sql       string
	delimiter string
	mask      bool
	// end is called with every statement, semicolon with every ';' that ends one.
	end       func(string)
	semicolon func()
}

func (s *scanner) run() {
	var b strings.Builder
	executable := false // inside a MySQL /*! ... */
	flush := func() {
		s.end(b.String())
		b.Reset()
	}
	for i := 0; i < len(s.sql); {
		rest := s.sql[i:]
		if s.delimiter != "" && strings.HasPrefix(rest, s.delimiter) {
			flush()
			i += len(s.delimiter)
			continue
		}
		if n := quoted(s.dialect, s.sql, i); n > 0 {
			if s.mask {
				b.WriteString(emptyQuotes(rest[0]))
			} else {
				b.WriteString(rest[:n])
			}
			i += n
			continue
		}
		if s.dialect == MySQL {
			if m := executableComment.FindString(rest); m != "" {
				executable = true
				b.WriteByte(' ')
				i += len(m)
				continue
			}
			if executable && strings.HasPrefix(rest, "*/") {
				executable = false
				b.WriteByte(' ')
				i += 2
				continue
			}
		}
		if n := comment(s.dialect, rest); n > 0 {
			b.WriteByte(' ')
			i += n
			continue
		}
		if rest[0] == ';' {
			flush()
			if s.semicolon != nil {
				s.semicolon()
			}
		} else {
			b.WriteByte(rest[0])
		}
		i++
	}
	flush()
}

var (
	executableComment = regexp.MustCompile(`^/\*M?![0-9]*`)
	delimiterLine     = regexp.MustCompile(`(?m)^[ \t]*--[ \t]*atlas:delimiter[ \t]+(.*?)[ \t\r]*$`)
	dollarTag         = regexp.MustCompile(`^\$(?:[A-Za-z_\x{80}-\x{10ffff}][A-Za-z0-9_\x{80}-\x{10ffff}]*)?\$`)
)

// delimiter is what an `-- atlas:delimiter` line sets, or "".
func delimiter(sql string) string {
	m := delimiterLine.FindStringSubmatch(sql)
	if m == nil {
		return ""
	}
	return strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t").Replace(m[1])
}

// comment is the length of the comment s starts with, without the line break
// that ends it, or 0.
func comment(d Dialect, s string) int {
	line := strings.HasPrefix(s, "--")
	switch {
	case d == MySQL && line:
		// 5--1 is a subtraction there.
		line = len(s) == 2 || s[2] <= ' '
	case d == MySQL && s[0] == '#':
		line = true
	}
	if line {
		breaks := "\n"
		if d == Postgres {
			breaks = "\r\n"
		}
		if n := strings.IndexAny(s, breaks); n >= 0 {
			return n
		}
		return len(s)
	}
	if !strings.HasPrefix(s, "/*") {
		return 0
	}
	depth := 1
	for i := 2; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "*/"):
			i += 2
			if depth--; depth == 0 {
				return i
			}
		case d == Postgres && strings.HasPrefix(s[i:], "/*"):
			depth++
			i += 2
		default:
			i++
		}
	}
	return len(s)
}

// quoted is the length of the string or quoted identifier at s[i:], or 0. One
// that is not closed goes on to the end.
func quoted(d Dialect, s string, i int) int {
	rest := s[i:]
	switch rest[0] {
	case '\'':
		return quotedBy(rest, '\'', d == MySQL || d == Postgres && escapeString(s, i))
	case '"':
		return quotedBy(rest, '"', d == MySQL)
	case '`':
		if d != Postgres {
			return quotedBy(rest, '`', false)
		}
	case '[':
		if d == SQLite {
			if n := strings.IndexByte(rest, ']'); n >= 0 {
				return n + 1
			}
			return len(rest)
		}
	case '$':
		if d != Postgres || i > 0 && identByte(s[i-1]) {
			return 0
		}
		tag := dollarTag.FindString(rest)
		if tag == "" {
			return 0
		}
		if n := strings.Index(rest[len(tag):], tag); n >= 0 {
			return n + 2*len(tag)
		}
		return len(rest)
	}
	return 0
}

// quotedBy is the length of the region s starts with, which q opens and closes
// and a doubled q does not close, nor one after a backslash if that escapes.
func quotedBy(s string, q byte, backslash bool) int {
	for i := 1; i < len(s); i++ {
		switch {
		case backslash && s[i] == '\\':
			i++
		case s[i] == q && i+1 < len(s) && s[i+1] == q:
			i++
		case s[i] == q:
			return i + 1
		}
	}
	return len(s)
}

// escapeString reports whether the quote at s[i] opens a PostgreSQL E'...'.
func escapeString(s string, i int) bool {
	return i > 0 && (s[i-1] == 'e' || s[i-1] == 'E') && (i == 1 || !identByte(s[i-2]))
}

func identByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func emptyQuotes(q byte) string {
	switch q {
	case '[':
		return "[]"
	case '$':
		return "''"
	}
	return string([]byte{q, q})
}
