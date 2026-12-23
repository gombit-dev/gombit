package sqlscan

import (
	"slices"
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
