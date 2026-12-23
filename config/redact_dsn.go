package config

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// dsnSecrets are the passwords in a DSN.
type dsnSecrets struct {
	// spans are where they are, in order.
	spans []dsnSpan
	// values are what they are, as written and as the driver reads them.
	values []string
	// misread is set when the driver does not see the password that is there,
	// such as one with an @ that a URL needs escaped. The errors of the driver
	// then have pieces of it, as the name of a host for example.
	misread bool
}

type dsnSpan struct{ start, end int }

// add records the password at dsn[start:end], and what it reads as.
func (s *dsnSecrets) add(dsn string, start, end int, read ...string) {
	if start >= end {
		return
	}
	s.spans = append(s.spans, dsnSpan{start, end})
	for _, value := range append(read, dsn[start:end]) {
		if value != "" && !slices.Contains(s.values, value) {
			s.values = append(s.values, value)
		}
	}
}

var (
	// dsnURLPattern names the schemes: app://x@/db is a MySQL DSN, where the
	// password of app is //x.
	dsnURLPattern = regexp.MustCompile(`(?i)^(?:postgres(?:ql)?|mysql|maria(?:db)?|sqlite3?)(?:\+[a-z0-9]+)?://`)
	// dsnKeyValuePattern has the keys a libpq DSN can start with, since
	// DATABASE_URL=postgres://... is not one. Any other server parameter is
	// one too when a password follows, if its value has no user:password@.
	dsnKeyValuePattern = regexp.MustCompile(`(?is)^(?:[a-z_][a-z0-9_.]*\s*=\s*(?:'(?:[^'\\]|\\.)*'|[^\s:]*|[^\s@]*)[\s'](?:.*[\s'])?[a-z_]*(?:password|pass|pwd)|host|hostaddr|port|dbname|database|user|password|pass|pwd|passfile|service|servicefile|options|application_name|connect_timeout|client_encoding|search_path|timezone|statement_timeout|default_query_exec_mode|target_session_attrs|channel_binding|require_auth|(?:min|max)_protocol_version|(?:ssl|krb|gss|pool_)[a-z_]*)[ \t\n\r\v\f]*=`)
	// dsnKeywordPattern is a password anywhere, with the end of its key. A
	// quote that is not closed takes the rest.
	dsnKeywordPattern = regexp.MustCompile(`(?is)(?:password|pwd|pass)\s*=\s*('(?:[^'\\]|\\.)*(?:'|\\?$)|"(?:[^"\\]|\\.)*(?:"|\\?$)|(?:[^&\s\\]|\\.)*\\?)`)
	// A MySQL DSN always has an address in parentheses after the @, or one of
	// the networks with a default address.
	mysqlNetworkPattern = regexp.MustCompile(`^(?:tcp|unix|[^(@]*\(.*\))?$`)
	// urlHostsPattern is host:port,host:port, with [] around an IPv6 host.
	urlHostsPattern     = regexp.MustCompile(`^(?:(?:\[[^\]]*\]|[^,:\[]*)(?::[0-9]+)?(?:,|$))+$`)
	mysqlAddressPattern = regexp.MustCompile(`@[a-z0-9]+\([^()]*\)/`)
	// pgxParsePattern is how pgx quotes a DSN it cannot parse. It hides the
	// password itself, but not all of one with an escaped quote.
	pgxParsePattern = regexp.MustCompile("(?s)cannot parse `.*`: ")
)

// findDSNSecrets finds the passwords in a DSN of any of the supported drivers,
// where that driver finds them. In a DSN the driver would refuse or misread,
// it takes the longest thing that can be the password, and then whatever comes
// after a password= in the rest: the DSN may be in quotes, or have a ; where
// the driver wants an &.
func findDSNSecrets(dsn string) dsnSecrets {
	s := findDriverSecrets(dsn)
	from := 0
	for _, span := range append(slices.Clone(s.spans), dsnSpan{len(dsn), len(dsn)}) {
		for _, match := range dsnKeywordPattern.FindAllStringSubmatchIndex(dsn[from:span.start], -1) {
			start, end := from+match[2], from+match[3]
			s.add(dsn, start, end, strings.Trim(dsn[start:end], `'"`))
		}
		from = span.end
	}
	slices.SortFunc(s.spans, func(a, b dsnSpan) int { return cmp.Compare(a.start, b.start) })
	return s
}

func findDriverSecrets(dsn string) dsnSecrets {
	switch {
	case dsnKeyValuePattern.MatchString(dsn):
		return findKeyValueSecrets(dsn)
	case strings.HasPrefix(dsn, "file:") && !strings.Contains(dsn[len("file:"):], "://"):
		var s dsnSecrets
		s.addParameters(dsn, 0)
		return s
	case dsnURLPattern.MatchString(dsn) && !mysqlAddressPattern.MatchString(dsn):
		return findURLSecrets(dsn)
	default:
		return findMySQLSecrets(dsn)
	}
}

// findURLSecrets reads scheme://user:password@host/path?parameters. The user
// and password end at the first @, but an unescaped @, /, ? or # may be a part
// of the password: then they end at the last one.
func findURLSecrets(dsn string) dsnSecrets {
	var s dsnSecrets
	start := strings.Index(dsn, "://") + len("://")
	rest := dsn[start:]
	at, colon, slash := strings.IndexByte(rest, '@'), strings.IndexByte(rest, ':'), strings.IndexByte(rest, '/')
	if slash >= 0 && slash < at {
		// No user, and the @ is one of the path or the parameters: host/a@b,
		// host:1/db?a=b@c. Else it is user:pass/word@host.
		question := strings.IndexByte(rest, '?')
		if colon < 0 || colon > slash || question >= 0 && question < at && strings.Contains(rest[question:at], "=") && urlHostsPattern.MatchString(rest[:slash]) {
			at = -1
		} else {
			s.misread = true
		}
	} else if at >= 0 {
		target, query, _ := strings.Cut(rest[at+1:], "?")
		s.misread = strings.Contains(target, "@") || !strings.Contains(target, "/") && strings.Contains(query, "@")
	}
	if s.misread {
		at = strings.LastIndexByte(rest, '@')
	}
	if colon >= 0 && colon < at {
		password := rest[colon+1 : at]
		decoded, err := url.PathUnescape(password)
		if err != nil {
			decoded, s.misread = password, true
		}
		s.add(dsn, start+colon+1, start+at, decoded)
	}
	if at >= 0 && (colon < 0 || colon > at) {
		// What is not a user may be one with a password after a typo.
		if _, err := url.Parse(dsn[:start+at+1]); err != nil {
			s.add(dsn, start, start+at)
			s.misread = true
		}
	}
	s.addParameters(dsn, start+at+1)
	return s
}

// findMySQLSecrets reads user:password@network(address)/dbname?parameters. As
// in the driver, the last / ends the address, and the last @ before that ends
// the password.
func findMySQLSecrets(dsn string) dsnSecrets {
	var s dsnSecrets
	slash := strings.LastIndexByte(dsn, '/')
	at := -1
	if slash >= 0 {
		at = strings.LastIndexByte(dsn[:slash], '@')
	}
	colon := strings.IndexByte(dsn, ':')
	misread := at < 0 || !mysqlNetworkPattern.MatchString(dsn[at+1:slash])
	if misread {
		at = strings.LastIndexByte(dsn, '@')
		if question := strings.IndexByte(dsn, '?'); slash >= 0 && slash < question && question < colon {
			at = -1 // both are in the parameters
		}
	}
	from := 0
	if colon >= 0 && colon < at {
		s.add(dsn, colon+1, at)
		s.misread = misread
		from = at
	}
	s.addParameters(dsn, from)
	return s
}

// addParameters adds the passwords in the parameters after the first ? of
// dsn[from:].
func (s *dsnSecrets) addParameters(dsn string, from int) {
	question := strings.IndexByte(dsn[from:], '?')
	if question < 0 {
		return
	}
	for start := from + question + 1; start < len(dsn); {
		end := len(dsn)
		if i := strings.IndexByte(dsn[start:], '&'); i >= 0 {
			end = start + i
		}
		if key, value, ok := strings.Cut(dsn[start:end], "="); ok && isSecretKey(percentDecode(key)) {
			plus, err := url.QueryUnescape(value)
			if err != nil {
				plus = value
			}
			s.add(dsn, start+len(key)+1, end, percentDecode(value), plus)
		}
		start = end + 1
	}
}

// findKeyValueSecrets reads the key=value pairs of libpq: spaces may surround
// the =, a value may be in single quotes, and a backslash escapes the next
// character, in quotes or not. Words that are not in a pair belong to the value
// before them: it has spaces, and no quotes.
func findKeyValueSecrets(dsn string) dsnSecrets {
	const space = " \t\n\r\v\f"
	var s dsnSecrets
	skipSpace := func(i int) int {
		for i < len(dsn) && strings.IndexByte(space, dsn[i]) >= 0 {
			i++
		}
		return i
	}
	for i := 0; i < len(dsn); {
		equals := strings.IndexByte(dsn[i:], '=')
		if equals < 0 {
			break
		}
		key := strings.TrimRight(dsn[i:i+equals], space)
		key = key[strings.LastIndexAny(key, space)+1:]

		start := skipSpace(i + equals + 1)
		i = start
		quoted := i < len(dsn) && dsn[i] == '\''
		if quoted {
			i++
		}
		var value strings.Builder
		for ; i < len(dsn); i++ {
			if quoted && dsn[i] == '\'' {
				i++
				break
			}
			if !quoted && strings.IndexByte(space, dsn[i]) >= 0 {
				break
			}
			if dsn[i] == '\\' {
				if i++; i == len(dsn) {
					break
				}
			}
			value.WriteByte(dsn[i])
		}

		// The next pair starts at the last word before the next =.
		end, next := i, skipSpace(i)
		if equals := strings.IndexByte(dsn[next:], '='); equals >= 0 {
			nextKey := strings.TrimRight(dsn[next:next+equals], space)
			next += strings.LastIndexAny(nextKey, space) + 1
		} else {
			next = len(dsn)
		}
		if words := strings.TrimRight(dsn[i:next], space); strings.Trim(words, space) != "" {
			end = i + len(words)
			if isSecretKey(key) {
				s.misread = true
			}
		}
		if isSecretKey(key) {
			s.add(dsn, start, end, value.String())
		}
		i = next
	}
	return s
}

// isSecretKey also matches keys such as sslpassword and _auth_pass.
func isSecretKey(key string) bool {
	key = strings.ToLower(key)
	return strings.HasSuffix(key, "password") || strings.HasSuffix(key, "pwd") || strings.HasSuffix(key, "pass")
}

func percentDecode(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}

// sanitizeDSNText removes from text the passwords of a DSN, and the DSN with
// them.
func sanitizeDSNText(text, dsn string) string {
	redacted := RedactDSN(dsn)
	text = strings.ReplaceAll(text, dsn, redacted)
	text = pgxParsePattern.ReplaceAllLiteralString(text, "cannot parse `"+redacted+"`: ")

	secrets := findDSNSecrets(dsn)
	values := slices.Clone(secrets.values)
	for _, value := range secrets.values {
		// As %q writes it.
		if quoted := strconv.Quote(value); quoted != `"`+value+`"` {
			values = append(values, quoted[1:len(quoted)-1])
		}
	}
	if secrets.misread {
		for _, value := range secrets.values {
			for _, piece := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("@/:?#&=%'\\ \t\n\r\v\f", r) }) {
				if len(piece) > 2 {
					values = append(values, piece)
				}
			}
		}
	}
	slices.SortFunc(values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, value := range values {
		text = strings.ReplaceAll(text, value, RedactedSecret)
	}
	return text
}
