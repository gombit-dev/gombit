//go:build conformance

package conformance_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/migrations"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestMigrationsReadTheDSNOfTheApp: the migration commands work with a DSN
// that the app's driver accepts and Atlas does not (#485).
func TestMigrationsReadTheDSNOfTheApp(t *testing.T) {
	cfg := databaseConfig(t)
	var dsns map[string]string
	switch cfg.Driver {
	case config.DatabaseDriverPostgres:
		c, err := pgconn.ParseConfig(cfg.DSN)
		if err != nil {
			t.Fatal(err)
		}
		quote := func(s string) string {
			return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
		}
		dsns = map[string]string{
			"quoted":        fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable", quote(c.Host), c.Port, quote(c.User), quote(c.Password), quote(c.Database)),
			"spaced":        fmt.Sprintf("host = %s port = %d user = %s  password = %s database = %s sslmode = disable ", quote(c.Host), c.Port, quote(c.User), quote(c.Password), quote(c.Database)),
			"list of hosts": fmt.Sprintf("host=%[1]s,%[1]s port=%[2]d,%[2]d user=%[3]s password=%[4]s dbname=%[5]s sslmode=disable", c.Host, c.Port, quote(c.User), quote(c.Password), quote(c.Database)),
		}
	case config.DatabaseDriverMySQL:
		c, err := mysql.ParseDSN(cfg.DSN)
		if err != nil {
			t.Fatal(err)
		}
		base := fmt.Sprintf("%s:%s@%s(%s)/%s", c.User, c.Passwd, c.Net, c.Addr, c.DBName)
		dsns = map[string]string{
			"no parameters": base,
			"parameters":    base + "?parseTime=false&time_zone='%2B00:00'&charset=utf8mb4,utf8",
		}
	default:
		t.Skip("SQLite has no credentials to spell")
	}

	for name, dsn := range dsns {
		t.Run(name, func(t *testing.T) {
			cleanupSchema(t, cfg)
			t.Cleanup(func() { cleanupSchema(t, cfg) })
			output := new(bytes.Buffer)
			opts := migrations.ApplyOptions{
				WorkDir:      t.TempDir(),
				MigrationDir: "database/migrations",
				AtlasBinary:  findAtlas(t),
				Database:     config.DatabaseConfig{Driver: cfg.Driver, DSN: dsn},
				Stdout:       output,
				Stderr:       output,
			}
			dir := filepath.Join(opts.WorkDir, "database", "migrations")
			if err := os.MkdirAll(filepath.Join(dir, "downs"), 0o750); err != nil {
				t.Fatal(err)
			}
			for file, sql := range map[string]string{
				"20260101000000_a.sql":            "CREATE TABLE failed_a (id integer PRIMARY KEY);\n",
				"downs/20260101000000_a.down.sql": "DROP TABLE failed_a;\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(sql), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, step := range []struct {
				name string
				run  func(context.Context, migrations.ApplyOptions) error
			}{
				{"hash", migrations.Hash}, {"migrate", migrations.Migrate}, {"status", migrations.Status}, {"rollback", migrations.Rollback},
			} {
				if err := step.run(context.Background(), opts); err != nil {
					t.Fatalf("%s error = %v\n%s", step.name, err, output)
				}
			}
		})
	}
}
