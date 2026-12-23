package sqlscan

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Each want is a statement Split must return whole; the source is the wants
// joined by ";\n".
func TestSplitKeepsStatementsWhole(t *testing.T) {
	const last = "SELECT 'last'"
	for _, c := range []struct {
		name     string
		dialects []Dialect
		stmt     string
	}{
		{"string", Dialects, `INSERT INTO t VALUES ('a;b')`},
		{"doubled quote", Dialects, `INSERT INTO t VALUES ('it''s; ok')`},
		{"quoted name", Dialects, `SELECT "a;b" FROM t`},
		{"line comment", Dialects, "SELECT 1 -- skip; me\n + 1"},
		{"block comment", Dialects, "SELECT 1 /* skip; ' me */ + 1"},
		{"leading comment", Dialects, "-- it's; here\nSELECT 1"},
		{"backtick", []Dialect{MySQL, SQLite}, "SELECT `a;b` FROM t"},
		{"bracket", []Dialect{SQLite}, "SELECT [a;b] FROM t"},
		{"backslash is no escape", []Dialect{SQLite, Postgres}, `SELECT 'a\'`},
		{"names like keywords", Dialects, "SELECT begin, t.end FROM t WHERE x = CASE WHEN 1 = 1 THEN 1 ELSE 2 END"},
		{"a table named trigger", Dialects, `CREATE TABLE event (begin integer, trigger integer)`},

		{"backslash", []Dialect{MySQL}, `INSERT INTO t VALUES ('it\'s here; really', "say \"hi;\"")`},
		{"hash comment", []Dialect{MySQL}, "SELECT 1 # don't; do this\n + 1"},
		{"two minuses", []Dialect{MySQL}, "SELECT 5--1"},
		{"escape string", []Dialect{Postgres}, `SELECT E'a\';b'`},
		{"nested comment", []Dialect{Postgres}, `SELECT 1 /* a /* b */ c; */ + 1`},
		{"dollar quote", []Dialect{Postgres}, "CREATE FUNCTION f() RETURNS int LANGUAGE plpgsql AS $f$\nBEGIN\n  RETURN 1; -- $$;\nEND;\n$f$"},
		{"rule", []Dialect{Postgres}, `CREATE RULE r AS ON DELETE TO t DO ALSO (DELETE FROM a; DELETE FROM b;)`},
		{"begin atomic", []Dialect{Postgres}, `CREATE OR REPLACE FUNCTION f(a int) RETURNS int LANGUAGE sql
BEGIN ATOMIC
  SELECT CASE WHEN a > 1 THEN 1 ELSE 2 END;
  SELECT (a);
END`},

		{"array", []Dialect{Postgres}, `CREATE FUNCTION f(a int, t text[]) RETURNS text LANGUAGE sql BEGIN ATOMIC
  SELECT 1;
  SELECT CASE WHEN a = 1 THEN t[1] ELSE t[2] END, CASE WHEN a = 1 THEN 1. ELSE 2. END;
END`},
		{"a column named mod", []Dialect{SQLite}, `CREATE TRIGGER x AFTER INSERT ON t BEGIN SELECT CASE 1 WHEN 2 THEN end ELSE mod END; SELECT 2; END`},

		{"trigger", []Dialect{SQLite}, `CREATE TRIGGER orders_audit AFTER INSERT ON orders
BEGIN
  INSERT INTO audit (order_id) VALUES (NEW.id);
  UPDATE audit SET order_id = order_id;
END`},
		{"trigger with cases", []Dialect{SQLite}, `create temp trigger if not exists x after update of "end" on orders
for each row when case when new.id > 1 then 1 else 0 end begin
  select case when new.id < 0 then raise(abort, 'no; never') end; -- it's; END;
  update audit set order_id = case new.id when 1 then 2 end;
end`},
		{"trigger", []Dialect{MySQL}, `CREATE DEFINER='root'@'%' TRIGGER x BEFORE INSERT ON orders FOR EACH ROW
BEGIN
  IF NEW.a > IF(1 > 2, 3, 4) THEN SET NEW.a = 1; ELSEIF NEW.a THEN SET NEW.a = 2; ELSE SET NEW.a = 3; END IF;
  SET NEW.a = CASE WHEN NEW.a = 1 THEN 2 ELSE 3 END;
END`},
		{"trigger of one IF", []Dialect{MySQL}, `CREATE TRIGGER x BEFORE INSERT ON t FOR EACH ROW IF NEW.a < 0 THEN SET NEW.a = 0; END IF`},
		{"trigger of one CASE", []Dialect{MySQL}, `CREATE TRIGGER x BEFORE INSERT ON a FOR EACH ROW CASE NEW.id WHEN 1 THEN SET NEW.id = 2; ELSE SET NEW.id = 3; END CASE`},
		{"procedure of one CASE", []Dialect{MySQL}, `CREATE PROCEDURE p(n INT) CASE n WHEN 1 THEN SELECT 1; ELSE SELECT 2; END CASE`},
		{"handler of one CASE", []Dialect{MySQL}, `CREATE PROCEDURE p(n INT) BEGIN DECLARE EXIT HANDLER FOR SQLEXCEPTION CASE n WHEN 1 THEN SELECT 1; ELSE SELECT 2; END CASE; SELECT 3; END`},
		{"trigger of one SET", []Dialect{MySQL}, `CREATE TRIGGER x BEFORE INSERT ON t FOR EACH ROW SET NEW.a = IF(NEW.a < 0, 0, 1), NEW.begin = 1`},
		{"procedure", []Dialect{MySQL}, `CREATE PROCEDURE IF NOT EXISTS p(IN n INT)
main: BEGIN
  DECLARE i INT DEFAULT 1.;
  DECLARE CONTINUE HANDLER FOR NOT FOUND BEGIN END;
  DECLARE EXIT HANDLER FOR SQLSTATE '23000' BEGIN ROLLBACK; END;
  DROP TABLE IF EXISTS z;
  l: LOOP SET i = i + 1; IF i > n THEN LEAVE l; END IF; END LOOP l;
  WHILE i > 0 DO SET i = i - 1; END WHILE;
  REPEAT SET i = i + 1; SELECT REPEAT('a', 3); UNTIL i > 3 END REPEAT;
  CASE i WHEN 1 THEN IF n THEN SELECT 1; END IF; WHEN 2 THEN BEGIN SELECT 2; END; ELSE BEGIN END; END CASE;
  BEGIN SELECT begin, end FROM z; END;
END main`},
		{"a column named end", []Dialect{MySQL}, `CREATE TRIGGER x AFTER INSERT ON a FOR EACH ROW BEGIN
  UPDATE b SET s = CASE WHEN end < NOW() THEN 'd' ELSE 'o' END, t = CASE end WHEN 1 THEN end ELSE end END;
  SET @x = CASE WHEN 1 THEN (SELECT end FROM b) ELSE 1 + end END, @y = CASE WHEN 1 THEN CASE end WHEN 2 THEN 3 END END;
  CASE @x WHEN 1 THEN SELECT end FROM b; ELSE CASE 1 WHEN 1 THEN SELECT end; END CASE; END CASE;
  REPEAT SELECT end FROM b; UNTIL end > 3 OR end END REPEAT;
END`},
		{"mysqldump", []Dialect{MySQL}, "/*!50003 CREATE*/ /*!50017 DEFINER=`root`@`%`*/ /*!50003 TRIGGER `x` AFTER INSERT ON `a` FOR EACH ROW BEGIN\n  SET @a = '*/;'; -- it's\n  SET @b = 2; /* ; */\nEND */"},
		{"mysqldump's SET", []Dialect{MySQL}, "/*!40101 SET @a = 'b;' */"},
		{"function", []Dialect{MySQL}, `CREATE FUNCTION f(a INT) RETURNS INT DETERMINISTIC RETURN CASE a WHEN 1 THEN 2 ELSE 3 END`},
		{"event", []Dialect{MySQL}, `ALTER EVENT e ON SCHEDULE EVERY 1 DAY DO BEGIN DELETE FROM t; DELETE FROM z; END`},
	} {
		for _, d := range c.dialects {
			want := []string{c.stmt, c.stmt, last}
			if got := Split(d, strings.Join(want, ";\n")); !slices.Equal(got, want) {
				t.Errorf("%s on %s:\n%s", c.name, d, strings.Join(got, "\n--------\n"))
			}
			if got := Split(d, c.stmt); !slices.Equal(got, []string{c.stmt}) {
				t.Errorf("%s on %s, without a last ';':\n%s", c.name, d, strings.Join(got, "\n--------\n"))
			}
		}
	}
}

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		name    string
		dialect Dialect
		sql     string
		want    []string
	}{
		{"only comments", SQLite, "-- one;\n/* two */;;\n", nil},
		{"executed by MySQL only", Postgres, "/*!40101 SET a */; SELECT 1", []string{"SELECT 1"}},
		{"MariaDB's comment", MySQL, "/*M!100 SET a */; SELECT 1", []string{"SELECT 1"}},
		{"mysqldump's DELIMITER", MySQL, "DELIMITER ;;\n/*!50003 CREATE*/ /*!50003 TRIGGER x BEGIN SET @a = 1; END */;;\nDELIMITER ;\n/*!40101 SET b */;",
			[]string{"/*!50003 CREATE*/ /*!50003 TRIGGER x BEGIN SET @a = 1; END */", "/*!40101 SET b */"}},
		{"unclosed string", SQLite, "SELECT 1; SELECT 'a; b", []string{"SELECT 1", "SELECT 'a; b"}},
		{"transaction", SQLite, "BEGIN TRANSACTION; SELECT 1; END;", []string{"BEGIN TRANSACTION", "SELECT 1", "END"}},
		// What has no end is cut at each ';', so the database reports it.
		{"trigger without end", SQLite, "CREATE TRIGGER x AFTER INSERT ON t BEGIN SELECT 1; SELECT 2; SELECT 3",
			[]string{"CREATE TRIGGER x AFTER INSERT ON t BEGIN SELECT 1", "SELECT 2", "SELECT 3"}},
		{"parenthesis without end", Postgres, "SELECT (1; SELECT 2; SELECT 3", []string{"SELECT (1", "SELECT 2", "SELECT 3"}},
		{"atlas delimiter", MySQL, "-- atlas:delimiter \\n\\n\nSELECT 1;\nSELECT 2;\n\nSELECT ';\n\n';\n\n",
			[]string{"SELECT 1;\nSELECT 2;", "SELECT ';\n\n';"}},
		{"atlas delimiter, CRLF", SQLite, "-- atlas:delimiter GO\r\nSELECT 1;\r\nGO\r\nSELECT 2;\r\nGO", []string{"SELECT 1;", "SELECT 2;"}},
		{"DELIMITER", MySQL, "SELECT 1;\n-- a trigger\nDELIMITER //\nCREATE TRIGGER x BEGIN SELECT 1; END//\nSELECT 2 //\ndelimiter ;\nSELECT 3; SELECT 4",
			[]string{"SELECT 1", "CREATE TRIGGER x BEGIN SELECT 1; END", "SELECT 2", "SELECT 3", "SELECT 4"}},
		{"DELIMITER $$", MySQL, "DELIMITER '$$'\nCREATE TRIGGER x BEGIN SELECT 1; END$$\nDELIMITER ;\n", []string{"CREATE TRIGGER x BEGIN SELECT 1; END"}},
	} {
		if got := Split(c.dialect, c.sql); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestSplitGeneratedBodies: random bodies of a grammar each database accepts
// come back whole.
func TestSplitGeneratedBodies(t *testing.T) {
	for _, d := range Dialects {
		g := generator{dialect: d, rand: rand.New(rand.NewPCG(1, 2))} // #nosec G404 -- a test's inputs
		cut, shortest := 0, ""
		for range 5000 {
			stmt := g.program()
			got, last := Split(d, stmt+";\nSELECT 1;"), Split(d, stmt)
			if len(got) != 2 || got[0] != stmt || len(last) != 1 {
				if cut++; cut == 1 || len(stmt) < len(shortest) {
					shortest = stmt
				}
			}
		}
		if cut > 0 {
			t.Errorf("%s: %d were cut, such as:\n%s", d, cut, shortest)
		}
	}
}

// generator writes programs over the table t (a, b, begin, end, mod), where
// the last three names are quoted if the dialect reserves them.
type generator struct {
	dialect Dialect
	rand    *rand.Rand
	depth   int
	deepest int
}

func (g *generator) pick(options ...string) string { return options[g.rand.IntN(len(options))] }

// nest runs f unless it is deep enough, and then gives leaf.
func (g *generator) nest(leaf string, f func() string) string {
	if g.depth >= g.deepest {
		return leaf
	}
	g.depth++
	defer func() { g.depth-- }()
	return f()
}

func (g *generator) expr() string {
	names := []string{"a", "b", "1", "2.", "'x; END;'", "(a)", "NULL", "t.a"}
	switch g.dialect {
	case MySQL:
		names = append(names, "end", "begin", "t.end", "@end", "`end`", `'it\'s;'`, "IF(a, 1, 2)", "REPEAT('a', 2)", "MOD(5, 2)", "BINARY end", "5--1")
	case SQLite:
		names = append(names, "end", "begin", "mod", "t.end", "[end;]", "`end`")
	case Postgres:
		names = append(names, `"end"`, "t.end", "(ARRAY[1])[1]", "$$;END;$$", `E'\';'`)
	}
	return g.nest(g.pick(names...), func() string {
		switch g.rand.IntN(8) {
		case 0:
			return "CASE WHEN " + g.expr() + " THEN " + g.expr() + " ELSE " + g.expr() + " END"
		case 1:
			return "CASE " + g.expr() + " WHEN " + g.expr() + " THEN " + g.expr() + " WHEN 3 THEN 4 END"
		case 2:
			return g.expr() + g.pick(" + ", " = ", " AND ", " OR ", " /* ; */ - ") + "(" + g.expr() + ")"
		case 3:
			return "(SELECT " + g.expr() + " FROM t LIMIT 1)"
		case 4:
			return "NOT (" + g.expr() + ")"
		case 5:
			return "(" + g.expr() + " IS NULL)"
		}
		return g.pick(names...)
	})
}

func (g *generator) query() string {
	switch g.rand.IntN(4) {
	case 0:
		return "UPDATE t SET a = " + g.expr() + ", b = " + g.expr()
	case 1:
		return "DELETE FROM t WHERE " + g.expr()
	case 2:
		return "INSERT INTO t (a) VALUES (" + g.expr() + ")"
	}
	return "INSERT INTO t (a, b) SELECT " + g.expr() + ", " + g.expr() + " FROM t"
}

func (g *generator) statements() string {
	var b strings.Builder
	for range 1 + g.rand.IntN(3) {
		b.WriteString(g.statement() + ";" + g.pick(" ", "\n", " -- it's; END;\n"))
	}
	return b.String()
}

func (g *generator) statement() string {
	if g.dialect != MySQL {
		return g.query()
	}
	return g.nest(g.query(), func() string {
		switch g.rand.IntN(9) {
		case 0:
			return "IF " + g.expr() + " THEN " + g.statements() + "ELSEIF " + g.expr() + " THEN " + g.statements() + "ELSE " + g.statements() + "END IF"
		case 1:
			return "IF (" + g.expr() + ") THEN " + g.statements() + "END IF"
		case 2:
			return "CASE " + g.expr() + " WHEN " + g.expr() + " THEN " + g.statements() + "ELSE " + g.statements() + "END CASE"
		case 3:
			return "CASE WHEN " + g.expr() + " THEN " + g.statements() + "END CASE"
		case 4:
			return "WHILE " + g.expr() + " DO " + g.statements() + "END WHILE"
		case 5:
			return "REPEAT " + g.statements() + "UNTIL " + g.expr() + " END REPEAT"
		case 6:
			return g.pick("", "l"+strconv.Itoa(g.depth)+": ") + "LOOP " + g.statements() + "END LOOP"
		case 7:
			return "BEGIN " + g.pick("", "DECLARE EXIT HANDLER FOR SQLEXCEPTION "+g.statement()+"; ") + g.statements() + "END"
		}
		return g.query()
	})
}

func (g *generator) program() string {
	g.deepest = 1 + g.rand.IntN(5)
	switch g.dialect {
	case MySQL:
		return g.pick(
			"CREATE PROCEDURE p() ",
			"CREATE PROCEDURE p(IN begin INT) COMMENT 'x; y' SQL SECURITY INVOKER ",
			"CREATE DEFINER=`root`@`%` TRIGGER p BEFORE INSERT ON t FOR EACH ROW ",
			"CREATE EVENT p ON SCHEDULE EVERY 1 DAY DISABLE DO ",
		) + g.statement()
	case SQLite:
		return "CREATE TRIGGER p AFTER INSERT ON t WHEN " + g.expr() + " BEGIN " + g.statements() + "END"
	}
	return "CREATE FUNCTION p() RETURNS void LANGUAGE sql BEGIN ATOMIC " + g.statements() + "END"
}

func FuzzSplit(f *testing.F) {
	f.Add("CREATE TRIGGER x BEGIN SELECT (1; END; DELIMITER //\n-- '//")
	f.Add("\u2000;")
	f.Fuzz(func(t *testing.T, sql string) {
		for _, d := range Dialects {
			for _, stmt := range Split(d, sql) {
				if stmt == "" || !strings.Contains(sql, stmt) {
					t.Errorf("%s: %q is not in %q", d, stmt, sql)
				}
			}
		}
	})
}
