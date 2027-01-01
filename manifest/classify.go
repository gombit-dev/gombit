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
	// An INSERT that overwrites the row that is there: SQLite's INSERT OR
	// REPLACE, ON CONFLICT … DO UPDATE, and MySQL's ON DUPLICATE KEY UPDATE.
	reInsert     = regexp.MustCompile(`(?is)^\s*INSERT\b`)
	reOverwrites = regexp.MustCompile(`(?is)^\s*INSERT\s+OR\s+(?:REPLACE|UPDATE)\b|\bDO\s+UPDATE\b|\bON\s+DUPLICATE\s+KEY\s+UPDATE\b`)

	reDropColumn   = regexp.MustCompile(`(?is)\bDROP\s+COLUMN\s+(\S+)`)
	reDropBare     = regexp.MustCompile(`(?is)\bDROP\s+(\S+)`)
	reAddColumn    = regexp.MustCompile(`(?is)\bADD\s+(?:COLUMN\s+)?(\S+)`)
	reAddKeyword   = regexp.MustCompile(`(?is)\bADD\s+(CONSTRAINT|INDEX|KEY|PRIMARY\s+KEY|FOREIGN\s+KEY|UNIQUE)\b`)
	reRenameColumn = regexp.MustCompile(`(?is)\bRENAME\s+COLUMN\s+(\S+)`)
	reRenameTo     = regexp.MustCompile(`(?is)\bRENAME\s+(?:TO\s+)?(\S+)`)
	reAlterColumn  = regexp.MustCompile(`(?is)\b(?:ALTER\s+COLUMN|MODIFY(?:\s+COLUMN)?|CHANGE(?:\s+COLUMN)?)\s+(\S+)`)
)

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
	case reDataChange.MatchString(stmt), overwrites(d, stmt):
		return Operation{Kind: OpOther, Safety: SafetyDataLoss}
	case reSafeStmt.MatchString(stmt):
		return Operation{Kind: OpOther, Safety: SafetyNonDestructive}
	default:
		// Fail-safe: an unrecognized statement is flagged for review, not
		// silently stamped safe.
		return Operation{Kind: OpOther, Safety: SafetyDataLoss}
	}
}

// overwrites reports whether stmt is an INSERT that can overwrite a row. The
// clause that does may be in a string too, where it says nothing.
func overwrites(d sqlscan.Dialect, stmt string) bool {
	return reInsert.MatchString(stmt) && reOverwrites.MatchString(sqlscan.Mask(d, stmt))
}

// classifyAlter classifies an ALTER TABLE statement, scanning the whole body so
// a destructive action is caught even in a multi-action ALTER
// (e.g. ADD a, DROP b). Destructive actions win, then one it does not recognize.
func classifyAlter(d sqlscan.Dialect, stmt string) Operation {
	m := reAlterTable.FindStringSubmatch(stmt)
	table := clean(m[1])
	body := m[2]

	// What a string says is not an action, so that is looked for without the
	// strings, and only the name is read from the statement as it is.
	masked := sqlscan.Mask(d, stmt)
	actions := ""
	if m := reAlterTable.FindStringSubmatch(masked); m != nil {
		actions = m[2]
	}
	// DROP NOT NULL after ALTER COLUMN drops no column.
	if _, ok := droppedColumn(withoutAttributeDrops(actions)); ok {
		col, _ := droppedColumn(withoutAttributeDrops(body))
		return Operation{Kind: OpDropColumn, Resource: table, Column: col, Safety: SafetyDataLoss}
	}
	if _, ok := alteredColumn(reRelaxColumn.ReplaceAllString(actions, "")); ok {
		col, _ := alteredColumn(reRelaxColumn.ReplaceAllString(body, ""))
		return Operation{Kind: OpAlterColumn, Resource: table, Column: col, Safety: SafetyDataLoss}
	}
	if !safeAlter(d, masked) {
		return Operation{Kind: OpOther, Resource: table, Safety: SafetyDataLoss}
	}
	if reRelaxColumn.MatchString(actions) {
		return Operation{Kind: OpAlterColumn, Resource: table, Column: ident(reRelaxColumn, body), Safety: SafetyNonDestructive}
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

// alterColumnDrop is an ALTER [COLUMN] <column> DROP, up to what it drops: an
// attribute of the column, never the column.
const alterColumnDrop = `(?is)\bALTER\s+(?:COLUMN\s+)?("[^"]*"|` + "`[^`]*`" + `|[^\s,]+)\s+DROP\s+`

var (
	reDropAttribute = regexp.MustCompile(alterColumnDrop + `(?:NOT\s+NULL|DEFAULT|IDENTITY|EXPRESSION)\b`)
	// The ones that change no value: the column takes more than it did, or
	// later rows get no default.
	reRelaxColumn = regexp.MustCompile(alterColumnDrop + `(?:NOT\s+NULL|DEFAULT)\b`)

	reAlterActions = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?\S+\s+(.*)$`)
	reAlterBare    = regexp.MustCompile(`(?is)\bALTER\s+(\S+)`)

	// Actions on a constraint or an index. The word alone does not say so: KEY
	// and INDEX can be the name of a column, which DROP key drops on PostgreSQL
	// and SQLite. An action on a constraint or an index names it.
	reDropNamed   = regexp.MustCompile(`(?is)^DROP\s+(?:CONSTRAINT|INDEX|KEY|FOREIGN\s+KEY|UNIQUE|CHECK)\s+(?:IF\s+EXISTS\s+)?([^\s,]+)`)
	reDropPrimary = regexp.MustCompile(`(?is)^DROP\s+PRIMARY\s+KEY\b`)
	reAlterNamed  = regexp.MustCompile(`(?is)^ALTER\s+(?:(?:CONSTRAINT|CHECK)\s+[^\s,]+|INDEX\s+([^\s,]+)\s+(?:IN)?VISIBLE\b)`)

	// safeAlterAction is every other ALTER TABLE action that keeps the rows and
	// their values. An action that is not here needs a confirmation: TRUNCATE
	// PARTITION, DISCARD TABLESPACE, and ENGINE = …, which can be one that
	// stores nothing.
	safeAlterAction = regexp.MustCompile(`(?is)^(?:` + strings.Join([]string{
		`(?:ADD|RENAME)\b.*`,
		`ALTER\s+(?:COLUMN\s+)?\S+\s+DROP\s+(?:NOT\s+NULL|DEFAULT)`,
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

// safeAlter reports whether every action of an ALTER TABLE, given with what is
// quoted emptied, is a safe one.
func safeAlter(d sqlscan.Dialect, masked string) bool {
	m := reAlterActions.FindStringSubmatch(masked)
	if m == nil {
		return false
	}
	actions := sqlscan.Actions(d, m[1])
	for _, action := range actions {
		if !safeAlterAction.MatchString(action) && !onConstraintOrIndex(action) {
			return false
		}
	}
	return len(actions) > 0
}

// onConstraintOrIndex reports whether s starts with a DROP or an ALTER of a
// constraint or an index, not of a column.
func onConstraintOrIndex(s string) bool {
	if m := reDropNamed.FindStringSubmatch(s); m != nil {
		// DROP key CASCADE is the column.
		name := strings.ToUpper(m[1])
		return name != "CASCADE" && name != "RESTRICT"
	}
	if m := reAlterNamed.FindStringSubmatch(s); m != nil {
		// ALTER index TYPE visible is the column, and a type of that name.
		return !strings.EqualFold(m[1], "TYPE")
	}
	return reDropPrimary.MatchString(s)
}

// droppedColumn returns the name of a column dropped by the ALTER body, if any.
// It recognizes DROP COLUMN and a bare DROP <ident> that is not of a constraint
// or an index, and scans every DROP in the body. PARTITION, which carries data,
// counts as a column.
func droppedColumn(body string) (string, bool) {
	if m := reDropColumn.FindStringSubmatch(body); m != nil {
		return clean(m[1]), true
	}
	return bareColumn(reDropBare, body)
}

// withoutAttributeDrops leaves the DROP out of each ALTER COLUMN … DROP NOT
// NULL and the like, so that no DROP is left but those of a column, a
// constraint or an index.
func withoutAttributeDrops(body string) string {
	return reDropAttribute.ReplaceAllString(body, "ALTER COLUMN ${1}")
}

// alteredColumn returns the name of a column changed by the ALTER body, if any.
// PostgreSQL's ALTER <column> may leave out the COLUMN.
func alteredColumn(body string) (string, bool) {
	if reAlterColumn.MatchString(body) {
		return ident(reAlterColumn, body), true
	}
	return bareColumn(reAlterBare, body)
}

func bareColumn(re *regexp.Regexp, body string) (string, bool) {
	for _, m := range re.FindAllStringSubmatchIndex(body, -1) {
		if !onConstraintOrIndex(body[m[0]:]) {
			return clean(body[m[2]:m[3]]), true
		}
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
