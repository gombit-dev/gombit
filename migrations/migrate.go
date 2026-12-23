package migrations

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
)

// ApplyOptions configures migrate, rollback, and status commands.
type ApplyOptions struct {
	WorkDir      string
	MigrationDir string
	AtlasBinary  string
	Database     config.DatabaseConfig
	Stdout       io.Writer
	Stderr       io.Writer

	runner commandRunner
	openDB func(config.DatabaseConfig) (*database.DB, error)
	now    func() time.Time
}

func withApplyDefaults(opts ApplyOptions) ApplyOptions {
	if opts.WorkDir == "" {
		opts.WorkDir = "."
	}
	if opts.MigrationDir == "" {
		opts.MigrationDir = defaultMigrationDir
	}
	if opts.AtlasBinary == "" {
		opts.AtlasBinary = defaultAtlasBinary
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.runner == nil {
		opts.runner = execRunner{}
	}
	if opts.openDB == nil {
		opts.openDB = database.Open
	}
	if opts.now == nil {
		opts.now = time.Now
	}
	return opts
}

func resolveMigrationDir(opts ApplyOptions) (string, error) {
	absWorkDir, err := filepath.Abs(opts.WorkDir)
	if err != nil {
		return "", fmt.Errorf("migrations: resolve work dir: %w", err)
	}
	migrationDir := opts.MigrationDir
	if !filepath.IsAbs(migrationDir) {
		migrationDir = filepath.Join(absWorkDir, migrationDir)
	}
	return migrationDir, nil
}

func openConfiguredDB(opts ApplyOptions) (*database.DB, error) {
	db, err := opts.openDB(opts.Database)
	if err != nil {
		return nil, fmt.Errorf("migrations: open database: %w", err)
	}
	return db, nil
}

// Migrate applies pending Atlas migrations and mirrors them into framework_migrations.
//
// After atlas migrate apply, only pending versions that atlas_schema_revisions
// has as applied are recorded. This keeps Gombit's ledger aligned with Atlas
// when the two previously diverged or when Atlas applies a subset. That
// includes an apply that fails: the files before the failing one are
// committed, so they are recorded, as a batch of their own, and the error is
// returned (#481).
func Migrate(ctx context.Context, opts ApplyOptions) error {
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
	atlasURL, err := AtlasURL(opts.Database)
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

	files, skipped, err := listMigrationFiles(migrationDir)
	if err != nil {
		return err
	}
	warnSkippedMigrationFiles(opts.Stderr, skipped)

	revisions, err := listRevisions(db.DB)
	if err != nil {
		return err
	}
	pending := pendingFiles(files, appliedVersionSet(revisions))
	if len(pending) == 0 {
		_, _ = fmt.Fprintln(opts.Stdout, "No pending migrations.")
		return nil
	}

	absWorkDir, err := filepath.Abs(opts.WorkDir)
	if err != nil {
		return fmt.Errorf("migrations: resolve work dir: %w", err)
	}
	args := []string{
		"migrate",
		"apply",
		"--url",
		atlasURL,
		"--dir",
		"file://" + filepath.ToSlash(migrationDir),
		// framework_migrations (and later app tables) make the DB non-empty before Atlas runs.
		"--allow-dirty",
	}
	args = withAtlasRevisionsSchema(opts.Database.Driver, args)
	hints := newHintWriter(opts.Stderr)
	err = opts.runner.Run(ctx, absWorkDir, opts.AtlasBinary, args, opts.Stdout, hints)
	hints.Flush()
	if err != nil {
		err = fmt.Errorf("migrations: atlas migrate apply: %w", err)
		applied, batch, recordErr := recordApplied(db.DB, pending, opts.now().UTC())
		if recordErr != nil {
			return fmt.Errorf("%w; the migrations applied before it are not recorded in %s: %w", err, revisionsTable, recordErr)
		}
		if len(applied) > 0 {
			_, _ = fmt.Fprintf(opts.Stdout, "Applied %d migration(s) in batch %d before the failure.\n", len(applied), batch)
		}
		return err
	}

	applied, batch, err := recordApplied(db.DB, pending, opts.now().UTC())
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		return fmt.Errorf("migrations: atlas migrate apply succeeded but none of the %d pending version(s) appear in %s", len(pending), atlasRevisionsTable)
	}
	if len(applied) < len(pending) {
		_, _ = fmt.Fprintf(opts.Stderr, "migrations: warning: recording %d of %d pending version(s) present in %s\n", len(applied), len(pending), atlasRevisionsTable)
	}
	_, _ = fmt.Fprintf(opts.Stdout, "Applied %d migration(s) in batch %d.\n", len(applied), batch)
	return nil
}

// recordApplied records the pending migrations Atlas has applied as the next
// batch, and returns them and its number. With none, there is no batch.
func recordApplied(db *gorm.DB, pending []MigrationFile, at time.Time) ([]MigrationFile, int, error) {
	applied, err := appliedInAtlas(db, pending)
	if err != nil || len(applied) == 0 {
		return nil, 0, err
	}
	batch, err := nextBatch(db)
	if err != nil {
		return nil, 0, err
	}
	if err := insertBatch(db, batch, applied, at); err != nil {
		return nil, 0, err
	}
	return applied, batch, nil
}
