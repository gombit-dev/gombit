package migrations

import (
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/gombit-dev/gombit/config"
)

func TestAtlasURL(t *testing.T) {
	tests := []struct {
		name    string
		cfg     config.DatabaseConfig
		want    string
		wantErr bool
	}{
		{
			name: "sqlite file",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "file:gombit.db?cache=shared&_fk=1",
			},
			want: "sqlite://gombit.db?cache=shared&_fk=1",
		},
		{
			name: "sqlite file absolute uri",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "file:///tmp/gombit.db",
			},
			want: "sqlite:///tmp/gombit.db",
		},
		{
			name: "sqlite file absolute uri with query",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "file:///tmp/gombit.db?cache=shared&_fk=1",
			},
			want: "sqlite:///tmp/gombit.db?cache=shared&_fk=1",
		},
		{
			name: "sqlite file single-slash absolute",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "file:/tmp/gombit.db",
			},
			want: "sqlite:///tmp/gombit.db",
		},
		{
			// A ":memory:" target maps to Atlas's canonical in-memory dev URL
			// (sqlite://file?mode=memory&...), not "sqlite://:memory:?..." —
			// the latter's empty-host:":memory:" authority is an invalid port
			// that net/url (and thus Atlas) rejects on Go 1.26+.
			name: "sqlite file memory uri",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "file::memory:?cache=shared&_fk=1",
			},
			want: "sqlite://file?mode=memory&cache=shared&_fk=1",
		},
		{
			// SQLite reads cache only in a file: URI.
			name: "sqlite bare memory dsn",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    ":memory:?cache=shared&_fk=1",
			},
			want: "sqlite://file?mode=memory&_fk=1",
		},
		{
			name: "sqlite already atlas",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "sqlite://file?mode=memory&_fk=1",
			},
			want: "sqlite://file?mode=memory&_fk=1",
		},
		{
			name: "postgres url",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverPostgres,
				DSN:    "postgres://gombit:gombit@127.0.0.1:5432/gombit?sslmode=disable", // #nosec G101 -- fake local test DSN.
			},
			want: "postgres://gombit:gombit@127.0.0.1:5432/gombit?sslmode=disable", // #nosec G101 -- fake local test DSN.
		},
		{
			name: "postgres key value",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverPostgres,
				DSN:    "host=localhost user=gombit password=secret dbname=app sslmode=disable", // #nosec G101 -- fake local test DSN.
			},
			want: "postgres://gombit:secret@localhost:5432/app?sslmode=disable", // #nosec G101 -- fake local test DSN.
		},
		{
			name: "postgres unix socket",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverPostgres,
				DSN:    "host=/var/run/postgresql user=gombit dbname=app",
			},
			want: "postgres://gombit@/app?host=%2Fvar%2Frun%2Fpostgresql&port=5432",
		},
		{
			name: "postgres ipv6",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverPostgres,
				DSN:    "host=::1 user=gombit dbname=app sslmode=disable",
			},
			want: "postgres://gombit@[::1]:5432/app?sslmode=disable",
		},
		{
			name: "postgres ipv6 already bracketed",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverPostgres,
				DSN:    "host=[::1] user=gombit dbname=app sslmode=disable",
			},
			want: "postgres://gombit@[::1]:5432/app?sslmode=disable",
		},
		{
			name: "postgres unix socket with sslmode",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverPostgres,
				DSN:    "host=/var/run/postgresql user=gombit dbname=app sslmode=disable",
			},
			want: "postgres://gombit@/app?host=%2Fvar%2Frun%2Fpostgresql&port=5432&sslmode=disable",
		},
		{
			name: "mysql tcp",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverMySQL,
				DSN:    "gombit:gombit@tcp(127.0.0.1:3306)/gombit?parseTime=true", // #nosec G101 -- fake local test DSN.
			},
			want: "mysql://gombit:gombit@127.0.0.1:3306/gombit?parseTime=true", // #nosec G101 -- fake local test DSN.
		},
		{
			name: "mysql already atlas",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverMySQL,
				DSN:    "mysql://gombit:gombit@127.0.0.1:3306/gombit", // #nosec G101 -- fake local test DSN.
			},
			want: "mysql://gombit:gombit@127.0.0.1:3306/gombit", // #nosec G101 -- fake local test DSN.
		},
		{
			name: "empty dsn",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "",
			},
			wantErr: true,
		},
		{
			name: "sqlite file uri with a host",
			cfg: config.DatabaseConfig{
				Driver: config.DatabaseDriverSQLite,
				DSN:    "file://data/gombit.db",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AtlasURL(tt.cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("AtlasURL() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("AtlasURL() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("AtlasURL() = %q, want %q", got, tt.want)
			}
			parsed, err := url.Parse(got)
			if err != nil {
				t.Fatalf("AtlasURL() produced unparseable URL %q: %v", got, err)
			}
			switch tt.name {
			case "postgres unix socket", "postgres unix socket with sslmode":
				if parsed.Host != "" {
					t.Fatalf("unix socket URL host = %q, want empty (libpq ?host= form)", parsed.Host)
				}
				if gotHost := parsed.Query().Get("host"); gotHost != "/var/run/postgresql" {
					t.Fatalf("unix socket query host = %q, want %q", gotHost, "/var/run/postgresql")
				}
			case "postgres ipv6", "postgres ipv6 already bracketed":
				if parsed.Hostname() != "::1" || parsed.Port() != "5432" {
					t.Fatalf("ipv6 URL hostname:port = %q:%q, want [::1]:5432", parsed.Hostname(), parsed.Port())
				}
			case "sqlite file absolute uri", "sqlite file single-slash absolute":
				if parsed.Path != "/tmp/gombit.db" {
					t.Fatalf("sqlite absolute path = %q, want %q", parsed.Path, "/tmp/gombit.db")
				}
			}
		})
	}
}

func TestWithAtlasRevisionsSchema(t *testing.T) {
	base := []string{"migrate", "apply"}
	if got := withAtlasRevisionsSchema("tenant1", base); !slices.Equal(got, []string{"migrate", "apply", "--revisions-schema", "tenant1"}) {
		t.Fatalf("args = %v", got)
	}
	if got := withAtlasRevisionsSchema("", base); !slices.Equal(got, base) {
		t.Fatalf("args without a schema = %v, want unchanged", got)
	}
	// The database is not asked: only PostgreSQL has a schema to say.
	for _, driver := range []config.DatabaseDriver{config.DatabaseDriverSQLite, config.DatabaseDriverMySQL} {
		if got, err := ledgerSchema(nil, driver); got != "" || err != nil {
			t.Fatalf("ledgerSchema(%s) = %q, %v", driver, got, err)
		}
	}
}

// #nosec G101 -- fake local test DSNs.
func TestAtlasURLReadsDSNsAsTheDriverDoes(t *testing.T) {
	t.Setenv("PGHOST", "db.internal")
	t.Setenv("PGPORT", "6543")
	t.Setenv("PGDATABASE", "fromenv")
	t.Setenv("PGPASSWORD", "from-the-environment")
	const pg, my = config.DatabaseDriverPostgres, config.DatabaseDriverMySQL
	for _, tt := range []struct {
		driver    config.DatabaseDriver
		dsn, want string
	}{
		{my, "app:p@ssw0rd@tcp(127.0.0.1:3306)/shop?parseTime=true", "mysql://app:p%40ssw0rd@127.0.0.1:3306/shop?parseTime=true"},
		{my, "app:a/b:c?d#e%41@tcp(db:3306)/shop", "mysql://app:a%2Fb%3Ac%3Fd%23e%2541@db:3306/shop"},
		{my, "app:s3cret@unix(/var/run/mysqld/mysqld.sock)/shop", "mysql+unix://app:s3cret@/var/run/mysqld/mysqld.sock?database=shop"},
		{my, "unix(/tmp/mysql.sock)/shop?parseTime=true", "mysql+unix:///tmp/mysql.sock?parseTime=true&database=shop"},
		{my, "app:s3cret@/shop", "mysql://app:s3cret@127.0.0.1:3306/shop"},
		{my, "app@tcp/shop", "mysql://app@127.0.0.1:3306/shop"},
		{my, "app:s3cret@tcp(db)/", "mysql://app:s3cret@db:3306/"},
		{my, "app:s3cret@tcp([::1]:3307)/shop", "mysql://app:s3cret@[::1]:3307/shop"},
		{my, "/shop", "mysql://127.0.0.1:3306/shop"},
		{my, "/shop?loc=America%2FSao_Paulo&sql_mode='ANSI;x#'&flag", "mysql://127.0.0.1:3306/shop?loc=America%2FSao_Paulo&sql_mode=%27ANSI%3Bx%23%27"},
		{my, "/shop?charset=utf8mb4,utf8", "mysql://127.0.0.1:3306/shop?charset=utf8mb4"},

		{pg, "host=h port=1 user=app password='secret' dbname=shop", "postgres://app:secret@h:1/shop"},
		{pg, `host=h port=1 user=app password='it\'s two\\words' dbname=shop`, "postgres://app:it%27s%20two%5Cwords@h:1/shop"},
		{pg, `host=h port=1 user=app password=two\ words dbname=shop`, "postgres://app:two%20words@h:1/shop"},
		{pg, " host = h\tport =1\nuser= app password = secret  database = shop sslmode = disable ", "postgres://app:secret@h:1/shop?sslmode=disable"},
		{pg, "host=h port=1 user=app password='' dbname=shop", "postgres://app@h:1/shop"},
		{pg, "host=h port=1 user=app password= dbname=shop", "postgres://app:dbname=shop@h:1/fromenv"},
		{pg, "host=h1,h2 port=1,2 user=app dbname=shop", "postgres://app@/shop?host=h1%2Ch2&port=1%2C2"},
		{pg, "postgres://app:a^b#c?d%20e%41%2F@h:1/shop?sslmode=disable", "postgres://app:a%5Eb%23c%3Fd%20eA%2F@h:1/shop?sslmode=disable"},
		{pg, "postgres://app:hun%40ter@h:1/shop?application_name=a@b", "postgres://app:hun%40ter@h:1/shop?application_name=a@b"},
		{pg, "postgres://h:1/shop", "postgres://h:1/shop"},
		{pg, "postgresql:///shop?host=/run/pg&user=app", "postgresql:///shop?host=/run/pg&user=app"},
		// What only pgx knows (issue #706).
		{pg, "postgres://app:s3cret@h:1/shop?sslmode=disable&default_query_exec_mode=simple_protocol", "postgres://app:s3cret@h:1/shop?sslmode=disable"},
		{pg, "postgres://h:1/shop?default_query_exec_mode=exec", "postgres://h:1/shop"},
		{pg, "postgres://h:1/shop?statement_cache_capacity=0&description_cache_capacity=0&channel_binding=require&require_auth=scram-sha-256&search_path=t1&options=-c%20a%3Db", "postgres://h:1/shop?options=-c+a%3Db&search_path=t1"},
		{pg, "postgres://h:1/shop?sslcertmode=allow&sslmode=require", "postgres://h:1/shop?sslmode=require"},
		{pg, "postgres://h:1/shop?sslcertmode=disable&sslcert=a.crt&sslkey=a.key", "postgres://h:1/shop"},
		{pg, "postgres://h:1?database=shop&sslpassword=", "postgres://h:1?database=shop"},
		{pg, "host=h port=1 dbname=shop sslmode=disable default_query_exec_mode=simple_protocol channel_binding=disable", "postgres://h:1/shop?sslmode=disable"},
		{pg, "postgres://app:s3cret@h1:1,h2:2/shop?sslmode=disable", "postgres://app:s3cret@/shop?host=h1%2Ch2&port=1%2C2&sslmode=disable"},
		{pg, "postgres://app@[::1]:1,h2,h2:3/shop?sslmode=prefer", "postgres://app@/shop?host=%3A%3A1%2Ch2%2Ch2&port=1%2C5432%2C3&sslmode=prefer"},
		// What the DSN leaves out is what pgx takes, but for the password.
		{pg, "user=app sslmode=disable", "postgres://app@db.internal:6543/fromenv?sslmode=disable"},
	} {
		got, err := AtlasURL(config.DatabaseConfig{Driver: tt.driver, DSN: tt.dsn})
		if err != nil || got != tt.want {
			t.Errorf("AtlasURL(%q)\n got %q, %v\nwant %q", tt.dsn, got, err, tt.want)
		}
	}
}

// Every command that opens the database refuses a DSN its driver cannot read,
// and does not print it.
//
// #nosec G101 -- fake local test DSNs.
func TestUnreadableDSNIsNotPrinted(t *testing.T) {
	const pg, my = config.DatabaseDriverPostgres, config.DatabaseDriverMySQL
	workDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(workDir, "migrations"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "seeds"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(workDir, "seeds", "a.sql"), "SELECT 1;")
	for _, tt := range []struct {
		driver    config.DatabaseDriver
		dsn, want string
	}{
		{my, "app:hunter@tcp(db:3306)", "cannot read the mysql DSN"},
		{my, "app:hun/ter@tcp(db:3306)", "cannot read the mysql DSN"},
		{my, "app:hunter/shop", "cannot read the mysql DSN"},
		{my, "app:hun@ter/shop", "cannot read the mysql DSN"},
		{my, "app:hun%zz/ter@tcp(db:3306)", "cannot read the mysql DSN"},
		{my, "app:hunter@tcp(db:3306)/shop?parseTime=yess", "parameters of the mysql DSN: invalid bool value: yess"},
		{pg, "hunter", "cannot read the postgres DSN"},
		{pg, "host=db password=hun ter dbname=shop", "cannot read the postgres DSN"},
		{pg, "host=db password='hun ter dbname=shop", "cannot read the postgres DSN"},
		{pg, "host=db password=hunter dbname", "cannot read the postgres DSN"},
		{pg, "host=db password = hunter port=abc", "cannot use the postgres DSN: invalid port"},
		{pg, "host=db password='hun`: ter' port=abc", "cannot use the postgres DSN: invalid port"},
		{pg, "postgres://app:hun@ter@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:hun@ter@h1,h2/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:hun%2/ter@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:hun ter@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:hun%zz@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:hun/ter@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:12/hunter@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://app:1@db/hunter@db/shop", "cannot read the postgres DSN"},
		{pg, "postgres://db/shop?password=hun%zz", "cannot read the postgres DSN"},
		{pg, "postgres://app:hunter@db:abc/shop", "cannot use the postgres DSN: invalid port"},
		{pg, "postgres://app:hunter@db/shop?sslmode=no", "cannot use the postgres DSN: failed to configure TLS (sslmode is invalid)"},
	} {
		cfg := config.DatabaseConfig{Driver: tt.driver, DSN: tt.dsn}
		apply := ApplyOptions{WorkDir: workDir, MigrationDir: "migrations", Database: cfg, Stdout: io.Discard, Stderr: io.Discard}
		ctx := context.Background()
		for name, err := range map[string]error{
			"migrate":  Migrate(ctx, apply),
			"status":   Status(ctx, apply),
			"rollback": Rollback(ctx, apply),
			"seed":     Seed(ctx, SeedOptions{WorkDir: workDir, SeedDir: "seeds", Database: cfg, Stdout: io.Discard, Stderr: io.Discard}),
		} {
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "hun") || strings.Contains(err.Error(), "ter@") {
				t.Errorf("%s with %q: error = %v, want %q without the password", name, tt.dsn, err, tt.want)
			}
		}
	}
}

// #nosec G101 -- fake local test DSNs.
func TestAtlasURLRefusesPostgresParamsAtlasNeeds(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://h/shop?sslpassword=hunter":       "sslpassword",
		"host=h dbname=shop sslpassword=hunter":      "sslpassword",
		"postgres://h/shop?servicefile=/hunter.conf": "PGSERVICEFILE",
	} {
		cfg := config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: dsn}
		got, err := AtlasURL(cfg)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter") {
			t.Errorf("AtlasURL(%q) = %q, %v, want an error with %q without the value", dsn, got, err, want)
		}
		// seed and rollback connect without Atlas. pgx reads the service file.
		if !strings.Contains(dsn, "servicefile") {
			if err := checkDSN(cfg); err != nil {
				t.Errorf("checkDSN(%q) = %v, want no error: the app can use it", dsn, err)
			}
		}
	}
}

func TestUncheckedByAtlas(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://h/shop?sslmode=require&channel_binding=require":             "without the channel_binding of",
		"host=h dbname=shop channel_binding=require require_auth=scram-sha-256": "without the channel_binding and require_auth of",
		"postgres://h/shop?sslmode=verify-full&channel_binding=require":         "",
		"postgres://h/shop?channel_binding=prefer&default_query_exec_mode=exec": "",
		"host=h dbname=shop": "",
	} {
		got := uncheckedByAtlas(config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: dsn})
		if (got == "") != (want == "") || !strings.Contains(got, want) {
			t.Errorf("uncheckedByAtlas(%q) = %q, want %q", dsn, got, want)
		}
	}
}

func TestAtlasURLRefusesWhatAtlasCannotUse(t *testing.T) {
	for dsn, want := range map[string]string{
		"app@tcp(db:3306)/my%25db": `database "my%db"`,
		"app@tcp(db:3306)/a%2Fb":   `database "a/b"`,
		"app@pipe(db)/shop":        "another network",
	} {
		if got, err := AtlasURL(config.DatabaseConfig{Driver: config.DatabaseDriverMySQL, DSN: dsn}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AtlasURL(%q) = %q, %v, want an error with %q", dsn, got, err, want)
		}
	}
}

func TestWithMySQLParseTime(t *testing.T) {
	for _, dsn := range []string{"/shop", "/shop?", "/shop?parseTime=false", "app:a?b/c@tcp(db:1)/shop?loc=UTC"} {
		cfg, err := mysql.ParseDSN(withMySQLParseTime(dsn))
		if err != nil || !cfg.ParseTime || cfg.DBName != "shop" {
			t.Errorf("withMySQLParseTime(%q) = %q, %v", dsn, withMySQLParseTime(dsn), err)
		}
	}
}
