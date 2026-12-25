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
	// afterDrop: Reset has just emptied the schema, so no migration ran in it,
	// whatever a revisions table elsewhere says.
	afterDrop bool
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
	cfg := opts.Database
	if err := checkDSN(cfg); err != nil {
		return nil, err
	}
	if cfg.Driver == config.DatabaseDriverMySQL {
		cfg.DSN = withMySQLParseTime(cfg.DSN)
	}
	db, err := opts.openDB(cfg)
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
// returned (#481). What is recorded may be the work of another gombit db
// migrate, which a failed apply does not tell apart: Atlas also fails when
// that one holds its lock. The two do not mind each other's records.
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
	// Before the database: that would create framework_migrations, and a SQLite
	// file, for a directory that is not there.
	files, err := ListMigrationFiles(migrationDir)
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

	revisions, err := listRevisions(db.DB)
	if err != nil {
		return err
	}
	pending := pendingFiles(files, appliedVersionSet(revisions))
	if len(pending) == 0 {
		_, _ = fmt.Fprintln(opts.Stdout, "No pending migrations.")
		return nil
	}
	schema, err := ledgerSchema(db.DB, opts.Database.Driver)
	if err != nil {
		return err
	}
	if !opts.afterDrop {
		if err := misplacedAtlasRevisions(db.DB, schema, pending); err != nil {
			return err
		}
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
		fileURL(migrationDir),
		// framework_migrations (and later app tables) make the DB non-empty before Atlas runs.
		"--allow-dirty",
	}
	args = withAtlasRevisionsSchema(schema, args)
	if err := correctAtlasTotals(db.DB, nil); err != nil {
		return err
	}
	_, _ = io.WriteString(opts.Stderr, uncheckedByAtlas(opts.Database))
	hints := newHintWriter(opts.Stderr)
	err = opts.runner.Run(ctx, absWorkDir, opts.AtlasBinary, args, opts.Stdout, hints)
	hints.Flush()
	if err != nil {
		err = fmt.Errorf("migrations: atlas migrate apply: %w", err)
		recordErr := correctAtlasTotals(db.DB, nil)
		var rec record
		if recordErr == nil {
			rec, recordErr = recordApplied(db.DB, pending, opts.now().UTC())
		}
		if recordErr != nil {
			return fmt.Errorf("%w; what is applied is not recorded in %s: %w", err, revisionsTable, recordErr)
		}
		if rec.recorded > 0 {
			_, _ = fmt.Fprintf(opts.Stdout, "Recorded %d applied migration(s) in batch %d.\n", rec.recorded, rec.batch)
		}
		return err
	}

	if err := correctAtlasTotals(db.DB, pending); err != nil {
		return err
	}
	rec, err := recordApplied(db.DB, pending, opts.now().UTC())
	if err != nil {
		return err
	}
	if rec.applied == 0 {
		return fmt.Errorf("migrations: atlas migrate apply succeeded but none of the %d pending version(s) appear in %s", len(pending), atlasRevisionsTable)
	}
	if rec.applied < len(pending) {
		_, _ = fmt.Fprintf(opts.Stderr, "migrations: warning: recording %d of %d pending version(s) present in %s\n", rec.applied, len(pending), atlasRevisionsTable)
	}
	if others := rec.applied - rec.recorded; others > 0 {
		_, _ = fmt.Fprintf(opts.Stdout, "%d migration(s) are already recorded by another gombit db migrate.\n", others)
	}
	if rec.recorded > 0 {
		_, _ = fmt.Fprintf(opts.Stdout, "Applied %d migration(s) in batch %d.\n", rec.recorded, rec.batch)
	}
	return nil
}

// record is what recordApplied did.
type record struct {
	// applied is how many of the migrations Atlas has applied, and recorded
	// how many of those were not in the ledger yet, and are now, as batch.
	applied, recorded, batch int
}

// recordApplied records those of the migrations Atlas has applied as the next
// batch, except what another run recorded since they were read.
func recordApplied(db *gorm.DB, files []MigrationFile, at time.Time) (record, error) {
	atlas, err := listAtlasRevisions(db)
	if err != nil {
		return record{}, err
	}
	applied := appliedInAtlas(atlas, files)
	recorded, err := listRevisions(db)
	if err != nil {
		return record{}, err
	}
	unrecorded := pendingFiles(applied, appliedVersionSet(recorded))
	if len(unrecorded) == 0 {
		return record{applied: len(applied)}, nil
	}
	batch, err := nextBatch(db)
	if err != nil {
		return record{}, err
	}
	if err := insertBatch(db, batch, unrecorded, at); err != nil {
		return record{}, err
	}
	return record{applied: len(applied), recorded: len(unrecorded), batch: batch}, nil
}
