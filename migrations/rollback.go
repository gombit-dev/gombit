package migrations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/internal/sqlscan"
	"gorm.io/gorm"
)

// Rollback rolls back the latest framework_migrations batch using companion down SQL.
// It refuses while Atlas has applied a migration, or a part of one, that
// framework_migrations does not record: the latest batch is then not the
// latest change, and may be what that one is built on.
//
// Each down file is split into individual statements (like Seed) and executed
// one Exec per statement, so a down file is no longer required to be a single
// SQL statement on MySQL.
//
// Every down file of the batch is read before any SQL runs, and a batch with an
// empty one is refused.
//
// On SQLite and PostgreSQL, down SQL and revision deletes run in one transaction
// so a mid-batch failure leaves neither schema nor revision ledgers partially
// updated. A down file with a statement that would end it, or begin its own, is
// refused. On SQLite, where PRAGMA foreign_keys does nothing in a transaction,
// a batch that turns it off has it off for the whole transaction, which is
// refused if it breaks a reference.
//
// A down file with `-- atlas:txmode none` above its first statement runs outside
// a transaction, and each file of its batch is then rolled back by itself.
//
// MySQL DDL often auto-commits, so a mid-batch failure can leave the
// schema partially rolled back while revision rows remain — including inside a
// single down file, if an earlier statement in it already committed before a
// later one failed; the error message names the failing statement and file,
// and revision rows are not deleted until every down succeeds.
func Rollback(ctx context.Context, opts ApplyOptions) error {
	if ctx == nil {
		return errors.New("migrations: nil context")
	}
	opts = withApplyDefaults(opts)
	if err := config.ValidateDatabase(opts.Database); err != nil {
		return err
	}

	migrationDir, err := resolveMigrationDir(opts)
	if err != nil {
		return err
	}

	db, err := openConfiguredDB(opts)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if err := ensureRevisionsTable(db.DB); err != nil {
		return err
	}

	files, err := ListMigrationFiles(migrationDir)
	if err != nil {
		return err
	}

	recorded, err := listRevisions(db.DB)
	if err != nil {
		return err
	}
	if err := ledgerBehind(db.DB, files, recorded); err != nil {
		return err
	}

	batch, revisions, err := lastBatch(db.DB)
	if err != nil {
		return err
	}
	if batch == 0 || len(revisions) == 0 {
		_, _ = fmt.Fprintln(opts.Stdout, "Nothing to roll back.")
		return nil
	}

	byVersion := make(map[string]MigrationFile, len(files))
	for _, file := range files {
		byVersion[file.Version] = file
	}

	downs := make([]MigrationFile, 0, len(revisions))
	missing := make([]string, 0)
	for _, rev := range revisions {
		file, ok := byVersion[rev.Version]
		if !ok || file.DownPath == "" {
			missing = append(missing, filepath.ToSlash(filepath.Join(downSubdir, fmt.Sprintf("%s_%s.down.sql", rev.Version, rev.Name))))
			continue
		}
		downs = append(downs, file)
	}
	if len(missing) > 0 {
		return fmt.Errorf("migrations: missing down migration(s) for batch %d: %s", batch, strings.Join(missing, ", "))
	}

	read := make([]downFile, len(downs))
	for i, file := range downs {
		if read[i], err = readDown(opts.Database.Driver, file); err != nil {
			return err
		}
	}
	// One connection for all of it: a statement can set something for the next.
	if err := db.Connection(func(conn *gorm.DB) error {
		return runDowns(conn.Session(&gorm.Session{NewDB: true}), opts.Database.Driver, read)
	}); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(opts.Stdout, "Rolled back batch %d (%d migration(s)).\n", batch, len(downs))
	return nil
}

// downFile is a down file to run.
type downFile struct {
	version    string
	name       string
	statements []string
	// noTx is for `-- atlas:txmode none`.
	noTx bool
}

// readDown reads a down file, and refuses one that cannot be run as a part of a
// rollback. Split like Seed does: go-sql-driver/mysql rejects a multi-statement
// string in one Exec unless the DSN opts in with multiStatements=true, which no
// gombit-generated or documented MySQL DSN does.
func readDown(driver config.DatabaseDriver, file MigrationFile) (downFile, error) {
	down := downFile{version: file.Version, name: filepath.Base(file.DownPath)}
	// #nosec G304 -- down paths are resolved from the configured migration directory.
	sqlBytes, err := os.ReadFile(file.DownPath)
	if err != nil {
		return down, fmt.Errorf("migrations: read %s: %w; nothing was rolled back", down.name, err)
	}
	dialect := sqlscan.Dialect(driver)
	sql := strings.TrimSpace(string(sqlBytes))
	down.statements = sqlscan.Split(dialect, sql)
	if len(down.statements) == 0 {
		return down, fmt.Errorf("migrations: %s has no executable statements; nothing was rolled back", down.name)
	}
	if driver == config.DatabaseDriverMySQL {
		return down, nil
	}
	switch mode := txMode(sql); mode {
	case "", "file":
	case "none":
		down.noTx = true
	default:
		return down, fmt.Errorf("migrations: %s has atlas:txmode %q; use none to run it outside a transaction, or remove the line; nothing was rolled back", down.name, mode)
	}
	for n, stmt := range down.statements {
		control := transactionControl(dialect, stmt)
		if control == "" {
			continue
		}
		if down.noTx {
			return down, fmt.Errorf("migrations: statement %d of %s is %s, but gombit db rollback runs a file with atlas:txmode none without a transaction; remove either the transaction statements or the atlas:txmode line and retry; nothing was rolled back",
				n+1, down.name, control)
		}
		return down, fmt.Errorf("migrations: statement %d of %s is %s, but gombit db rollback runs the whole batch in one transaction of its own; remove the transaction statements from the file and retry; nothing was rolled back",
			n+1, down.name, control)
	}
	return down, nil
}

var txModePattern = regexp.MustCompile(`^--\s*atlas:txmode\b\s*(.*?)\s*$`)

// txMode is the value of an `-- atlas:txmode` line in the comments above the
// first statement of sql, or "". Atlas reads it there too, but only with a blank
// line under it.
func txMode(sql string) string {
	for line := range strings.Lines(sql) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "--") {
			break
		}
		if match := txModePattern.FindStringSubmatch(line); match != nil {
			return match[1]
		}
	}
	return ""
}

// runDowns runs downs, in their order, and deletes their revisions.
func runDowns(conn *gorm.DB, driver config.DatabaseDriver, downs []downFile) error {
	switch {
	case driver == config.DatabaseDriverMySQL:
		return runDownsMySQL(conn, downs)
	case !slices.ContainsFunc(downs, func(down downFile) bool { return down.noTx }):
		return runDownsInTx(conn, driver, downs)
	}
	for i, down := range downs {
		var err error
		if down.noTx {
			err = runDownWithoutTx(conn, driver, down)
		} else {
			err = runDownsInTx(conn, driver, downs[i:i+1])
		}
		if err == nil {
			continue
		}
		if i > 0 {
			return fmt.Errorf("%w; rolled back before it, and no longer recorded: %s", err, strings.Join(versionsOf(downs[:i]), ", "))
		}
		return err
	}
	return nil
}

func versionsOf(downs []downFile) []string {
	versions := make([]string, len(downs))
	for i, down := range downs {
		versions[i] = down.version
	}
	return versions
}

func deleteDownRevisions(db *gorm.DB, downs []downFile) error {
	versions := versionsOf(downs)
	if err := deleteRevisions(db, versions); err != nil {
		return err
	}
	return deleteAtlasRevisions(db, versions)
}

// runDownsMySQL has no transaction, which MySQL's DDL would end.
func runDownsMySQL(conn *gorm.DB, downs []downFile) error {
	for i, down := range downs {
		for n, stmt := range down.statements {
			err := conn.Exec(stmt).Error
			switch {
			case err == nil:
			case i > 0:
				return fmt.Errorf("migrations: execute statement %d of %s after completing downs for %v: %w; framework_migrations unchanged — repair the schema manually before retrying", n+1, down.name, versionsOf(downs[:i]), err)
			default:
				return fmt.Errorf("migrations: execute statement %d of %s: %w; framework_migrations unchanged", n+1, down.name, err)
			}
		}
	}
	if err := deleteDownRevisions(conn, downs); err != nil {
		return fmt.Errorf("%w; the down files of %v ran — repair the revision tables manually before retrying", err, versionsOf(downs))
	}
	return nil
}

// runDownWithoutTx runs a file with `-- atlas:txmode none`.
func runDownWithoutTx(conn *gorm.DB, driver config.DatabaseDriver, down downFile) (err error) {
	if driver == config.DatabaseDriverSQLite {
		// What the file sets is for the file.
		enforced, readErr := foreignKeysOn(conn)
		if readErr != nil {
			return readErr
		}
		defer func() { err = errors.Join(err, setForeignKeys(conn, enforced)) }()
	}
	for n, stmt := range down.statements {
		err := conn.Exec(stmt).Error
		switch {
		case err == nil:
		case n == 0:
			return fmt.Errorf("migrations: execute statement 1 of %s: %w; %s is still recorded", down.name, err, down.version)
		default:
			return fmt.Errorf("migrations: execute statement %d of %s: %w; the statements before it are not undone, since the file has atlas:txmode none, and %s is still recorded: before retrying, undo them or take them out of the file, except a PRAGMA or a SET, which the retry needs again", n+1, down.name, err, down.version)
		}
	}
	if err := conn.Transaction(func(tx *gorm.DB) error { return deleteDownRevisions(tx, []downFile{down}) }); err != nil {
		return fmt.Errorf("%w; all of %s ran, but %s is still recorded: delete its row from framework_migrations and atlas_schema_revisions", err, down.name, down.version)
	}
	return nil
}

// runDownsInTx runs downs in one transaction.
func runDownsInTx(conn *gorm.DB, driver config.DatabaseDriver, downs []downFile) (err error) {
	checkForeignKeys := false
	var broken map[string]int
	if driver == config.DatabaseDriverSQLite && slices.ContainsFunc(downs, disablesForeignKeys) {
		if checkForeignKeys, err = foreignKeysOn(conn); err != nil {
			return err
		}
	}
	if checkForeignKeys {
		// What fails this check now may be what the rollback is for: the one
		// after it decides.
		broken, _ = brokenForeignKeys(conn)
		// In the transaction the pragma does nothing.
		if err := setForeignKeys(conn, false); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, setForeignKeys(conn, true)) }()
	}

	tx := conn.Begin()
	if tx.Error != nil {
		return fmt.Errorf("migrations: begin rollback transaction: %w", tx.Error)
	}
	for _, down := range downs {
		for n, stmt := range down.statements {
			if err := tx.Exec(stmt).Error; err != nil {
				return abortDowns(tx, fmt.Errorf("migrations: execute statement %d of %s: %w%s", n+1, down.name, err, txHint(err)))
			}
		}
	}
	if checkForeignKeys {
		after, err := brokenForeignKeys(tx)
		if err != nil {
			return abortDowns(tx, err)
		}
		for reference, n := range after {
			if n > broken[reference] {
				return abortDowns(tx, fmt.Errorf("migrations: with PRAGMA foreign_keys off, the down files leave rows with a broken foreign key: %s", reference))
			}
		}
	}
	if err := deleteDownRevisions(tx, downs); err != nil {
		return abortDowns(tx, err)
	}
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("migrations: commit rollback transaction: %w", err)
	}
	return nil
}

// txHint says what to do about a statement that a transaction does not take.
func txHint(err error) string {
	if msg := err.Error(); strings.Contains(msg, "SQLSTATE 25001") || strings.Contains(msg, "from within a transaction") {
		return "; put a line -- atlas:txmode none at the top of the file to run it outside a transaction"
	}
	return ""
}

var (
	foreignKeysPattern = regexp.MustCompile(`(?i)^PRAGMA\s+(?:\S+\s*\.\s*)?foreign_keys\s*[=(]\s*([^\s)]*)`)
	foreignKeysOnValue = []string{"1", "ON", "TRUE", "YES"}
)

// disablesForeignKeys reports whether down has a PRAGMA foreign_keys = off.
func disablesForeignKeys(down downFile) bool {
	for _, stmt := range down.statements {
		for _, sql := range sqlscan.Statements(sqlscan.SQLite, stmt) {
			match := foreignKeysPattern.FindStringSubmatch(strings.TrimSpace(sql))
			if match != nil && !slices.Contains(foreignKeysOnValue, strings.ToUpper(match[1])) {
				return true
			}
		}
	}
	return false
}

func foreignKeysOn(conn *gorm.DB) (bool, error) {
	var on int
	if err := conn.Raw("PRAGMA foreign_keys").Scan(&on).Error; err != nil {
		return false, fmt.Errorf("migrations: read PRAGMA foreign_keys: %w", err)
	}
	return on != 0, nil
}

func setForeignKeys(conn *gorm.DB, on bool) error {
	value := "OFF"
	if on {
		value = "ON"
	}
	if err := conn.Exec("PRAGMA foreign_keys = " + value).Error; err != nil {
		return fmt.Errorf("migrations: set PRAGMA foreign_keys = %s: %w", value, err)
	}
	return nil
}

// brokenForeignKeys counts the rows whose reference has no row, by the tables.
func brokenForeignKeys(db *gorm.DB) (map[string]int, error) {
	var rows []struct {
		Table  string
		Parent string
	}
	if err := db.Raw("PRAGMA foreign_key_check").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("migrations: check the foreign keys: %w", err)
	}
	broken := make(map[string]int)
	for _, row := range rows {
		broken[row.Table+" to "+row.Parent]++
	}
	return broken, nil
}

// transactionControl returns the SQL in stmt that begins or ends a
// transaction, or "". ROLLBACK TO a savepoint is none.
func transactionControl(dialect sqlscan.Dialect, stmt string) string {
	// A file with its own delimiter can have many statements in one.
	for _, part := range sqlscan.Split(dialect, stmt) {
		// Statements removes the comments.
		words := strings.Fields(strings.ToUpper(strings.Join(sqlscan.Statements(dialect, part), ";")))
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "BEGIN", "COMMIT", "END", "ABORT":
		case "START", "PREPARE":
			if len(words) < 2 || words[1] != "TRANSACTION" {
				continue
			}
		case "ROLLBACK":
			if slices.Contains(words, "TO") {
				continue
			}
		default:
			continue
		}
		return strings.Join(words, " ")
	}
	return ""
}

// abortDowns aborts tx after err, and says what is left.
func abortDowns(tx *gorm.DB, err error) error {
	// SQLite aborts the transaction itself on some errors.
	if abortErr := tx.Rollback().Error; abortErr != nil && !strings.Contains(abortErr.Error(), "no transaction is active") {
		return fmt.Errorf("%w; aborting the rollback transaction failed too (%v): check the schema and framework_migrations before retrying", err, abortErr)
	}
	return fmt.Errorf("%w; rollback transaction aborted and framework_migrations unchanged", err)
}
