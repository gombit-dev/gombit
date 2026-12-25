package migrations

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/internal/sqlitedsn"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// AtlasURL converts a Gombit database config into an Atlas --url value.
func AtlasURL(cfg config.DatabaseConfig) (string, error) {
	if err := config.ValidateDatabase(cfg); err != nil {
		return "", err
	}
	dsn := strings.TrimSpace(cfg.DSN)
	switch cfg.Driver {
	case config.DatabaseDriverSQLite:
		return sqliteAtlasURL(dsn)
	case config.DatabaseDriverPostgres:
		return postgresAtlasURL(dsn)
	case config.DatabaseDriverMySQL:
		return mysqlAtlasURL(dsn)
	default:
		return "", fmt.Errorf("migrations: unsupported driver %q", cfg.Driver)
	}
}

// atlasSQLitePath matches the paths that Atlas opens after sqlite://. It gives
// the driver what comes after it, with a path such as "my app.db" encoded, as
// the name of the file.
var atlasSQLitePath = regexp.MustCompile(`^[A-Za-z0-9/._~-]*$`)

func sqliteAtlasURL(dsn string) (string, error) {
	if strings.HasPrefix(dsn, "sqlite://") {
		return dsn, nil
	}
	db, err := sqlitedsn.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("migrations: %w", err)
	}
	plain := atlasSQLitePath.MatchString(db.Path)
	switch {
	// A ":memory:" target cannot be carried through as the URL authority:
	// "sqlite://:memory:" has an empty host with a ":memory:" port, which
	// net/url rejects as an invalid port on Go 1.26+ — and Atlas, which parses
	// its --url with net/url too, rejects it identically. Emit Atlas's
	// canonical, well-formed in-memory dev URL (sqlite://file?mode=memory)
	// instead. See migrations/atlasurl_test.go and Atlas's --dev-url docs.
	case db.Path == ":memory:":
		return sqliteMemoryAtlasURL(db.Params), nil
	case db.Memory && !plain:
		return "sqlite://file?" + db.Params, nil // Params has the mode=memory
	case plain:
		return withQuery("sqlite://"+db.Path, db.Params), nil
	}
	// The driver decodes a file: URI, which Atlas takes after sqlite:// if the
	// path in it is absolute. SQLite then reads its own parameters too, which
	// it does not with the URL above. They stay out, for Atlas to run the same
	// in any directory.
	path, err := filepath.Abs(db.Path)
	if err != nil {
		return "", fmt.Errorf("migrations: resolve the sqlite path: %w", err)
	}
	return withQuery("sqlite://"+sqlitedsn.FileURI(path), sqlitedsn.DriverParams(db.Params)), nil
}

func withQuery(url, query string) string {
	if query == "" {
		return url
	}
	return url + "?" + query
}

// fileURL is the file:// URL that Atlas takes for an absolute path. On Windows
// it has the drive as its host, file://C:/app, and Atlas joins the two.
func fileURL(path string) string {
	return "file://" + sqlitedsn.EscapePath(filepath.ToSlash(path))
}

// sqliteMemoryAtlasURL builds Atlas's canonical in-memory SQLite dev URL,
// sqlite://file?mode=memory[&extra], from any extra query parameters carried by
// the source DSN. mode=memory is prepended so the resulting URL is well-formed
// (host "file", no empty-host:port authority) and understood by Atlas as an
// in-memory database.
func sqliteMemoryAtlasURL(extraQuery string) string {
	query := "mode=memory"
	if extraQuery != "" {
		query += "&" + extraQuery
	}
	return withQuery("sqlite://file", query)
}

// errPostgresDSN and errMySQLDSN are for a DSN that does not split into its
// parts. They do not quote it, nor what the driver says about it: any piece of
// such a DSN may be the password.
var (
	errPostgresDSN = errors.New("migrations: cannot read the postgres DSN: want postgres://user:password@host:port/dbname?param=value, with %40 for an @ and %2F for a / in the password, or key=value pairs, with single quotes around a value that has spaces")
	errMySQLDSN    = errors.New("migrations: cannot read the mysql DSN: want user:password@tcp(host:port)/dbname?param=value")
)

// checkDSN returns the error for a DSN the app's driver refuses, without the
// password that the driver's own error may have.
func checkDSN(cfg config.DatabaseConfig) error {
	dsn := strings.TrimSpace(cfg.DSN)
	switch cfg.Driver {
	case config.DatabaseDriverPostgres:
		if isPostgresURL(dsn) {
			_, err := parsePostgresURL(dsn, false)
			return err
		}
		_, _, err := parsePostgresKeyValues(dsn)
		return err
	case config.DatabaseDriverMySQL:
		_, err := parseMySQLDSN(dsn)
		return err
	default:
		return nil
	}
}

func isPostgresURL(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}

func postgresAtlasURL(dsn string) (string, error) {
	if isPostgresURL(dsn) {
		return parsePostgresURL(dsn, true)
	}
	return postgresKeyValueURL(dsn)
}

// parsePostgresURL returns a postgres:// DSN with the user and password escaped
// as Atlas needs them: pgx takes a # or ^ as it is, and Atlas refuses it, with
// a piece of the password in the error for a #.
//
// What comes after them is translated only for Atlas: seed and rollback connect
// with pgx alone, and also with a DSN that Atlas cannot use.
//
// pgx ends the user and password at the first @, unless there is a / before
// it. After that, an @ before the parameters is most likely one of the
// password's, and a piece of the password is where the host or the database
// should be, for an error to print.
func parsePostgresURL(dsn string, forAtlas bool) (string, error) {
	scheme, rest, _ := strings.Cut(dsn, "://")
	credentials := ""
	if i := strings.IndexAny(rest, "@/"); i >= 0 && rest[i] == '@' {
		credentials, rest = rest[:i], rest[i+1:]
	}
	if target, _, _ := strings.Cut(rest, "?"); strings.Contains(target, "@") {
		return "", errPostgresDSN
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return "", postgresDSNError(err)
	}
	if forAtlas {
		if rest, err = postgresAtlasTarget(rest, cfg); err != nil {
			return "", err
		}
	}
	if credentials != "" {
		user, password, _ := strings.Cut(credentials, ":")
		if user, err = url.PathUnescape(user); err != nil {
			return "", errPostgresDSN
		}
		if password, err = url.PathUnescape(password); err != nil {
			return "", errPostgresDSN
		}
		if info := userinfo(user, password); info != nil {
			rest = info.String() + "@" + rest
		}
	}
	return scheme + "://" + rest, nil
}

// postgresAtlasTarget rewrites what comes after the user and password of a
// postgres:// DSN for Atlas's driver, and leaves it alone if there is no need.
func postgresAtlasTarget(target string, cfg *pgconn.Config) (string, error) {
	target, rawQuery, _ := strings.Cut(target, "?")
	query, _ := url.ParseQuery(rawQuery) // pgx has read it, and ignores errors too
	changed, err := dropPgxParams(query)
	if err != nil {
		return "", err
	}
	host, path, _ := strings.Cut(target, "/")
	if strings.Contains(host, ",") {
		// pgx reads h1:1,h2:2 there. Atlas's driver takes it for one host, but
		// knows the lists of libpq.
		hosts, ports := postgresHosts(cfg)
		query.Set("host", strings.Join(hosts, ","))
		query.Set("port", strings.Join(ports, ","))
		target, changed = "/"+path, true
	}
	if changed {
		rawQuery = query.Encode()
	}
	return withQuery(target, rawQuery), nil
}

// postgresHosts returns the hosts and ports pgx tries, in its order. It has one
// twice when it tries it with and without TLS.
func postgresHosts(cfg *pgconn.Config) (hosts, ports []string) {
	add := func(host string, port uint16) {
		p := strconv.Itoa(int(port))
		if n := len(hosts); n == 0 || hosts[n-1] != host || ports[n-1] != p {
			hosts, ports = append(hosts, host), append(ports, p)
		}
	}
	add(cfg.Host, cfg.Port)
	for _, f := range cfg.Fallbacks {
		add(f.Host, f.Port)
	}
	return hosts, ports
}

// pgxOnlyParams are the parameters that pgx handles itself and Atlas's driver
// does not know. That one sends them to the server, which refuses them.
var pgxOnlyParams = []string{
	// How the app runs its queries.
	"default_query_exec_mode", "statement_cache_capacity", "description_cache_capacity",
	// Checks of the connection: see uncheckedByAtlas.
	"channel_binding", "require_auth", "sslcertmode",
}

// dropPgxParams removes from the parameters of a DSN the ones Atlas's driver
// does not know, and reports whether there were any. It returns an error for
// one that Atlas cannot connect without.
func dropPgxParams(params url.Values) (bool, error) {
	if params.Get("sslpassword") != "" {
		return false, errors.New("migrations: Atlas cannot use the sslpassword of the postgres DSN: set sslkey to a key that is not encrypted")
	}
	if params.Get("servicefile") != "" {
		return false, errors.New("migrations: Atlas cannot use the servicefile of the postgres DSN: set the environment variable PGSERVICEFILE instead, which the app reads too")
	}
	before := len(params)
	if params.Get("sslcertmode") == "disable" {
		params.Del("sslcert")
		params.Del("sslkey")
	}
	for _, key := range append([]string{"sslpassword", "servicefile"}, pgxOnlyParams...) {
		params.Del(key)
	}
	return len(params) != before, nil
}

// uncheckedByAtlas is a warning about the checks of the server that a DSN asks
// for and Atlas's driver cannot make, or "". With verify-full it checks the
// certificate, so nobody can pose as the server.
func uncheckedByAtlas(cfg config.DatabaseConfig) string {
	if cfg.Driver != config.DatabaseDriverPostgres {
		return ""
	}
	dsn := strings.TrimSpace(cfg.DSN)
	param := func(string) string { return "" }
	if isPostgresURL(dsn) {
		_, rawQuery, _ := strings.Cut(dsn, "?")
		query, _ := url.ParseQuery(rawQuery)
		param = query.Get
	} else if values, ok := postgresKeyValues(dsn); ok {
		param = func(key string) string { return values[key] }
	}
	var unchecked []string
	if param("channel_binding") == "require" {
		unchecked = append(unchecked, "channel_binding")
	}
	if param("require_auth") != "" {
		unchecked = append(unchecked, "require_auth")
	}
	if len(unchecked) == 0 || param("sslmode") == "verify-full" {
		return ""
	}
	return fmt.Sprintf("migrations: warning: Atlas connects without the %s of the DSN, which its driver does not know; use sslmode=verify-full for it to check the server\n", strings.Join(unchecked, " and "))
}

// postgresDSNError is pgx's reason to refuse a DSN: "cannot parse `<the DSN>`:
// <why>" without the DSN. The reason a DSN does not split quotes a piece of it.
func postgresDSNError(err error) error {
	i := strings.LastIndex(err.Error(), "`: ")
	if i < 0 {
		return errPostgresDSN
	}
	reason := err.Error()[i+len("`: "):]
	if strings.HasPrefix(reason, "failed to parse as ") {
		return errPostgresDSN
	}
	return fmt.Errorf("migrations: cannot use the postgres DSN: %s", reason)
}

// parsePostgresKeyValues reads a key=value DSN: what pgx makes of it, and the
// values it has.
func parsePostgresKeyValues(dsn string) (*pgconn.Config, map[string]string, error) {
	values, ok := postgresKeyValues(dsn)
	if !ok {
		return nil, nil, errPostgresDSN
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return nil, nil, postgresDSNError(err)
	}
	return cfg, values, nil
}

// postgresKeyValueURL rewrites a key=value DSN, which Atlas does not read. The
// host, port and database it leaves out are the ones the app connects to:
// pgx's defaults are not those of Atlas's driver. The user and password are
// not, since Atlas's driver looks for them in the same places, and a password
// it can find itself does not have to go on its command line.
func postgresKeyValueURL(dsn string) (string, error) {
	cfg, values, err := parsePostgresKeyValues(dsn)
	if err != nil {
		return "", err
	}
	host, port, dbname := values["host"], values["port"], values["dbname"]
	if host == "" {
		host = cfg.Host
	}
	if port == "" {
		port = strconv.Itoa(int(cfg.Port))
	}
	if dbname == "" {
		dbname = cfg.Database
	}

	query := url.Values{}
	for key, value := range values {
		switch key {
		case "host", "port", "user", "password", "dbname":
			continue
		default:
			query.Set(key, value)
		}
	}

	if _, err := dropPgxParams(query); err != nil {
		return "", err
	}

	u := &url.URL{
		Scheme: "postgres",
		User:   userinfo(values["user"], values["password"]),
	}
	if dbname != "" {
		u.Path = "/" + dbname
	}
	if isPostgresUnixSocket(host) || strings.Contains(host, ",") {
		// libpq URI form: empty host, socket directory in the host query
		// parameter (postgres://user@/dbname?host=/var/run/postgresql). So
		// is a list of hosts, whose ports do not fit in a URL's host.
		query.Set("host", host)
		query.Set("port", port)
	} else {
		u.Host = net.JoinHostPort(unbracketHost(host), port)
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
}

// postgresKeyValues splits a key=value DSN as pgx does: spaces may surround the
// =, a value may be in single quotes, and a backslash escapes the next
// character, in quotes or not. It reports whether the DSN splits.
func postgresKeyValues(dsn string) (map[string]string, bool) {
	const space = " \t\n\r\v\f"
	values := make(map[string]string)
	for {
		dsn = strings.TrimLeft(dsn, space)
		if dsn == "" {
			return values, true
		}
		key, rest, ok := strings.Cut(dsn, "=")
		key = strings.TrimRight(key, space)
		if !ok || key == "" || strings.ContainsAny(key, space) {
			return nil, false
		}
		if key == "database" {
			key = "dbname"
		}
		rest, quoted := strings.CutPrefix(strings.TrimLeft(rest, space), "'")
		var value strings.Builder
		i, closed := 0, !quoted
		for ; i < len(rest); i++ {
			if quoted && rest[i] == '\'' {
				i++
				closed = true
				break
			}
			if !quoted && strings.IndexByte(space, rest[i]) >= 0 {
				break
			}
			if rest[i] == '\\' {
				if i++; i == len(rest) {
					break
				}
			}
			value.WriteByte(rest[i])
		}
		if !closed {
			return nil, false
		}
		values[key] = value.String()
		dsn = rest[i:]
	}
}

func userinfo(user, password string) *url.Userinfo {
	switch {
	case password != "":
		return url.UserPassword(user, password)
	case user != "":
		return url.User(user)
	default:
		return nil
	}
}

func isPostgresUnixSocket(host string) bool {
	return strings.HasPrefix(host, "/")
}

func unbracketHost(host string) string {
	if len(host) >= 2 && host[0] == '[' && host[len(host)-1] == ']' {
		return host[1 : len(host)-1]
	}
	return host
}

// parseMySQLDSN is mysql.ParseDSN with an error that does not have the password.
func parseMySQLDSN(dsn string) (*mysql.Config, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err == nil {
		return cfg, nil
	}
	if base, _ := splitMySQLParams(dsn); base != dsn {
		if _, baseErr := mysql.ParseDSN(base); baseErr == nil {
			return nil, fmt.Errorf("migrations: cannot use the parameters of the mysql DSN: %w", err)
		}
	}
	return nil, errMySQLDSN
}

// splitMySQLParams cuts a DSN at the ? of its parameters, which the driver
// looks for after the last slash.
func splitMySQLParams(dsn string) (base, params string) {
	slash := strings.LastIndexByte(dsn, '/') + 1
	name, params, _ := strings.Cut(dsn[slash:], "?")
	return dsn[:slash] + name, params
}

// withMySQLParseTime makes the driver return the times in the bookkeeping
// tables as times, which the DSN of an app may leave to the app.
func withMySQLParseTime(dsn string) string {
	base, params := splitMySQLParams(strings.TrimSpace(dsn))
	if params != "" {
		params += "&" // the driver takes the last of two
	}
	return base + "?" + params + "parseTime=true"
}

func mysqlAtlasURL(dsn string) (string, error) {
	if strings.HasPrefix(dsn, "mysql://") {
		return dsn, nil
	}
	cfg, err := parseMySQLDSN(dsn)
	if err != nil {
		return "", err
	}

	// Atlas puts the name in a DSN of its own without escaping these, and
	// connects to another database.
	if strings.ContainsAny(cfg.DBName, "%/?") {
		return "", fmt.Errorf("migrations: Atlas cannot use the mysql database %q: its name has a %%, / or ?", cfg.DBName)
	}

	u := &url.URL{Scheme: "mysql", User: userinfo(cfg.User, cfg.Passwd)}
	// The driver has the parameters parsed, not as they were written.
	_, params := splitMySQLParams(dsn)
	query := mysqlQuery(params)
	switch cfg.Net {
	case "tcp":
		u.Host = cfg.Addr
		u.Path = "/" + cfg.DBName
	case "unix":
		// Atlas's form: the socket as the path, the database as a parameter.
		u.Scheme = "mysql+unix"
		u.Path = cfg.Addr
		if !strings.HasPrefix(u.Path, "/") {
			if u.Path, err = filepath.Abs(u.Path); err != nil {
				return "", fmt.Errorf("migrations: resolve the mysql socket: %w", err)
			}
		}
		if cfg.DBName != "" {
			query = append(query, "database="+url.QueryEscape(cfg.DBName))
		}
	default:
		return "", errors.New("migrations: Atlas connects to mysql through tcp or unix, and the database DSN has another network")
	}
	u.RawQuery = strings.Join(query, "&")
	return u.String(), nil
}

// mysqlQuery escapes the parameters of a DSN, which may hold a character the
// driver takes as it is and a URL does not, such as ; or #.
func mysqlQuery(params string) []string {
	var query []string
	for _, param := range strings.Split(params, "&") {
		key, value, ok := strings.Cut(param, "=")
		if !ok {
			continue
		}
		if unescaped, err := url.QueryUnescape(value); err == nil {
			value = unescaped
		}
		if key == "charset" {
			// The driver takes the first that the server has. Atlas breaks
			// the list by escaping its commas.
			value, _, _ = strings.Cut(value, ",")
		}
		query = append(query, url.QueryEscape(key)+"="+url.QueryEscape(value))
	}
	return query
}

// withAtlasRevisionsSchema appends the Atlas CLI flag that keeps its revision
// bookkeeping in schema, the one ledgerSchema returns. Without it, Atlas
// Community Edition keeps it in a PostgreSQL schema of its own, named
// atlas_schema_revisions. No schema means no flag: the other drivers have none.
//
// Call sites that talk to an existing DB must use this helper:
// Migrate (atlas migrate apply) and Status (atlas migrate status).
// MakeMigrations (migrate diff) and migrate hash do not touch the app DB
// revisions table and must not add this flag.
func withAtlasRevisionsSchema(schema string, args []string) []string {
	if schema == "" {
		return args
	}
	return append(args, "--revisions-schema", schema)
}

// ledgerSchema is the PostgreSQL schema that framework_migrations is in, and
// atlas_schema_revisions has to be in: the one the connection creates tables
// in. That is public, unless a search_path says otherwise. The other drivers
// have none.
func ledgerSchema(db *gorm.DB, driver config.DatabaseDriver) (string, error) {
	if driver != config.DatabaseDriverPostgres {
		return "", nil
	}
	var schema string
	if err := db.Raw("SELECT COALESCE(current_schema(), '')").Scan(&schema).Error; err != nil {
		return "", fmt.Errorf("migrations: read the current schema: %w", err)
	}
	if schema == "" {
		return "", errors.New("migrations: the connection has no schema to work in: the one its search_path names (public without one) does not exist, or the role may not use it")
	}
	return schema, nil
}

// misplacedAtlasRevisions is an errLedgerBehind for a database where Atlas's
// table is in public and the migrations it lists ran in schema, as every
// migrate left it before #482. Atlas would not find the table and run them all
// again. Gombit cannot move it itself: with several schemas, the table does not
// say which one they ran in.
//
// An app that lives in public has the same table there, next to a
// framework_migrations that is not empty.
func misplacedAtlasRevisions(db *gorm.DB, schema string, pending []MigrationFile) error {
	if schema == "" || schema == "public" || db.Migrator().HasTable(atlasRevisionsTable) || !db.Migrator().HasTable("public."+atlasRevisionsTable) {
		return nil
	}
	if db.Migrator().HasTable("public." + revisionsTable) {
		var recorded int64
		if err := db.Table("public." + revisionsTable).Count(&recorded).Error; err != nil {
			return fmt.Errorf("migrations: read public.%s: %w", revisionsTable, err)
		}
		if recorded > 0 {
			return nil
		}
	}
	versions := make([]string, len(pending))
	for i, file := range pending {
		versions[i] = file.Version
	}
	var ran int64
	if err := db.Table("public."+atlasRevisionsTable).Where("version IN ?", versions).Count(&ran).Error; err != nil {
		return fmt.Errorf("migrations: read public.%s: %w", atlasRevisionsTable, err)
	}
	if ran == 0 {
		return nil
	}
	return fmt.Errorf(`%w: %d pending migration(s) are already applied according to public.%[3]s, which an earlier version of gombit put there instead of in the schema of the app; if they ran in schema %[4]s, move it there and run gombit db migrate again to record them: ALTER TABLE public.%[3]s SET SCHEMA %[4]s; if they ran in another schema, move it to that one`,
		errLedgerBehind, ran, atlasRevisionsTable, quoteIdent(schema))
}
