//go:build conformance

package conformance_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/migrations"
)

// splitCase is SQL with a ';' that does not end a statement.
type splitCase struct {
	down string // of a migration
	seed string // leaves want in split_audit, partly by what down created
	want string
}

var splitCases = map[config.DatabaseDriver]splitCase{
	config.DatabaseDriverSQLite: {
		down: `CREATE TRIGGER split_trigger AFTER INSERT ON split_orders
BEGIN
  INSERT INTO split_audit (name) VALUES (CASE NEW.id WHEN 1 THEN 'first; one' ELSE 'other' END);
  UPDATE split_audit SET name = name || '!'; -- it's all; END;
END;
`,
		seed: "INSERT INTO split_orders (id) VALUES (1);\nINSERT INTO split_audit (name) VALUES ('a;\\');\nINSERT INTO split_audit (name) SELECT [b;b] FROM (SELECT 'b' AS [b;b]);\n",
		want: `first; one!|a;\|b`,
	},
	config.DatabaseDriverMySQL: {
		// Not a trigger: with a binary log, that takes a privileged user.
		down: `CREATE PROCEDURE split_order(IN id INT)
BEGIN
  DECLARE n INT DEFAULT 0;
  DECLARE CONTINUE HANDLER FOR NOT FOUND BEGIN END;
  fill: LOOP
    SET n = n + 1;
    IF n > IF(id = 1, 2, 3) THEN LEAVE fill; END IF;
  END LOOP fill;
  WHILE n > 5 DO SET n = n - 1; END WHILE;
  REPEAT SET n = n + 1; UNTIL n > 5 END REPEAT;
  CASE n WHEN 6 THEN INSERT INTO split_audit (name) VALUES (REPEAT('six;', 2)); ELSE BEGIN END; END CASE;
END;
`,
		seed: `CALL split_order(1);
DROP PROCEDURE split_order;
INSERT INTO split_audit (name) VALUES ('it\'s here; really');
INSERT INTO split_audit (name) VALUES ("b;") # don't; do this
;
DROP PROCEDURE IF EXISTS split_fill;
DELIMITER //
CREATE PROCEDURE split_fill()
BEGIN
  INSERT INTO split_audit (name) VALUES ('c');
END//
DELIMITER ;
CALL split_fill();
DROP PROCEDURE split_fill;
`,
		want: "six;six;|it's here; really|b;|c",
	},
	config.DatabaseDriverPostgres: {
		down: `CREATE FUNCTION split_audit() RETURNS trigger LANGUAGE plpgsql AS $body$
BEGIN
  INSERT INTO split_audit (name) VALUES ('first; one');
  RETURN NULL;
END;
$body$;
CREATE TRIGGER split_trigger AFTER INSERT ON split_orders FOR EACH ROW EXECUTE FUNCTION split_audit();
`,
		seed: `INSERT INTO split_orders (id) VALUES (1);
INSERT INTO split_audit (name) VALUES (E'a\';b') /* one /* two */ three; */;
CREATE FUNCTION split_fill(n int) RETURNS void LANGUAGE sql
BEGIN ATOMIC
  INSERT INTO split_audit (name) VALUES (CASE WHEN n > 1 THEN 'c;' ELSE 'd;' END);
  INSERT INTO split_audit (name) VALUES ('e');
END;
SELECT split_fill(2);
CREATE RULE split_rule AS ON DELETE TO split_orders DO ALSO (SELECT 1; SELECT 2);
`,
		want: "first; one|a';b|c;|e",
	},
}

// TestSplitStatements: gombit db rollback and gombit db seed run the SQL each
// database accepts, trigger bodies and its own quoting included (#488).
func TestSplitStatements(t *testing.T) {
	cfg := databaseConfig(t)
	c := splitCases[cfg.Driver]
	cleanupSchema(t, cfg)
	t.Cleanup(func() { cleanupSchema(t, cfg) })
	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if cfg.Driver == config.DatabaseDriverMySQL {
		// Not in the schema cleanup, so left by a failed run.
		if err := db.Exec("DROP PROCEDURE IF EXISTS split_order").Error; err != nil {
			t.Fatal(err)
		}
	}
	output := new(bytes.Buffer)
	h := &failedMigrate{t: t, ctx: context.Background(), db: db, output: output, opts: migrations.ApplyOptions{
		WorkDir:      t.TempDir(),
		MigrationDir: "database/migrations",
		AtlasBinary:  findAtlas(t),
		Database:     cfg,
		Stdout:       output,
		Stderr:       output,
	}}

	serial := map[config.DatabaseDriver]string{
		config.DatabaseDriverSQLite:   "integer PRIMARY KEY",
		config.DatabaseDriverMySQL:    "integer AUTO_INCREMENT PRIMARY KEY",
		config.DatabaseDriverPostgres: "serial PRIMARY KEY",
	}[cfg.Driver]
	h.write(map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE split_orders (id integer PRIMARY KEY);\nCREATE TABLE split_audit (id " + serial + ", name varchar(100));\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE split_audit;\nDROP TABLE split_orders;\n",
	})
	h.migrate()
	h.write(map[string]string{
		"20260102000000_b.sql":            "ALTER TABLE split_orders ADD COLUMN note varchar(10);\n",
		"downs/20260102000000_b.down.sql": c.down,
	})
	h.migrate()
	h.rollback()
	h.wantRecorded("a")

	seeds := filepath.Join(h.opts.WorkDir, "seeds")
	if err := os.MkdirAll(seeds, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seeds, "01.sql"), []byte(c.seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Seed(h.ctx, migrations.SeedOptions{SeedDir: seeds, Database: cfg}); err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	var names []string
	if err := db.Table("split_audit").Order("id").Pluck("name", &names).Error; err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names, "|"); got != c.want {
		t.Fatalf("names = %q, want %q", got, c.want)
	}
}
