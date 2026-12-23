package config_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/gombit-dev/gombit/config"
	"github.com/jackc/pgx/v5/pgconn"
)

// #nosec G101 -- fake local test DSNs.
func TestRedactDSNFindsThePasswordOfTheDriver(t *testing.T) {
	t.Parallel()
	for dsn, want := range map[string]string{
		// MySQL: the last @ before the last /.
		"app:p@ssw0rd-tail@tcp(db.internal:3306)/app?parseTime=true": "app:*****@tcp(db.internal:3306)/app?parseTime=true",
		"app:p/w:d?x=1#@tcp(db)/app":                                 "app:*****@tcp(db)/app",
		"app:p@w@unix(/run/mysqld.sock)/app":                         "app:*****@unix(/run/mysqld.sock)/app",
		"app:p@w@/app":                                               "app:*****@/app",
		"mysql://pw@tcp(db)/app":                                     "mysql:*****@tcp(db)/app",
		"app://pw@/app":                                              "app:*****@/app",
		"redis://user:pw@db:6379/0":                                  "redis:*****@db:6379/0",
		"app@tcp(db)/app?a=b:c@d":                                    "app@tcp(db)/app?a=b:c@d",
		"tcp(db)/app?time_zone='00:00'&a=b@c":                        "tcp(db)/app?time_zone='00:00'&a=b@c",
		"app:@tcp(db)/app":                                           "app:@tcp(db)/app",
		// libpq: spaces around =, quotes, escapes.
		"host=db user=app password = s3cr3t dbname=app":         "host=db user=app password = ***** dbname=app",
		`host=db user=app password='it\'s-a tail' dbname=app`:   "host=db user=app password=***** dbname=app",
		`host=db user=app password=it\'s\ a\ tail dbname=app`:   "host=db user=app password=***** dbname=app",
		"password\t=\n'a = b' sslpassword=x host=db":            "password\t=\n***** sslpassword=***** host=db",
		"host=db password='' dbname='a password=b'":             "host=db password=***** dbname='a password=*****",
		"host=db password='a@tcp(x)/y' dbname=app":              "host=db password=***** dbname=app",
		"host=db passfile=/x/.pgpass dbname=app":                "host=db passfile=/x/.pgpass dbname=app",
		"role=app host=db password='hun:t@er2' dbname=shop":     "role=app host=db password=***** dbname=shop",
		"lock_timeout=5s host=db password=hun&ter2 dbname=shop": "lock_timeout=5s host=db password=***** dbname=shop",
		"role='my \\'a@b:c' password=hun:t@er2":                 "role='my \\'a@b:c' password=*****",
		"DateStyle=a@b\npassword = hun:t@er2":                   "DateStyle=a@b\npassword = *****",
		"DATABASE_URL=postgres://app:hun@db/app password=ter":   "DATABASE_URL=postgres:*****@db/app password=*****",
		// URLs.
		"postgres://app:a%40b%2F@db:5432/app?sslmode=disable":      "postgres://app:*****@db:5432/app?sslmode=disable",
		"postgres://app:a#b?c@db/app?application_name=x@y":         "postgres://app:*****@db/app?application_name=x@y",
		"postgres://db:5432/app?user=app&password=a%20b&x=y@z":     "postgres://db:5432/app?user=app&password=*****&x=y@z",
		"postgres:///app?host=/run/pg&pass%77ord=ab&sslpassword=c": "postgres:///app?host=/run/pg&pass%77ord=*****&sslpassword=*****",
		"postgres://app@db/app":                                    "postgres://app@db/app",
		"postgres://h1:1,h2:2/app?a=b@c":                           "postgres://h1:1,h2:2/app?a=b@c",
		"postgres://[::1]:1,h2/app?a=b:d@c":                        "postgres://[::1]:1,h2/app?a=b:d@c",
		// SQLite.
		"file:app.db?_auth_user=a&_auth_pass=b@c": "file:app.db?_auth_user=a&_auth_pass=*****",
		"data/app.db":      "data/app.db",
		"file:/a:b@c.db?x": "file:/a:b@c.db?x",
		// What the driver refuses or misreads: the longest candidate.
		"app:p/w@tcp(db)":                                "app:*****@tcp(db)",
		"app:p@x/w@tcp(db)":                              "app:*****@tcp(db)",
		"postgres://app:a@b@db/app":                      "postgres://app:*****@db/app",
		"postgres://app:a/b@db/app":                      "postgres://app:*****@db/app",
		"postgres://app:1/b@db/app":                      "postgres://app:*****@db/app",
		"postgres://app:/a?b/c@db/app":                   "postgres://app:*****@db/app",
		"postgres://app:a@b/c@db/app":                    "postgres://app:*****@db/app",
		"host=db password=two words dbname=app":          "host=db password=***** dbname=app",
		"host=db dbname=app password=three more w":       "host=db dbname=app password=*****",
		"'host=db user=app password=hunter2 dbname=app'": "'host=db user=app password=***** dbname=app'",
		"host=db dbname='shop user=app password=hunter2": "host=db dbname='shop user=app password=*****",
		"host=db;user=app;password=hunter2":              "host=db;user=app;password=*****",
		"postgres://db:1/shop?user=app;password=hunter2": "postgres://db:1/shop?user=app;password=*****",
		"'host=db password = \"hun ter\" dbname=app'":    "'host=db password = ***** dbname=app'",
		"'host=db password='hun\\'ter 2":                 "'host=db password=*****",
		"DATABASE_URL=postgres://app:hunter2@db/app":     "DATABASE_URL=postgres:*****@db/app",
		"file:postgres://app:hunter2@db/app":             "file:*****@db/app",
		"postgres://app%hunter2@db/app":                  "postgres://*****@db/app",
		"/app:hunter2@tcp(db)":                           "/app:*****@tcp(db)",
		"DB=app:hunter2@tcp(db)/app":                     "DB=app:*****@tcp(db)/app",
		"'app:hunter2@tcp(db)/app'":                      "'app:*****@tcp(db)/app'",
		"\"postgres://app:hunter2@db/app\"":              "\"postgres:*****@db/app\"",
		"host=db password='open dbname=app":              "host=db password=*****",
	} {
		if got := config.RedactDSN(dsn); got != want {
			t.Errorf("RedactDSN(%q)\n got %q\nwant %q", dsn, got, want)
		}
	}
}

// #nosec G101 -- fake local test DSNs.
func TestSanitizeErrorKnowsThePasswordOfTheDriver(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ dsn, text, want string }{
		{
			"app:p@ssw0rd-tail@tcp(db.internal:3306)/app?parseTime=true",
			"connect failed for dsn app:p@ssw0rd-tail@tcp(db.internal:3306)/app?parseTime=true",
			"connect failed for dsn app:*****@tcp(db.internal:3306)/app?parseTime=true",
		},
		{"host=db password = 's3 cr\\'3t'", "bad password s3 cr'3t", "bad password *****"},
		{"host=db password = 's3 cr\\'3t'", `bad password "'s3 cr\\'3t'"`, `bad password "*****"`},
		{"postgres://app:a%40bc@db/app", "a@bc and a%40bc", "***** and *****"},
		// pgx hides the password itself, up to the escaped quote.
		{
			`host=db password='it\'s a tail' port=x`,
			"cannot parse `host=db password=xxxxxs a tail' port=x`: invalid port",
			"cannot parse `host=db password=***** port=x`: invalid port",
		},
		{"'host=db password=hunter2'", "tried hunter2", "tried *****"},
		{"host=db;user=app;password=hunter2", "lookup db;user=app;password=hunter2: no such host", "lookup db;user=app;password=*****: no such host"},
		// Pieces of a password that the driver misread.
		{"postgres://app:hun@ter@db/shop", "lookup ter@db: no such host", "lookup *****@db: no such host"},
		{"app:hun/ter@tcp(db)", "default addr for network 'app:hun' unknown", "default addr for network 'app:*****' unknown"},
		{"host=db password=two words dbname=app", `missing "=" after "words"`, `missing "=" after "*****"`},
		{"postgres://app:hun%2ter@db/shop", `invalid percent-encoded token: "hun%2t"`, `invalid percent-encoded token: "*****%2t"`},
	} {
		cfg := config.Config{Database: config.DatabaseConfig{DSN: tt.dsn}}
		if got := config.SanitizeError(errors.New(tt.text), cfg); got != tt.want {
			t.Errorf("SanitizeError(%q) with %q\n got %q\nwant %q", tt.text, tt.dsn, got, tt.want)
		}
	}
}

// Whatever a driver accepts, the password it reads is found.
func TestRedactDSNAgreesWithTheDrivers(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(486, 486)) // #nosec G404 -- a repeatable test.
	password := func(alphabet string) string {
		b := []byte("SECRET")
		for range rng.IntN(6) {
			i := rng.IntN(len(b) + 1)
			b = append(b[:i], append([]byte{alphabet[rng.IntN(len(alphabet))]}, b[i:]...)...)
		}
		return string(b)
	}
	pick := func(options ...string) string { return options[rng.IntN(len(options))] }
	checked := map[string]int{}
	for range 30000 {
		var dsn, kind, read string
		switch kind = pick("mysql", "keyword", "quoted", "url"); kind {
		case "mysql":
			dsn = "app:" + pick("", "", "//") + password("@/:?#&=%'\\ ()") + "@" + pick("", "tcp", "tcp(db)", "unix(/run/my.sock)", "tcp([::1]:1)") + "/shop" + pick("", "?loc=UTC", "?a=b@c&d=e:f")
			cfg, err := mysql.ParseDSN(dsn)
			if err != nil {
				continue
			}
			read = cfg.Passwd
		case "keyword", "quoted":
			raw := password("@/:?#&=%\\\\\\")
			if kind == "quoted" {
				raw = "'" + password("@/:?#&=% \\\\\\") + "'"
			}
			dsn = pick("", "", "role=app ", "lock_timeout = 5s ", "app.name='a:b@c' ", "datestyle=iso\n") + "host=db user=app" + pick(" ", "  ") + pick("password", "sslpassword=x password") + pick("=", " =", "= ", " = ") + raw + pick("", " ", " dbname=shop", "\tdbname = 'a password=b'")
			cfg, err := pgconn.ParseConfig(dsn)
			if err != nil {
				continue
			}
			read = cfg.Password
		case "url":
			dsn = "postgres://app:" + password(":?#&=%[]^+") + "@" + pick("db", "db:1", "h1,h2:2", "[::1]:1", "") + "/shop" + pick("", "?sslmode=disable", "?application_name=a@b")
			cfg, err := pgconn.ParseConfig(dsn)
			if err != nil {
				continue
			}
			read = cfg.Password
		}
		checked[kind]++
		cfg := config.Config{Database: config.DatabaseConfig{DSN: dsn}}
		for _, got := range []string{config.RedactDSN(dsn), config.SanitizeError(fmt.Errorf("dsn %s, password <%s>", dsn, read), cfg)} {
			// Every password has these letters, in this order, among others.
			if strings.ContainsAny(got, "SECRT") && !strings.Contains(dsn, "UTC") || strings.Contains(got, "SE") || strings.Contains(got, "<"+read+">") {
				t.Fatalf("%q reads as the password %q, and is printed as %q", dsn, read, got)
			}
			if !strings.Contains(got, "app") {
				t.Fatalf("%q is printed as %q, without the user", dsn, got)
			}
		}
	}
	for _, kind := range []string{"mysql", "keyword", "quoted", "url"} {
		if checked[kind] < 1000 {
			t.Errorf("only %d %s DSNs were checked", checked[kind], kind)
		}
	}
}
