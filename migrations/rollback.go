package migrations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
// refused. MySQL DDL often auto-commits, so a mid-batch failure can leave the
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

	useTx := opts.Database.Driver != config.DatabaseDriverMySQL
	dialect := sqlscan.Dialect(opts.Database.Driver)
	statements := make([][]string, len(downs))
	for i, file := range downs {
		statements[i], err = readDown(dialect, file.DownPath)
		if err != nil {
			return err
		}
		if !useTx {
			continue
		}
		for n, stmt := range statements[i] {
			if control := transactionControl(dialect, stmt); control != "" {
				return fmt.Errorf("migrations: statement %d of %s is %s, but gombit db rollback runs the whole batch in one transaction of its own; remove the transaction statements from the file and retry; nothing was rolled back",
					n+1, filepath.Base(file.DownPath), control)
			}
		}
	}

	execDB := db.DB
	var tx *gorm.DB
	if useTx {
		tx = db.Begin()
		if tx.Error != nil {
			return fmt.Errorf("migrations: begin rollback transaction: %w", tx.Error)
		}
		execDB = tx
	}

	versions := make([]string, 0, len(downs))
	for i, file := range downs {
		for n, stmt := range statements[i] {
			if err := execDB.Exec(stmt).Error; err != nil {
				return rollbackFail(tx, versions, file.DownPath, err, fmt.Sprintf("execute statement %d of", n+1))
			}
		}
		versions = append(versions, file.Version)
	}

	if err := deleteRevisions(execDB, versions); err != nil {
		return rollbackFail(tx, versions, "", err, "delete revisions")
	}
	if err := deleteAtlasRevisions(execDB, versions); err != nil {
		return rollbackFail(tx, versions, "", err, "delete atlas revisions")
	}
	if useTx {
		if err := tx.Commit().Error; err != nil {
			return fmt.Errorf("migrations: commit rollback transaction: %w", err)
		}
	}

	_, _ = fmt.Fprintf(opts.Stdout, "Rolled back batch %d (%d migration(s)).\n", batch, len(versions))
	return nil
}

// readDown reads the statements of a down file. Split like Seed does:
// go-sql-driver/mysql rejects a multi-statement string in one Exec unless the
// DSN opts in with multiStatements=true, which no gombit-generated or
// documented MySQL DSN does.
func readDown(dialect sqlscan.Dialect, path string) ([]string, error) {
	// #nosec G304 -- down paths are resolved from the configured migration directory.
	sqlBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("migrations: read %s: %w; nothing was rolled back", filepath.Base(path), err)
	}
	stmts := sqlscan.Split(dialect, strings.TrimSpace(string(sqlBytes)))
	if len(stmts) == 0 {
		return nil, fmt.Errorf("migrations: %s has no executable statements; nothing was rolled back", filepath.Base(path))
	}
	return stmts, nil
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

// rollbackFail aborts tx, which is nil on MySQL, and says what is left.
func rollbackFail(tx *gorm.DB, completed []string, path string, err error, op string) error {
	msg := "migrations: " + op
	if path != "" {
		msg += " " + filepath.Base(path)
	}
	if tx == nil {
		if len(completed) > 0 {
			return fmt.Errorf("%s after completing downs for %v: %w; framework_migrations unchanged — repair the schema manually before retrying", msg, completed, err)
		}
		return fmt.Errorf("%s: %w; framework_migrations unchanged", msg, err)
	}
	// SQLite aborts the transaction itself on some errors.
	if abortErr := tx.Rollback().Error; abortErr != nil && !strings.Contains(abortErr.Error(), "no transaction is active") {
		return fmt.Errorf("%s: %w; aborting the rollback transaction failed too (%v): check the schema and framework_migrations before retrying", msg, err, abortErr)
	}
	return fmt.Errorf("%s: %w; rollback transaction aborted and framework_migrations unchanged", msg, err)
}
