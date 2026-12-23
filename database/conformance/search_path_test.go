//go:build conformance

package conformance_test

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/migrations"
)

// TestMigrateInAnotherSchema: with a search_path, Gombit's ledger, Atlas's and
// the app's tables are all in that schema, and each schema has its own.
func TestMigrateInAnotherSchema(t *testing.T) {
	h := newSchemas(t)
	for _, schema := range []string{"tenant_1", "tenant_2", "public"} {
		opts := h.opts(schema)
		h.migrate(opts, "Applied 1 migration(s) in batch 1.")
		h.migrate(opts, "No pending migrations.")
		if out := h.run(migrations.Status, opts); !strings.Contains(out, "applied  20260101000000  a") || !strings.Contains(out, "Migration Status: OK") {
			t.Fatalf("%s: status = %s", schema, out)
		}
		h.wantTables(schema, "atlas_schema_revisions framework_migrations widgets")
	}
	if out := h.run(migrations.Rollback, h.opts("tenant_1")); !strings.Contains(out, "Rolled back batch 1") {
		t.Fatalf("rollback = %s", out)
	}
	h.wantTables("tenant_1", "atlas_schema_revisions framework_migrations")
	h.wantTables("tenant_2", "atlas_schema_revisions framework_migrations widgets")
	h.migrate(h.opts("tenant_1"), "Applied 1 migration(s) in batch 1.")
}

// TestMigrateFindsMisplacedAtlasRevisions: before #482, Atlas's table went to
// public and the migration was never recorded. Atlas would run it again.
func TestMigrateFindsMisplacedAtlasRevisions(t *testing.T) {
	h := newSchemas(t)
	h.migrate(h.opts("tenant_1"), "Applied 1 migration(s)")
	h.exec(`DELETE FROM tenant_1.framework_migrations`)
	h.exec(`ALTER TABLE tenant_1.atlas_schema_revisions SET SCHEMA public`)

	const move = `ALTER TABLE public.atlas_schema_revisions SET SCHEMA "tenant_1"`
	err := migrations.Migrate(h.ctx, h.opts("tenant_1"))
	if err == nil || !strings.Contains(err.Error(), move) {
		t.Fatalf("Migrate() error = %v, want it to say %s", err, move)
	}
	if out := h.run(migrations.Status, h.opts("tenant_1")); !strings.Contains(out, "warning: ") || !strings.Contains(out, move) {
		t.Fatalf("status = %s, want a warning that says %s", out, move)
	}
	h.exec(move)
	h.migrate(h.opts("tenant_1"), "Applied 1 migration(s) in batch 1.")
	h.wantTables("tenant_1", "atlas_schema_revisions framework_migrations widgets")
}

type schemas struct {
	t   *testing.T
	ctx context.Context
	cfg config.DatabaseConfig
	db  *database.DB
	dir string
}

func newSchemas(t *testing.T) *schemas {
	t.Helper()
	cfg := databaseConfig(t)
	if cfg.Driver != config.DatabaseDriverPostgres {
		t.Skip("only PostgreSQL has a search_path")
	}
	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := &schemas{t: t, ctx: context.Background(), cfg: cfg, db: db, dir: t.TempDir()}
	clean := func() {
		h.exec(`DROP SCHEMA IF EXISTS tenant_1 CASCADE`)
		h.exec(`DROP SCHEMA IF EXISTS tenant_2 CASCADE`)
		cleanupSchema(t, cfg)
	}
	t.Cleanup(func() { _ = db.Close() })
	t.Cleanup(clean)
	clean()
	h.exec(`CREATE SCHEMA tenant_1`)
	h.exec(`CREATE SCHEMA tenant_2`)
	for name, sql := range map[string]string{
		"20260101000000_a.sql":            "CREATE TABLE widgets (id bigserial PRIMARY KEY, name text);\n",
		"downs/20260101000000_a.down.sql": "DROP TABLE widgets;\n",
	} {
		path := filepath.Join(h.dir, "database", "migrations", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sql), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrations.Hash(h.ctx, h.opts("public")); err != nil {
		t.Fatal(err)
	}
	return h
}

// opts connect with schema as the search_path, or with none for public.
func (h *schemas) opts(schema string) migrations.ApplyOptions {
	h.t.Helper()
	cfg := h.cfg
	if schema != "public" {
		u, err := url.Parse(cfg.DSN)
		if err != nil || u.Scheme == "" {
			h.t.Fatalf("-conformance.dsn must be a URL: %v", err)
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		cfg.DSN = u.String()
	}
	return migrations.ApplyOptions{WorkDir: h.dir, MigrationDir: "database/migrations", AtlasBinary: findAtlas(h.t), Database: cfg}
}

func (h *schemas) run(command func(context.Context, migrations.ApplyOptions) error, opts migrations.ApplyOptions) string {
	h.t.Helper()
	out := new(bytes.Buffer)
	opts.Stdout, opts.Stderr = out, out
	if err := command(h.ctx, opts); err != nil {
		h.t.Fatalf("error = %v\n%s", err, out)
	}
	return out.String()
}

func (h *schemas) migrate(opts migrations.ApplyOptions, want string) {
	h.t.Helper()
	if out := h.run(migrations.Migrate, opts); !strings.Contains(out, want) {
		h.t.Fatalf("migrate = %s, want %q", out, want)
	}
}

func (h *schemas) exec(sql string) {
	h.t.Helper()
	if err := h.db.Exec(sql).Error; err != nil {
		h.t.Fatal(err)
	}
}

func (h *schemas) wantTables(schema, want string) {
	h.t.Helper()
	var tables []string
	if err := h.db.Raw("SELECT tablename FROM pg_tables WHERE schemaname = ? ORDER BY 1", schema).Scan(&tables).Error; err != nil {
		h.t.Fatal(err)
	}
	if got := strings.Join(tables, " "); got != want {
		h.t.Fatalf("%s has %q, want %q", schema, got, want)
	}
}
