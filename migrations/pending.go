package migrations

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/gombit-dev/gombit/database"
	"go.uber.org/zap"
)

// DefaultDir is the migration directory of a generated application, relative
// to its module root.
const DefaultDir = "database/migrations"

// AutoMigrate calls create, which creates db's tables with GORM, only while dir
// has no migration. With one, gombit db migrate creates the tables, all of
// them: a table made here first is one its migration then fails on, with
// "already exists". That also goes for a table that no migration has yet, whose
// migration may be about to be written, as when gombit dev reloads the server
// while gombit make resource is still running.
//
// It logs a warning if db has not applied some of the migrations, and returns
// nil: the server can start before them.
//
// A binary deployed on its own has no dir, and gombit db migrate cannot reach
// an in-memory SQLite database. AutoMigrate calls create for both.
func AutoMigrate(ctx context.Context, db *database.DB, dir string, logger *zap.Logger, create func(*database.DB) error) error {
	files, pending, err := state(ctx, db, dir)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return create(db)
	}
	if len(pending) > 0 && logger != nil {
		logger.Warn("migrations not applied, so tables may be missing: run gombit db migrate",
			zap.String("dir", dir), zap.Int("pending", len(pending)), zap.String("first", pending[0].Version+"_"+pending[0].Name))
	}
	return nil
}

// Pending returns the migrations in dir that db has not applied, in order: the
// ones gombit db status lists as pending. There are none without a dir, or for
// an in-memory SQLite database, which gombit db migrate cannot reach.
//
// It only reads db.
func Pending(ctx context.Context, db *database.DB, dir string) ([]MigrationFile, error) {
	_, pending, err := state(ctx, db, dir)
	return pending, err
}

// state returns the migrations dir has for db, and those db has not applied.
func state(ctx context.Context, db *database.DB, dir string) (files, pending []MigrationFile, err error) {
	if ctx == nil {
		return nil, nil, errors.New("migrations: nil context")
	}
	if db == nil || db.DB == nil {
		return nil, nil, errors.New("migrations: nil db")
	}
	// A file that is not named like a migration is for gombit db migrate to
	// refuse.
	files, _, err = ListMigrationFilesWithSkipped(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil // a binary on its own has no migrations
	}
	if err != nil || len(files) == 0 {
		return nil, nil, err
	}
	conn := db.WithContext(ctx)
	if db.Driver() == database.DriverSQLite {
		var file string
		if err := conn.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file).Error; err != nil {
			return nil, nil, fmt.Errorf("migrations: read the database's file: %w", err)
		}
		if file == "" {
			return nil, nil, nil
		}
	}
	if !conn.Migrator().HasTable(&Revision{}) {
		return files, files, nil
	}
	revisions, err := listRevisions(conn)
	if err != nil {
		return nil, nil, err
	}
	return files, pendingFiles(files, appliedVersionSet(revisions)), nil
}
