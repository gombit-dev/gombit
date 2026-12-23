package sqlscan

import (
	"regexp"
	"slices"
	"strings"
)

// Split splits sql into the statements to execute one by one, as written:
// comments stay, and what is only comments is dropped. MySQL's /*! ... */ is
// none: the server runs what is in it, and mysqldump writes triggers that way.
//
// A ';' ends a statement unless it is in quotes, a comment, or the body of a
// trigger or a stored program (BEGIN ... END), or on PostgreSQL in
// parentheses, as in a rule's list of commands. As in a file Atlas applies, an
// `-- atlas:delimiter` first line or a `DELIMITER` line sets another delimiter,
// and then nothing but quotes and comments is looked at.
func Split(d Dialect, sql string) []string {
	s := splitter{dialect: d, sql: sql, delimiter: ";"}
	if m := firstLineDelimiter.FindStringSubmatch(sql); m != nil {
		s.delimiter = unescapeDelimiter.Replace(m[1])
		s.start = len(m[0])
	}
	s.run()
	return s.out
}

var (
	firstLineDelimiter = regexp.MustCompile(`^-- atlas:delimiter +([^\r\n]+)(?:\r?\n|$)`)
	delimiterCommand   = regexp.MustCompile(`(?i)^DELIMITER[ \t]+([^\r\n]*[^\s])[ \t]*(?:\r?\n|$)`)
	executedComment    = regexp.MustCompile(`^/\*![0-9]*`) // not MariaDB's /*M!
	unescapeDelimiter  = strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t")
)

type splitter struct {
	dialect   Dialect
	sql       string
	delimiter string
	out       []string

	start     int  // of the current statement
	content   bool // it has more than comments
	executed  bool // in a MySQL /*! ... */
	semicolon int  // its first ';' inside a body or parentheses, or -1
	body      body
}

func (s *splitter) run() {
	s.next(s.start)
	for i := s.start; ; {
		if i >= len(s.sql) {
			if s.semicolon < 0 {
				s.emit(len(s.sql))
				return
			}
			// What looked like a body has no end: it was none.
			i = s.semicolon
			s.emit(i)
			i++
			s.next(i)
			continue
		}
		rest := s.sql[i:]
		if strings.HasPrefix(rest, s.delimiter) && !s.inside() {
			s.emit(i)
			i += len(s.delimiter)
			s.next(i)
			continue
		}
		if n := quoted(s.dialect, s.sql, i); n > 0 {
			s.token("''")
			i += n
			continue
		}
		if s.dialect == MySQL {
			if m := executedComment.FindString(rest); m != "" {
				s.executed = true
				i += len(m)
				continue
			}
			if s.executed && strings.HasPrefix(rest, "*/") {
				s.executed = false
				i += 2
				continue
			}
		}
		if n := comment(s.dialect, rest); n > 0 {
			i += n
			continue
		}
		if !s.content {
			if m := delimiterCommand.FindStringSubmatch(rest); m != nil {
				s.delimiter = unquoteDelimiter(m[1])
				i += len(m[0])
				s.next(i)
				continue
			}
		}
		switch c := rest[0]; {
		case c <= ' ':
			i++
		case identByte(c):
			n := 1
			for n < len(rest) && identByte(rest[n]) && !strings.HasPrefix(rest[n:], s.delimiter) {
				n++
			}
			word := strings.ToUpper(rest[:n])
			if word == "REPEAT" && strings.HasPrefix(strings.TrimSpace(rest[n:]), "(") {
				word = "REPEAT()"
			}
			s.token(word)
			i += n
		default:
			if c == ';' && s.semicolon < 0 && s.delimiter == ";" {
				s.semicolon = i
			}
			s.token(string(c))
			i++
		}
	}
}

func (s *splitter) next(start int) {
	s.start, s.content, s.executed, s.semicolon, s.body = start, false, false, -1, body{dialect: s.dialect}
}

func (s *splitter) emit(end int) {
	// Trimmed, it can be empty: a Unicode space is content.
	if stmt := strings.TrimSpace(s.sql[s.start:end]); s.content && stmt != "" {
		s.out = append(s.out, stmt)
	}
}

func (s *splitter) token(t string) {
	s.content = true
	s.body.token(t)
}

func (s *splitter) inside() bool {
	return s.delimiter == ";" && (len(s.body.open) > 0 || s.dialect == Postgres && s.body.parens > 0)
}

// unquoteDelimiter reads the argument of DELIMITER, which can be in quotes.
func unquoteDelimiter(d string) string {
	if len(d) > 2 && d[0] == '\'' && d[len(d)-1] == '\'' {
		return strings.ReplaceAll(d[1:len(d)-1], "''", "'")
	}
	return d
}

// body follows the tokens of a statement to tell which blocks are open: a word,
// in upper case, a character, or ” for anything quoted.
//
// Only the statements that can have a body have blocks. Their words are not all
// reserved, so a word opens or closes one only where the grammar has it.
type body struct {
	dialect Dialect
	kind    statementKind
	definer bool // after CREATE DEFINER, whose value can be any word
	prev    string
	parens  int // open ones
	handler bool
	open    []block
}

type statementKind int

const (
	kindUnknown statementKind = iota
	kindCreate                // after CREATE or ALTER
	kindPlain
	kindProgram // a trigger, procedure, function or event
)

// block is an open one: BEGIN, CASE, or MySQL's IF, LOOP, WHILE and REPEAT.
type block struct {
	word   string
	parens int // open ones around it
	// statement tells a CASE statement, of MySQL, from an expression.
	statement bool
	// condition is set from a WHEN or an ELSEIF to its THEN, and after UNTIL.
	condition bool
}

// closes reports whether an END after prev closes the block. If not, it is the
// name of a column.
func (k block) closes(prev string, parens int) bool {
	switch {
	case parens != k.parens:
		return false
	case k.word == "REPEAT":
		return k.condition && endsOperand(prev)
	case k.word == "CASE" && !k.statement:
		return !k.condition && endsOperand(prev)
	}
	return startsStatement(prev)
}

// endsOperand reports whether t can be the end of an expression.
func endsOperand(t string) bool {
	if !identByte(t[0]) {
		return t == "''" || t == ")"
	}
	return !slices.Contains([]string{"CASE", "THEN", "ELSE", "UNTIL", "AND", "OR", "XOR", "NOT", "LIKE", "IN", "IS", "BETWEEN", "DIV", "MOD"}, t)
}

func (b *body) token(t string) {
	prev := b.prev
	b.prev = t
	switch t {
	case "(":
		b.parens++
	case ")":
		b.parens = max(b.parens-1, 0)
	}
	if (prev == "." || prev == "@") && identByte(t[0]) {
		b.prev = "''" // a name
		return
	}
	if b.kind != kindProgram {
		b.classify(t)
		return
	}

	top := &block{}
	if len(b.open) > 0 {
		top = &b.open[len(b.open)-1]
	}
	mysql := b.dialect == MySQL
	switch t {
	case ";":
		b.handler = false
	case "HANDLER":
		b.handler = true
	case "ATOMIC":
		if b.dialect == Postgres && prev == "BEGIN" {
			b.push("BEGIN")
		}
	case "BEGIN":
		if b.dialect != Postgres && (len(b.open) == 0 || mysql && (b.handler || startsStatement(prev))) {
			b.push("BEGIN")
		}
	case "CASE":
		if prev != "END" {
			// THEN and ELSE come before a statement, or in a CASE expression
			// before a value.
			value := top.word == "CASE" && !top.statement
			b.push("CASE")
			b.open[len(b.open)-1].statement = mysql && !value && startsStatement(prev)
		}
	case "LOOP", "WHILE", "REPEAT":
		if mysql && prev != "END" {
			b.push(t)
		}
	case "WHEN":
		top.condition = top.word == "CASE"
	case "ELSEIF":
		top.condition = top.word == "IF"
	case "UNTIL":
		top.condition = top.word == "REPEAT"
	case "THEN":
		switch {
		case top.condition:
			top.condition = false
		case mysql:
			// IF is a function too, and part of IF EXISTS: its THEN tells.
			b.push("IF")
		}
	case "END":
		if len(b.open) > 0 && top.closes(prev, b.parens) {
			b.open = b.open[:len(b.open)-1]
		}
	}
}

func (b *body) push(word string) { b.open = append(b.open, block{word: word, parens: b.parens}) }

// startsStatement reports whether what follows t in a body is a statement, or
// the END of the block.
func startsStatement(t string) bool {
	return slices.Contains([]string{";", ":", "BEGIN", "ATOMIC", "THEN", "ELSE", "DO", "LOOP", "REPEAT"}, t)
}

// classify tells what the statement is from its first tokens.
func (b *body) classify(t string) {
	switch {
	case b.kind == kindUnknown && (t == "CREATE" || t == "ALTER"):
		b.kind = kindCreate
	case b.kind == kindUnknown && t != "EXPLAIN", b.kind == kindPlain:
		b.kind = kindPlain
	case b.kind == kindUnknown:
	case t == "TRIGGER" || t == "PROCEDURE" || t == "FUNCTION" || t == "EVENT":
		b.kind = kindProgram
	case t == "DEFINER":
		b.definer = true
	case t == "OR" || t == "REPLACE" || t == "TEMP" || t == "TEMPORARY" || t == "AGGREGATE" || b.definer && t != "VIEW":
	default:
		b.kind = kindPlain
	}
}
