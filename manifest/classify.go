package manifest

import (
	"regexp"
	"slices"
	"strings"

	"github.com/gombit-dev/gombit/internal/sqlscan"
)

// OpKind is a classified migration operation. The set is closed; unrecognized
// statements classify as OpOther (HOST-3 / ADR-015).
type OpKind string

const (
	OpCreateTable  OpKind = "create_table"
	OpAddColumn    OpKind = "add_column"
	OpCreateIndex  OpKind = "create_index"
	OpDropColumn   OpKind = "drop_column"
	OpDropTable    OpKind = "drop_table"
	OpDropIndex    OpKind = "drop_index"
	OpRenameTable  OpKind = "rename_table"
	OpRenameColumn OpKind = "rename_column"
	OpAlterColumn  OpKind = "alter_column"
	OpOther        OpKind = "other"
)

// Safety classifies whether an operation can destroy data.
type Safety string

const (
	SafetyNonDestructive Safety = "non_destructive"
	SafetyDataLoss       Safety = "data_loss"
)

// Operation is one classified statement from a migration.
type Operation struct {
	Kind     OpKind `json:"kind"`
	Resource string `json:"resource,omitempty"`
	Column   string `json:"column,omitempty"`
	Safety   Safety `json:"safety"`
}

var (
	reCreateTable = regexp.MustCompile(`(?is)^\s*CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(\S+)`)
	reCreateIndex = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?(\S+)`)
	// Additive/replaceable object creations, and read-only or metadata
	// statements, that add rather than destroy.
	reCreateSafe = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:OR\s+REPLACE\s+)?(?:MATERIALIZED\s+)?(VIEW|SEQUENCE|FUNCTION|PROCEDURE|TRIGGER|EXTENSION|SCHEMA|TYPE|DOMAIN|ROLE|AGGREGATE|OPERATOR)\b`)
	reSafeStmt   = regexp.MustCompile(`(?is)^\s*(INSERT\s|SET\s|COMMENT\s+ON\b|GRANT\s|REVOKE\s|PRAGMA\s|BEGIN\b|COMMIT\b|SAVEPOINT\s|RELEASE\s|ANALYZE\b|VACUUM\b|REINDEX\b)`)

	reDropTable  = regexp.MustCompile(`(?is)^\s*DROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?(\S+)`)
	reDropIndex  = regexp.MustCompile(`(?is)^\s*DROP\s+INDEX\s+(?:IF\s+EXISTS\s+)?(\S+)`)
	reDropAny    = regexp.MustCompile(`(?is)^\s*DROP\b`)
	reAlterTable = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+(\S+)\s+(.*)$`)
	// Statements that change or remove row data.
	reDataChange = regexp.MustCompile(`(?is)^\s*(UPDATE\s|DELETE\b|TRUNCATE\b|MERGE\s|REPLACE\s)`)

	reDropColumn   = regexp.MustCompile(`(?is)\bDROP\s+COLUMN\s+(\S+)`)
	reDropBare     = regexp.MustCompile(`(?is)\bDROP\s+(\S+)`)
	reAddColumn    = regexp.MustCompile(`(?is)\bADD\s+(?:COLUMN\s+)?(\S+)`)
	reAddKeyword   = regexp.MustCompile(`(?is)\bADD\s+(CONSTRAINT|INDEX|KEY|PRIMARY\s+KEY|FOREIGN\s+KEY|UNIQUE)\b`)
	reRenameColumn = regexp.MustCompile(`(?is)\bRENAME\s+COLUMN\s+(\S+)`)
	reRenameTo     = regexp.MustCompile(`(?is)\bRENAME\s+(?:TO\s+)?(\S+)`)
	reAlterColumn  = regexp.MustCompile(`(?is)\b(?:ALTER\s+COLUMN|MODIFY(?:\s+COLUMN)?|CHANGE(?:\s+COLUMN)?)\s+(\S+)`)
)

// dropKeywords are the tokens after a bare ALTER … DROP that are NOT a column,
// so dropping them is a schema change, not row data loss. Anything else after a
// bare DROP (including PARTITION, which carries data) is treated as a column
// drop. COLUMN itself is handled by reDropColumn before the bare check.
var dropKeywords = map[string]bool{
	"CONSTRAINT": true, "INDEX": true, "KEY": true,
	"PRIMARY": true, "FOREIGN": true, "UNIQUE": true, "CHECK": true,
}

// Classify parses migration SQL into a closed set of operations. It is a
// statement-level DDL classifier (not a full SQL parser): it strips comments,
// splits on ';', and matches each statement's leading DDL. It handles the
// Postgres ("), MySQL (`) and SQLite quoting Atlas emits.
//
// Its purpose is safety classification, so it is deliberately fail-safe: only
// recognized additive/metadata statements are non_destructive; anything it does
// not positively recognize as safe — including UPDATE, unrecognized DROPs, and
// statements it cannot parse — classifies as data_loss so a host reviews it.
//
// The databases do not agree on where a string or a comment ends, and Classify
// does not know which one runs the SQL. It reads it as each of them does, and
// returns a reading that loses data if there is one. ClassifyFor reads it as
// one database.
func Classify(sql string) []Operation {
	_, ops := read(sql)
	return ops
}

// ClassifyFor is Classify for SQL that runs on driver: "sqlite", "postgres" or
// "mysql". Any other name is Classify.
func ClassifyFor(driver, sql string) []Operation {
	d := sqlscan.Dialect(driver)
	if !slices.Contains(sqlscan.Dialects, d) {
		return Classify(sql)
	}
	return classifyAll(d, sqlscan.Statements(d, sql))
}

// read returns the statements of sql and their operations, as the first
// database that loses data by them reads it, or else as the first one does.
func read(sql string) ([]string, []Operation) {
	var stmts []string
	var ops []Operation
	for i, d := range sqlscan.Dialects {
		s := sqlscan.Statements(d, sql)
		o := classifyAll(d, s)
		if requiresConfirmation(o) {
			return s, o
		}
		if i == 0 {
			stmts, ops = s, o
		}
	}
	return stmts, ops
}

func classifyAll(d sqlscan.Dialect, stmts []string) []Operation {
	ops := make([]Operation, 0, len(stmts))
	for _, stmt := range stmts {
		ops = append(ops, classifyStatement(d, stmt))
	}
	return ops
}

func classifyStatement(d sqlscan.Dialect, stmt string) Operation {
	switch {
	case reCreateTable.MatchString(stmt):
		return Operation{Kind: OpCreateTable, Resource: ident(reCreateTable, stmt), Safety: SafetyNonDestructive}
	case reCreateIndex.MatchString(stmt):
		return Operation{Kind: OpCreateIndex, Resource: ident(reCreateIndex, stmt), Safety: SafetyNonDestructive}
	case reCreateSafe.MatchString(stmt):
		return Operation{Kind: OpOther, Safety: SafetyNonDestructive}
	case reDropTable.MatchString(stmt):
		return Operation{Kind: OpDropTable, Resource: ident(reDropTable, stmt), Safety: SafetyDataLoss}
	case reDropIndex.MatchString(stmt):
		return Operation{Kind: OpDropIndex, Resource: ident(reDropIndex, stmt), Safety: SafetyNonDestructive}
	case reDropAny.MatchString(stmt):
		// DROP SCHEMA / DATABASE / VIEW / SEQUENCE / … — destructive by default.
		return Operation{Kind: OpOther, Safety: SafetyDataLoss}
	case reAlterTable.MatchString(stmt):
		return classifyAlter(d, stmt)
	case reDataChange.MatchString(stmt):
		return Operation{Kind: OpOther, Safety: SafetyDataLoss}
	case reSafeStmt.MatchString(stmt):
		return Operation{Kind: OpOther, Safety: SafetyNonDestructive}
	default:
		// Fail-safe: an unrecognized statement is flagged for review, not
		// silently stamped safe.
		return Operation{Kind: OpOther, Safety: SafetyDataLoss}
	}
}

// classifyAlter classifies an ALTER TABLE statement, scanning the whole body so
// a destructive action is caught even in a multi-action ALTER
// (e.g. ADD a, DROP b). Destructive actions win, then one it does not recognize.
func classifyAlter(d sqlscan.Dialect, stmt string) Operation {
	m := reAlterTable.FindStringSubmatch(stmt)
	table := clean(m[1])
	body := m[2]

	if col, ok := droppedColumn(body); ok {
		return Operation{Kind: OpDropColumn, Resource: table, Column: col, Safety: SafetyDataLoss}
	}
	if reAlterColumn.MatchString(body) {
		return Operation{Kind: OpAlterColumn, Resource: table, Column: ident(reAlterColumn, body), Safety: SafetyDataLoss}
	}
	if col, ok := alteredColumn(d, stmt, body); ok {
		return Operation{Kind: OpAlterColumn, Resource: table, Column: col, Safety: SafetyDataLoss}
	}
	if !safeAlter(d, stmt) {
		return Operation{Kind: OpOther, Resource: table, Safety: SafetyDataLoss}
	}
	if reRenameColumn.MatchString(body) {
		return Operation{Kind: OpRenameColumn, Resource: table, Column: ident(reRenameColumn, body), Safety: SafetyNonDestructive}
	}
	if reAddKeyword.MatchString(body) {
		return Operation{Kind: OpOther, Resource: table, Safety: SafetyNonDestructive}
	}
	if reAddColumn.MatchString(body) {
		return Operation{Kind: OpAddColumn, Resource: table, Column: ident(reAddColumn, body), Safety: SafetyNonDestructive}
	}
	if strings.Contains(strings.ToUpper(body), "RENAME") {
		return Operation{Kind: OpRenameTable, Resource: table, Column: ident(reRenameTo, body), Safety: SafetyNonDestructive}
	}
	// What is left is in safeAlterAction: a dropped constraint, SET (…), OWNER
	// TO, …
	return Operation{Kind: OpOther, Resource: table, Safety: SafetyNonDestructive}
}

var (
	reAlterActions = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?\S+\s+(.*)$`)
	reAlterAction  = regexp.MustCompile(`(?i)^ALTER\s`)
	reAlterBare    = regexp.MustCompile(`(?is)\bALTER\s+(\S+)`)

	// safeAlterAction is every ALTER TABLE action that keeps the rows and their
	// values, apart from the ones classifyAlter names. An action that is not
	// here needs a confirmation: TRUNCATE PARTITION, DISCARD TABLESPACE, and
	// ENGINE = …, which can be one that stores nothing.
	safeAlterAction = regexp.MustCompile(`(?is)^(?:` + strings.Join([]string{
		`(?:ADD|RENAME)\b.*`,
		`DROP\s+(?:CONSTRAINT|INDEX|KEY|PRIMARY\s+KEY|FOREIGN\s+KEY|UNIQUE|CHECK)\b.*`,
		`ALTER\s+(?:CONSTRAINT|INDEX|CHECK)\b.*`,
		// PostgreSQL
		`(?:OWNER\s+TO|CLUSTER\s+ON|VALIDATE\s+CONSTRAINT|REPLICA\s+IDENTITY|(?:NO\s+)?INHERIT|(?:NOT\s+)?OF|(?:ATTACH|DETACH)\s+PARTITION)\b.*`,
		`(?:RE)?SET\s*\(.*\)`,
		`SET\s+(?:SCHEMA|TABLESPACE|LOGGED|WITHOUT|ACCESS\s+METHOD)\b.*`,
		`(?:ENABLE|DISABLE)\s+(?:(?:REPLICA|ALWAYS)\s+)?(?:TRIGGER|RULE|ROW\s+LEVEL\s+SECURITY|KEYS)\b.*`,
		`(?:NO\s+)?FORCE\s+ROW\s+LEVEL\s+SECURITY`,
		// MySQL, where a list of table options needs no commas
		`FORCE`,
		`WITH(?:OUT)?\s+VALIDATION`,
		tableOption + `(?:\s+` + tableOption + `)*`,
	}, "|") + `)$`)
)

const tableOption = `(?:AUTO_INCREMENT|COMMENT|ROW_FORMAT|KEY_BLOCK_SIZE|STATS_\w+|ALGORITHM|LOCK|(?:DEFAULT\s+)?(?:CHARACTER\s+SET|CHARSET|COLLATE))(?:\s*=\s*|\s+)(?:\w+|''|"")`

// alterActions are the actions of an ALTER TABLE, with what is quoted emptied.
func alterActions(d sqlscan.Dialect, stmt string) []string {
	m := reAlterActions.FindStringSubmatch(sqlscan.Mask(d, stmt))
	if m == nil {
		return nil
	}
	return sqlscan.Actions(d, m[1])
}

// safeAlter reports whether every action of an ALTER TABLE is a safe one.
func safeAlter(d sqlscan.Dialect, stmt string) bool {
	actions := alterActions(d, stmt)
	for _, action := range actions {
		if !safeAlterAction.MatchString(action) {
			return false
		}
	}
	return len(actions) > 0
}

// alteredColumn returns the column of a PostgreSQL ALTER <column> action, which
// may leave out the COLUMN that reAlterColumn goes by.
func alteredColumn(d sqlscan.Dialect, stmt, body string) (string, bool) {
	if !slices.ContainsFunc(alterActions(d, stmt), func(action string) bool {
		return reAlterAction.MatchString(action) && !safeAlterAction.MatchString(action)
	}) {
		return "", false
	}
	for _, m := range reAlterBare.FindAllStringSubmatch(body, -1) {
		if col := clean(m[1]); !alterKeywords[strings.ToUpper(col)] {
			return col, true
		}
	}
	return "", false
}

// alterKeywords are the tokens after ALTER that are not a column.
var alterKeywords = map[string]bool{"CONSTRAINT": true, "INDEX": true, "CHECK": true}

// droppedColumn returns the name of a column dropped by the ALTER body, if any.
// It recognizes DROP COLUMN and a bare DROP <ident> that is not a keyword
// (CONSTRAINT / INDEX / KEY / …), and scans every DROP in the body.
func droppedColumn(body string) (string, bool) {
	if m := reDropColumn.FindStringSubmatch(body); m != nil {
		return clean(m[1]), true
	}
	for _, m := range reDropBare.FindAllStringSubmatch(body, -1) {
		if dropKeywords[strings.ToUpper(clean(m[1]))] {
			continue
		}
		return clean(m[1]), true
	}
	return "", false
}

// Statements splits migration SQL the way Classify reads it: comments
// stripped, split on ';', trimmed, empty statements dropped. Classify returns
// one Operation per element, in the same order.
func Statements(sql string) []string {
	stmts, _ := read(sql)
	return stmts
}

// StatementsFor is Statements the way ClassifyFor reads the SQL.
func StatementsFor(driver, sql string) []string {
	d := sqlscan.Dialect(driver)
	if !slices.Contains(sqlscan.Dialects, d) {
		return Statements(sql)
	}
	return sqlscan.Statements(d, sql)
}

// ident returns the cleaned first captured identifier of re against s.
func ident(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return clean(m[1])
}

// clean strips quoting ("`[]), a trailing "(", and any schema prefix from an
// identifier token.
func clean(tok string) string {
	tok = strings.TrimSpace(tok)
	tok = strings.TrimSuffix(tok, "(")
	if i := strings.LastIndexAny(tok, ".") + 1; i > 0 && i < len(tok) {
		// keep the part after a schema/table qualifier only when it is not
		// itself quoted away below
		tok = tok[i:]
	}
	tok = strings.Trim(tok, "\"`[]")
	return tok
}
