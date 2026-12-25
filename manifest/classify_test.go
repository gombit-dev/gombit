package manifest

import (
	"slices"
	"testing"
)

func TestClassifySingleStatements(t *testing.T) {
	tests := map[string]struct {
		sql  string
		want Operation
	}{
		"postgres create table": {
			`CREATE TABLE "users" ("id" bigserial NOT NULL, PRIMARY KEY ("id"));`,
			Operation{Kind: OpCreateTable, Resource: "users", Safety: SafetyNonDestructive},
		},
		"mysql create table backticks": {
			"CREATE TABLE `users` (`id` bigint NOT NULL);",
			Operation{Kind: OpCreateTable, Resource: "users", Safety: SafetyNonDestructive},
		},
		"create unique index": {
			`CREATE UNIQUE INDEX "idx_users_email" ON "users" ("email");`,
			Operation{Kind: OpCreateIndex, Resource: "idx_users_email", Safety: SafetyNonDestructive},
		},
		"drop table is data loss": {
			`DROP TABLE "customers";`,
			Operation{Kind: OpDropTable, Resource: "customers", Safety: SafetyDataLoss},
		},
		"drop index is not data loss": {
			`DROP INDEX "idx_users_email";`,
			Operation{Kind: OpDropIndex, Resource: "idx_users_email", Safety: SafetyNonDestructive},
		},
		"postgres drop column is data loss": {
			`ALTER TABLE "customers" DROP COLUMN "legacy_code";`,
			Operation{Kind: OpDropColumn, Resource: "customers", Column: "legacy_code", Safety: SafetyDataLoss},
		},
		"mysql drop column backticks": {
			"ALTER TABLE `customers` DROP COLUMN `legacy_code`;",
			Operation{Kind: OpDropColumn, Resource: "customers", Column: "legacy_code", Safety: SafetyDataLoss},
		},
		"mysql bare drop column": {
			"ALTER TABLE `customers` DROP `legacy_code`;",
			Operation{Kind: OpDropColumn, Resource: "customers", Column: "legacy_code", Safety: SafetyDataLoss},
		},
		"add column is safe": {
			`ALTER TABLE "customers" ADD COLUMN "note" text NOT NULL DEFAULT '';`,
			Operation{Kind: OpAddColumn, Resource: "customers", Column: "note", Safety: SafetyNonDestructive},
		},
		"alter column is data loss (conservative)": {
			`ALTER TABLE "customers" ALTER COLUMN "code" TYPE integer;`,
			Operation{Kind: OpAlterColumn, Resource: "customers", Column: "code", Safety: SafetyDataLoss},
		},
		"mysql modify column is data loss": {
			"ALTER TABLE `customers` MODIFY COLUMN `code` int;",
			Operation{Kind: OpAlterColumn, Resource: "customers", Column: "code", Safety: SafetyDataLoss},
		},
		"rename column is safe": {
			`ALTER TABLE "customers" RENAME COLUMN "code" TO "ref";`,
			Operation{Kind: OpRenameColumn, Resource: "customers", Column: "code", Safety: SafetyNonDestructive},
		},
		"drop constraint is not row data loss": {
			`ALTER TABLE "customers" DROP CONSTRAINT "fk_customers_owner";`,
			Operation{Kind: OpOther, Resource: "customers", Safety: SafetyNonDestructive},
		},
		"delete from is data loss": {
			`DELETE FROM "customers" WHERE "legacy" = true;`,
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
		"mysql multi-table delete is data loss": {
			"DELETE c FROM `customers` c JOIN `orders` o ON c.id = o.cid;",
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
		"update is data loss (conservative)": {
			`UPDATE "customers" SET "status" = 'x';`,
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
		"truncate is data loss": {
			`TRUNCATE "customers";`,
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
		"drop schema cascade is data loss": {
			`DROP SCHEMA "legacy" CASCADE;`,
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
		"drop database is data loss": {
			`DROP DATABASE "app";`,
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
		"insert is safe other": {
			`INSERT INTO "customers" ("name") VALUES ('a');`,
			Operation{Kind: OpOther, Safety: SafetyNonDestructive},
		},
		"create view is safe other": {
			`CREATE VIEW "active" AS SELECT * FROM "customers";`,
			Operation{Kind: OpOther, Safety: SafetyNonDestructive},
		},
		"unrecognized statement is data loss (fail-safe)": {
			`SOMETHING WEIRD HERE;`,
			Operation{Kind: OpOther, Safety: SafetyDataLoss},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ops := Classify(tc.sql)
			if len(ops) != 1 {
				t.Fatalf("Classify() = %d ops, want 1: %+v", len(ops), ops)
			}
			if ops[0] != tc.want {
				t.Fatalf("Classify() = %+v, want %+v", ops[0], tc.want)
			}
		})
	}
}

// TestClassifyInsertThatOverwrites is issue #704: an upsert loses the values
// the row had, like REPLACE.
func TestClassifyInsertThatOverwrites(t *testing.T) {
	for sql, want := range map[string]Safety{
		"INSERT OR REPLACE INTO users (id, name) VALUES (1, 'admin')":                                                  SafetyDataLoss,
		"insert or\n replace into users (id) values (1)":                                                               SafetyDataLoss,
		"INSERT INTO users (id, name) VALUES (1, 'a') ON CONFLICT (id) DO UPDATE SET name = excluded.name":             SafetyDataLoss,
		"INSERT INTO users (id) VALUES (1) ON CONFLICT (id) DO NOTHING ON CONFLICT (name) DO UPDATE SET id = 2":        SafetyDataLoss,
		"INSERT INTO users (name) VALUES ('it''s') ON CONFLICT (id) WHERE id > 0\nDO\nUPDATE SET name = excluded.name": SafetyDataLoss,
		"INSERT INTO `users` (`id`) VALUES (1) ON DUPLICATE KEY UPDATE `name` = VALUES(`name`)":                        SafetyDataLoss,
		"INSERT LOW_PRIORITY users VALUES (1) ON DUPLICATE KEY UPDATE id = 1":                                          SafetyDataLoss,

		"INSERT OR IGNORE INTO users (id) VALUES (1)":                          SafetyNonDestructive,
		"INSERT IGNORE INTO users (id) VALUES (1)":                             SafetyNonDestructive,
		"INSERT INTO users (id) VALUES (1) ON CONFLICT DO NOTHING":             SafetyNonDestructive,
		"INSERT INTO notes (body) VALUES ('on conflict (id) do update')":       SafetyNonDestructive,
		"INSERT INTO notes (body) VALUES ('x; ON DUPLICATE KEY UPDATE a = 1')": SafetyNonDestructive,
		"INSERT INTO notes (body) SELECT name FROM users":                      SafetyNonDestructive,
	} {
		if ops := Classify(sql); len(ops) != 1 || ops[0] != (Operation{Kind: OpOther, Safety: want}) {
			t.Errorf("Classify(%q) = %+v, want one %s", sql, ops, want)
		}
	}
}

func TestClassifyStripsCommentsAndOrders(t *testing.T) {
	sql := `-- Create "users" table
CREATE TABLE "users" ("id" bigserial NOT NULL, PRIMARY KEY ("id"));
-- Create index "idx_users_email" to table: "users"
CREATE UNIQUE INDEX "idx_users_email" ON "users" ("email");`

	ops := Classify(sql)
	if len(ops) != 2 {
		t.Fatalf("Classify() = %d ops, want 2: %+v", len(ops), ops)
	}
	if ops[0].Kind != OpCreateTable || ops[1].Kind != OpCreateIndex {
		t.Fatalf("Classify() kinds = %s, %s; want create_table, create_index", ops[0].Kind, ops[1].Kind)
	}
}

// SQLite often can't drop a column in place; Atlas rewrites it as a table
// rebuild (new table, copy, drop old, rename). The old-table DROP still
// classifies as data loss, so the classifier stays safe-by-default even when
// the DDL differs by driver.
func TestClassifySQLiteRebuildFlagsDataLoss(t *testing.T) {
	sql := `CREATE TABLE ` + "`new_customers`" + ` (` + "`id`" + ` integer NOT NULL);
INSERT INTO ` + "`new_customers`" + ` (` + "`id`" + `) SELECT ` + "`id`" + ` FROM ` + "`customers`" + `;
DROP TABLE ` + "`customers`" + `;
ALTER TABLE ` + "`new_customers`" + ` RENAME TO ` + "`customers`" + `;`

	if !requiresConfirmation(Classify(sql)) {
		t.Fatalf("SQLite rebuild not flagged as requiring confirmation: %+v", Classify(sql))
	}
}

func TestClassifyMultiActionAlterInOneStatementFlagsDrop(t *testing.T) {
	// A single ALTER that adds one column and drops another must surface the
	// drop, even though the ADD comes first.
	ops := Classify(`ALTER TABLE "customers" ADD COLUMN "note" text, DROP COLUMN "legacy_code";`)
	if len(ops) != 1 {
		t.Fatalf("Classify() = %d ops, want 1: %+v", len(ops), ops)
	}
	if ops[0].Kind != OpDropColumn || ops[0].Safety != SafetyDataLoss {
		t.Fatalf("Classify() = %+v, want drop_column/data_loss", ops[0])
	}
}

func TestClassifyMysqlMultiActionAlterBareDrop(t *testing.T) {
	ops := Classify("ALTER TABLE `customers` ADD `note` text, DROP `legacy_code`;")
	if len(ops) != 1 || ops[0].Kind != OpDropColumn || ops[0].Safety != SafetyDataLoss {
		t.Fatalf("Classify() = %+v, want drop_column/data_loss", ops)
	}
}

func TestClassifyAlterDropConstraintIsNotDataLoss(t *testing.T) {
	ops := Classify(`ALTER TABLE "customers" DROP CONSTRAINT "fk_owner";`)
	if len(ops) != 1 || ops[0].Safety != SafetyNonDestructive {
		t.Fatalf("Classify() = %+v, want non_destructive", ops)
	}
}

// TestClassifyFindsStatementsBehindQuotesAndComments: every one of these has a
// DELETE, by the quoting rules of the drivers it names. Verify does not know the
// driver, so Classify has to find all of them.
func TestClassifyFindsStatementsBehindQuotesAndComments(t *testing.T) {
	all := []string{"sqlite", "mysql", "postgres"}
	for name, tc := range map[string]struct {
		sql     string
		drivers []string
	}{
		"dashes in a string":            {"INSERT INTO n (b) VALUES ('--'); DELETE FROM users;", all},
		"dashes in a string, next line": {"INSERT INTO n (b) VALUES ('separator', '--');\nDELETE FROM users;\n", all},
		"dashes in a default":           {"ALTER TABLE n ADD COLUMN sep text DEFAULT '--'; DELETE FROM users;", all},
		"dashes after a doubled quote":  {"INSERT INTO n (b) VALUES ('it''s --'); DELETE FROM users;", all},
		"dashes in an identifier":       {`CREATE TABLE q ("a--b" text); DELETE FROM users;`, all},
		"dashes in backticks":           {"CREATE TABLE q (`a--b` text); DELETE FROM users;", []string{"sqlite", "mysql"}},
		"comment opened in a string":    {"INSERT INTO n (b) VALUES ('/*'); DELETE FROM users; INSERT INTO n (b) VALUES ('*/');", all},
		"quote in a line comment":       {"INSERT INTO n (b) VALUES (1) -- it's\n; DELETE FROM users;", all},
		"quote in a block comment":      {"INSERT INTO n (b) VALUES (1) /* it's */; DELETE FROM users;", all},
		"block comment in front":        {"/* a ; b */ DELETE FROM users;", all},
		"backslash at the end":          {`INSERT INTO n (b) VALUES ('a\'); DELETE FROM users; -- ');`, []string{"sqlite", "postgres"}},
		"escaped quote":                 {`INSERT INTO n (b) VALUES ('a\'); -- '); DELETE FROM users;`, []string{"mysql"}},
		"escaped quote in E''":          {`INSERT INTO n (b) VALUES (E'a\' -- '); DELETE FROM users;`, []string{"postgres", "mysql"}},
		"subtraction":                   {"SET @n = 5--1; DELETE FROM users;", []string{"mysql"}},
		"quote in a hash comment":       {"INSERT INTO n (b) VALUES (1) # it's\n; DELETE FROM users;", []string{"mysql"}},
		"executable comment":            {"INSERT INTO n (b) VALUES (1); /*!50003 DELETE FROM users */;", []string{"mysql"}},
		"dashes in a dollar quote":      {"COMMENT ON TABLE n IS $$ -- $$; DELETE FROM users;", []string{"postgres"}},
		"quote in a tagged dollar":      {"COMMENT ON TABLE n IS $x$ it's $$ $x$; DELETE FROM users;", []string{"postgres"}},
		"custom delimiter":              {"-- atlas:delimiter \\n\\n\n\nINSERT INTO n (b) VALUES (1)\n\nDELETE FROM users\n", all},
		"custom delimiter, a comment":   {"-- atlas:delimiter -- end\n\nINSERT INTO n (b) VALUES (1)\n-- end\nDELETE FROM users\n-- end\n", all},
	} {
		t.Run(name, func(t *testing.T) {
			finds := func(stmts []string, ops []Operation) bool {
				i := slices.Index(stmts, "DELETE FROM users")
				return len(stmts) == len(ops) && i >= 0 && ops[i].Safety == SafetyDataLoss
			}
			if stmts, ops := Statements(tc.sql), Classify(tc.sql); !finds(stmts, ops) {
				t.Errorf("Classify() = %+v for %q, want the DELETE", ops, stmts)
			}
			for _, driver := range tc.drivers {
				if stmts, ops := StatementsFor(driver, tc.sql), ClassifyFor(driver, tc.sql); !finds(stmts, ops) {
					t.Errorf("ClassifyFor(%s) = %+v for %q, want the DELETE", driver, ops, stmts)
				}
			}
		})
	}
}

// TestClassifyIgnoresWhatDoesNotRun: SQL in a comment or a string is not run.
func TestClassifyIgnoresWhatDoesNotRun(t *testing.T) {
	for _, sql := range []string{
		"-- DELETE FROM users;\nCREATE TABLE a (id integer);",
		"/* DELETE FROM users; */ CREATE TABLE a (id integer);",
		"CREATE TABLE a (id integer /* the ; id */);",
		"INSERT INTO n (b) VALUES ('; DELETE FROM users;');",
	} {
		if ops := Classify(sql); len(ops) != 1 || ops[0].Safety != SafetyNonDestructive {
			t.Errorf("Classify(%q) = %+v, want one non_destructive", sql, ops)
		}
	}
	function := "CREATE FUNCTION f() RETURNS trigger AS $$ BEGIN DELETE FROM users; RETURN NEW; END $$ LANGUAGE plpgsql;"
	if ops := ClassifyFor("postgres", function); len(ops) != 1 || ops[0].Safety != SafetyNonDestructive {
		t.Errorf("ClassifyFor(postgres) = %+v, want the function alone", ops)
	}
	if !requiresConfirmation(Classify(function)) {
		t.Error("Classify() trusts a body that another database would run")
	}
}

func TestClassifyAlterActions(t *testing.T) {
	for _, tc := range []struct {
		body string
		want Operation
	}{
		{"TRUNCATE PARTITION p0", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"DISCARD TABLESPACE", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"EXCHANGE PARTITION p0 WITH TABLE u", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"ENGINE = BLACKHOLE", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"COMMENT = 'x' ENGINE = BLACKHOLE", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"COMMENT = 'x'ENGINE = BLACKHOLE", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"CONVERT TO CHARACTER SET latin1", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"SET UNLOGGED", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"ADD COLUMN a int, ENGINE = MEMORY", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"ADD COLUMN a text DEFAULT 'x, y', TRUNCATE PARTITION p0", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{`ALTER "code" TYPE integer`, Operation{Kind: OpAlterColumn, Column: "code", Safety: SafetyDataLoss}},
		{`ALTER CONSTRAINT c DEFERRABLE, ALTER code TYPE integer`, Operation{Kind: OpAlterColumn, Column: "code", Safety: SafetyDataLoss}},

		// KEY and INDEX can be the name of a column.
		{"DROP key", Operation{Kind: OpDropColumn, Column: "key", Safety: SafetyDataLoss}},
		{"DROP KEY CASCADE", Operation{Kind: OpDropColumn, Column: "KEY", Safety: SafetyDataLoss}},
		{"DROP index RESTRICT", Operation{Kind: OpDropColumn, Column: "index", Safety: SafetyDataLoss}},
		{`DROP "key"`, Operation{Kind: OpDropColumn, Column: "key", Safety: SafetyDataLoss}},
		{"DROP CONSTRAINT c, DROP index", Operation{Kind: OpDropColumn, Column: "index", Safety: SafetyDataLoss}},
		{"DROP IF EXISTS key", Operation{Kind: OpDropColumn, Column: "IF", Safety: SafetyDataLoss}},
		{"ALTER index TYPE smallint", Operation{Kind: OpAlterColumn, Column: "index", Safety: SafetyDataLoss}},
		{"ALTER key SET DEFAULT 1", Operation{Kind: OpAlterColumn, Column: "key", Safety: SafetyDataLoss}},

		// What ALTER COLUMN drops is an attribute of the column (#736).
		{`ALTER COLUMN "email" DROP NOT NULL`, Operation{Kind: OpAlterColumn, Column: "email", Safety: SafetyNonDestructive}},
		{`ALTER COLUMN "email" DROP DEFAULT`, Operation{Kind: OpAlterColumn, Column: "email", Safety: SafetyNonDestructive}},
		{"ALTER COLUMN `email` DROP DEFAULT", Operation{Kind: OpAlterColumn, Column: "email", Safety: SafetyNonDestructive}},
		{`alter "first name" drop  not  null`, Operation{Kind: OpAlterColumn, Column: "first name", Safety: SafetyNonDestructive}},
		{"ALTER key DROP DEFAULT", Operation{Kind: OpAlterColumn, Column: "key", Safety: SafetyNonDestructive}},
		{"ALTER COLUMN a DROP NOT NULL, ALTER COLUMN b DROP DEFAULT", Operation{Kind: OpAlterColumn, Column: "a", Safety: SafetyNonDestructive}},
		{"ADD COLUMN c int, ALTER COLUMN a DROP NOT NULL", Operation{Kind: OpAlterColumn, Column: "a", Safety: SafetyNonDestructive}},
		{"ALTER COLUMN a DROP NOT NULL, ALTER COLUMN b TYPE integer", Operation{Kind: OpAlterColumn, Column: "b", Safety: SafetyDataLoss}},
		{"ALTER COLUMN a DROP NOT NULL, ALTER COLUMN a TYPE integer", Operation{Kind: OpAlterColumn, Column: "a", Safety: SafetyDataLoss}},
		{"ALTER COLUMN a DROP NOT NULL, DROP COLUMN b", Operation{Kind: OpDropColumn, Column: "b", Safety: SafetyDataLoss}},
		{"ALTER COLUMN a DROP DEFAULT, DROP b", Operation{Kind: OpDropColumn, Column: "b", Safety: SafetyDataLoss}},
		{"ALTER COLUMN a DROP DEFAULT, TRUNCATE PARTITION p0", Operation{Kind: OpOther, Safety: SafetyDataLoss}},
		{"ALTER COLUMN a DROP IDENTITY IF EXISTS", Operation{Kind: OpAlterColumn, Column: "a", Safety: SafetyDataLoss}},
		{"ALTER COLUMN a DROP EXPRESSION", Operation{Kind: OpAlterColumn, Column: "a", Safety: SafetyDataLoss}},
		{"DROP identity", Operation{Kind: OpDropColumn, Column: "identity", Safety: SafetyDataLoss}},
		{"DROP COLUMN expression", Operation{Kind: OpDropColumn, Column: "expression", Safety: SafetyDataLoss}},
		{"ADD COLUMN a text DEFAULT 'ALTER b DROP DEFAULT', DROP identity", Operation{Kind: OpDropColumn, Column: "identity", Safety: SafetyDataLoss}},
		{"ALTER COLUMN a SET DEFAULT 'x', ALTER COLUMN b DROP DEFAULT", Operation{Kind: OpAlterColumn, Column: "a", Safety: SafetyDataLoss}},

		{"DROP KEY k", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"DROP INDEX i, DROP FOREIGN KEY fk, DROP CHECK c", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"DROP CONSTRAINT IF EXISTS c CASCADE", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ALTER CHECK c NOT ENFORCED", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"COMMENT = 'change of address; drop it'", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ADD COLUMN a text DEFAULT 'drop off'", Operation{Kind: OpAddColumn, Column: "a", Safety: SafetyNonDestructive}},
		{"ADD COLUMN a text DEFAULT 'TRUNCATE, it', ADD COLUMN b int", Operation{Kind: OpAddColumn, Column: "a", Safety: SafetyNonDestructive}},
		{"ADD (a int, b int)", Operation{Kind: OpAddColumn, Column: "(a", Safety: SafetyNonDestructive}},
		{"ADD CONSTRAINT c CHECK (a > 0) NOT VALID", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"VALIDATE CONSTRAINT c", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ALTER CONSTRAINT c DEFERRABLE", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ALTER INDEX i INVISIBLE", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"DROP PRIMARY KEY, ADD PRIMARY KEY (id)", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"OWNER TO app", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"SET (fillfactor = 70, autovacuum_enabled = false)", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"SET SCHEMA archive", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ENABLE ROW LEVEL SECURITY", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ENABLE ALWAYS TRIGGER tr", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"REPLICA IDENTITY FULL", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"ATTACH PARTITION p FOR VALUES FROM (1) TO (2)", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"COMMENT = 'the users' AUTO_INCREMENT 100", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
		{"DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci", Operation{Kind: OpOther, Safety: SafetyNonDestructive}},
	} {
		tc.want.Resource = "users"
		if ops := Classify("ALTER TABLE users " + tc.body + ";"); len(ops) != 1 || ops[0] != tc.want {
			t.Errorf("Classify(ALTER TABLE users %s) = %+v, want %+v", tc.body, ops, tc.want)
		}
	}
	for _, sql := range []string{
		`ALTER TABLE ONLY "users" ADD CONSTRAINT "c" UNIQUE ("a");`,
		`ALTER TABLE IF EXISTS ONLY "public"."users" ADD COLUMN "a" text;`,
		`ALTER TABLE IF EXISTS ONLY "public"."users" ALTER COLUMN "a" DROP NOT NULL;`,
	} {
		if requiresConfirmation(Classify(sql)) {
			t.Errorf("Classify(%s) = %+v, want no data loss", sql, Classify(sql))
		}
	}
	if ops := ClassifyFor("mysql", "ALTER TABLE `my users` ADD COLUMN `a, b` text;"); requiresConfirmation(ops) {
		t.Errorf("ClassifyFor(mysql) = %+v, want no data loss", ops)
	}
}
