package migrations

import (
	"context"
	"errors"
	"fmt"

	"github.com/gombit-dev/gombit/database"
)

// DefaultDir is the migration directory of a generated application, relative
// to its module root.
const DefaultDir = "database/migrations"

// Pending returns the migrations in dir that db has not applied, in order: the
// ones gombit db status lists as pending. There are none without a dir, as
// where an application's binary runs on its own.
//
// Whatever creates tables outside the migrations, as GORM's AutoMigrate does,
// has to ask it first. A pending migration may be about to create the same
// tables, and gombit db migrate would then fail with "already exists".
//
// An in-memory SQLite database has none pending either: gombit db migrate is
// another process, and cannot reach it.
//
// Pending only reads db.
func Pending(ctx context.Context, db *database.DB, dir string) ([]MigrationFile, error) {
	if ctx == nil {
		return nil, errors.New("migrations: nil context")
	}
	if db == nil || db.DB == nil {
		return nil, errors.New("migrations: nil db")
	}
	// A file that is not named like a migration is for gombit db migrate to
	// refuse.
	files, _, err := ListMigrationFilesWithSkipped(dir)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	conn := db.WithContext(ctx)
	if db.Driver() == database.DriverSQLite {
		var file string
		if err := conn.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file).Error; err != nil {
			return nil, fmt.Errorf("migrations: read the database's file: %w", err)
		}
		if file == "" {
			return nil, nil
		}
	}
	if !conn.Migrator().HasTable(&Revision{}) {
		return files, nil
	}
	revisions, err := listRevisions(conn)
	if err != nil {
		return nil, err
	}
	return pendingFiles(files, appliedVersionSet(revisions)), nil
}
