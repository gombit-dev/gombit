package migrations

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const revisionsTable = "framework_migrations"
const atlasRevisionsTable = "atlas_schema_revisions"
const downSubdir = "downs"

var migrationFilePattern = regexp.MustCompile(`^(\d+)_([A-Za-z0-9][A-Za-z0-9_-]*)\.sql$`)
var migrationDownFilePattern = regexp.MustCompile(`^(\d+)_([A-Za-z0-9][A-Za-z0-9_-]*)\.down\.sql$`)

// Revision is one applied migration recorded in framework_migrations (D4).
type Revision struct {
	Version   string    `gorm:"column:version;primaryKey;size:64"`
	Name      string    `gorm:"column:name;size:255;not null"`
	Batch     int       `gorm:"column:batch;not null"`
	AppliedAt time.Time `gorm:"column:applied_at;not null"`
}

// TableName returns the D4 revision table name.
func (Revision) TableName() string {
	return revisionsTable
}

// MigrationFile is one Atlas versioned migration on disk.
type MigrationFile struct {
	Version  string
	Name     string
	UpPath   string
	DownPath string
}

// ParseMigrationFilename parses an Atlas up migration filename.
func ParseMigrationFilename(filename string) (version string, name string, err error) {
	base := filepath.Base(filename)
	matches := migrationFilePattern.FindStringSubmatch(base)
	if matches == nil {
		return "", "", fmt.Errorf("migrations: invalid migration filename %q", base)
	}
	return matches[1], matches[2], nil
}

// ParseDownFilename parses a Gombit companion down migration filename.
func ParseDownFilename(filename string) (version string, name string, err error) {
	base := filepath.Base(filename)
	matches := migrationDownFilePattern.FindStringSubmatch(base)
	if matches == nil {
		return "", "", fmt.Errorf("migrations: invalid down migration filename %q", base)
	}
	return matches[1], matches[2], nil
}

// DownFilename returns the companion down filename (basename) for an up migration file.
func DownFilename(upFilename string) (string, error) {
	version, name, err := ParseMigrationFilename(upFilename)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s_%s.down.sql", version, name), nil
}

// DownPath returns the path to the Gombit-owned down SQL for an up migration.
// Downs live under <migrationDir>/downs/ so Atlas never scans them (Atlas panics
// on golang-migrate-style .down.sql files in the versioned migration directory).
func DownPath(migrationDir string, version string, name string) string {
	return filepath.Join(migrationDir, downSubdir, fmt.Sprintf("%s_%s.down.sql", version, name))
}

// UnrecognizedFilesError reports *.sql files in a migration directory that are
// not named like a migration. Atlas runs every *.sql file directly in the
// directory, whatever its name, so one that Gombit left out of its list would
// still be applied, without being recorded, rolled back or verified.
type UnrecognizedFilesError struct {
	Files []string
}

func (e *UnrecognizedFilesError) Error() string {
	quoted := make([]string, len(e.Files))
	for i, name := range e.Files {
		quoted[i] = strconv.Quote(name)
	}
	return fmt.Sprintf("migrations: not named like a migration: %s; Atlas would run them, and gombit could not record or roll them back; "+
		"rename a migration to <version>_<name>.sql, with only letters, digits, _ and - in the name, and the same version if it is already applied; "+
		"move a down migration to %s/<version>_<name>.down.sql; then run gombit db hash", strings.Join(quoted, ", "), downSubdir)
}

// missingDirError is a migration directory that does not exist. It is not an
// empty one, or a typo in --dir would look like a database that is up to date.
type missingDirError struct {
	dir string
	err error
}

func (e *missingDirError) Error() string {
	return fmt.Sprintf("migrations: the migration directory %s does not exist: check --dir, and that you are in the root of the app", e.dir)
}

func (e *missingDirError) Unwrap() error { return e.err }

// ListMigrationFiles lists Atlas up migrations in dir, with optional down paths.
// Companion downs live under downs/ and are not listed as up files. It returns
// an *UnrecognizedFilesError when dir has a *.sql file it cannot list, and an
// error that wraps os.ErrNotExist when there is no dir.
func ListMigrationFiles(dir string) ([]MigrationFile, error) {
	files, unrecognized, err := ListMigrationFilesWithSkipped(dir)
	if err != nil {
		return nil, err
	}
	if len(unrecognized) > 0 {
		return nil, &UnrecognizedFilesError{Files: unrecognized}
	}
	return files, nil
}

// ListMigrationFilesWithSkipped lists the up migrations in dir like
// ListMigrationFiles, and returns the names of the *.sql files it cannot list
// instead of failing. Atlas does not skip those: do not apply dir while there
// are any.
func ListMigrationFilesWithSkipped(dir string) ([]MigrationFile, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, &missingDirError{dir: dir, err: err}
		}
		return nil, nil, fmt.Errorf("migrations: read dir: %w", err)
	}

	files := make([]MigrationFile, 0, len(entries))
	skipped := make([]string, 0)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "atlas.sum" {
			continue
		}
		if strings.HasSuffix(name, ".down.sql") {
			// Atlas would run it as an up migration.
			skipped = append(skipped, name)
			continue
		}
		version, migName, err := ParseMigrationFilename(name)
		if err != nil {
			if strings.HasSuffix(name, ".sql") {
				skipped = append(skipped, name)
			}
			continue
		}
		downPath := DownPath(dir, version, migName)
		if _, statErr := os.Stat(downPath); errors.Is(statErr, os.ErrNotExist) {
			downPath = ""
		} else if statErr != nil {
			return nil, nil, fmt.Errorf("migrations: stat down file: %w", statErr)
		}
		files = append(files, MigrationFile{
			Version:  version,
			Name:     migName,
			UpPath:   filepath.Join(dir, name),
			DownPath: downPath,
		})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Version == files[j].Version {
			return files[i].Name < files[j].Name
		}
		return files[i].Version < files[j].Version
	})
	return files, skipped, nil
}

func ensureRevisionsTable(db *gorm.DB) error {
	if db == nil {
		return errors.New("migrations: nil db")
	}
	// Two runs that find an empty database both create the table, and all but one
	// fail, with an error that depends on the driver. The table is there by then,
	// so the second try has nothing to create. It is the one to tell of any other
	// error, and to log it.
	quiet := db.Session(&gorm.Session{Logger: logger.Discard})
	if quiet.AutoMigrate(&Revision{}) == nil {
		return nil
	}
	if err := db.AutoMigrate(&Revision{}); err != nil {
		return fmt.Errorf("migrations: ensure %s: %w", revisionsTable, err)
	}
	return nil
}

func listRevisions(db *gorm.DB) ([]Revision, error) {
	var revisions []Revision
	if err := db.Order("version asc").Find(&revisions).Error; err != nil {
		return nil, fmt.Errorf("migrations: list revisions: %w", err)
	}
	return revisions, nil
}

func appliedVersionSet(revisions []Revision) map[string]Revision {
	out := make(map[string]Revision, len(revisions))
	for _, rev := range revisions {
		out[rev.Version] = rev
	}
	return out
}

func nextBatch(db *gorm.DB) (int, error) {
	var maxBatch *int
	if err := db.Model(&Revision{}).Select("MAX(batch)").Scan(&maxBatch).Error; err != nil {
		return 0, fmt.Errorf("migrations: max batch: %w", err)
	}
	if maxBatch == nil {
		return 1, nil
	}
	return *maxBatch + 1, nil
}

// insertBatch records files as applied. One another gombit db migrate has
// recorded in the meantime keeps the row it has.
func insertBatch(db *gorm.DB, batch int, files []MigrationFile, appliedAt time.Time) error {
	if len(files) == 0 {
		return nil
	}
	revisions := make([]Revision, 0, len(files))
	for _, file := range files {
		revisions = append(revisions, Revision{
			Version:   file.Version,
			Name:      file.Name,
			Batch:     batch,
			AppliedAt: appliedAt,
		})
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&revisions).Error; err != nil {
		return fmt.Errorf("migrations: insert batch %d: %w", batch, err)
	}
	return nil
}

func lastBatch(db *gorm.DB) (int, []Revision, error) {
	var maxBatch *int
	if err := db.Model(&Revision{}).Select("MAX(batch)").Scan(&maxBatch).Error; err != nil {
		return 0, nil, fmt.Errorf("migrations: max batch: %w", err)
	}
	if maxBatch == nil {
		return 0, nil, nil
	}
	var revisions []Revision
	if err := db.Where("batch = ?", *maxBatch).Order("version desc").Find(&revisions).Error; err != nil {
		return 0, nil, fmt.Errorf("migrations: list batch %d: %w", *maxBatch, err)
	}
	return *maxBatch, revisions, nil
}

func deleteRevisions(db *gorm.DB, versions []string) error {
	if len(versions) == 0 {
		return nil
	}
	if err := db.Where("version IN ?", versions).Delete(&Revision{}).Error; err != nil {
		return fmt.Errorf("migrations: delete revisions: %w", err)
	}
	return nil
}

func deleteAtlasRevisions(db *gorm.DB, versions []string) error {
	if len(versions) == 0 {
		return nil
	}
	if !db.Migrator().HasTable(atlasRevisionsTable) {
		return nil
	}
	if err := db.Exec(
		fmt.Sprintf("DELETE FROM %s WHERE version IN ?", atlasRevisionsTable),
		versions,
	).Error; err != nil {
		return fmt.Errorf("migrations: delete atlas revisions: %w", err)
	}
	return nil
}

// atlasRevision is the part of an atlas_schema_revisions row that says how
// much of a migration ran.
//
// A migration that failed partway outside a transaction keeps a row: always on
// MySQL, which commits DDL as it goes, and elsewhere for a file with
// `-- atlas:txmode none`. Atlas runs the rest of it on the next apply,
// also after `atlas migrate set`.
type atlasRevision struct {
	Version string
	// Applied is how many statements ran, and Total how many the file had
	// when Atlas first ran it: a repair that adds or removes one leaves Total
	// as it was. Both are 0 for a baseline and a version marked by `atlas
	// migrate set`.
	Applied int
	Total   int
	// PartialHashes is a JSON list of the statements that ran, which Atlas
	// clears when the file is finished.
	PartialHashes []byte
}

// partial reports whether a part of the migration is still to run. The counts
// alone do not say: see Total.
func (r atlasRevision) partial() bool {
	return r.ran() || r.Applied == 0 && r.Total > 0
}

// ran reports whether a part of the migration ran, and only a part.
func (r atlasRevision) ran() bool {
	switch strings.TrimSpace(string(r.PartialHashes)) {
	case "", "null", "[]":
		return false
	}
	return true
}

func listAtlasRevisions(db *gorm.DB) ([]atlasRevision, error) {
	if db == nil || !db.Migrator().HasTable(atlasRevisionsTable) {
		return nil, nil
	}
	var revisions []atlasRevision
	if err := db.Table(atlasRevisionsTable).Select("version", "applied", "total", "partial_hashes").Order("version asc").Find(&revisions).Error; err != nil {
		return nil, fmt.Errorf("migrations: list atlas revisions: %w", err)
	}
	return revisions, nil
}

// correctAtlasTotals makes Total agree with what is left of each migration.
// Atlas goes by the counts, so after a repair that changed the number of
// statements it panics on a finished migration whose counts differ, and skips
// the rest of an unfinished one whose counts happen to be equal.
//
// done are migrations known to be finished, because Atlas ran them and
// succeeded. One that was repaired by removing all it had is only known so.
func correctAtlasTotals(db *gorm.DB, done []MigrationFile) error {
	revisions, err := listAtlasRevisions(db)
	if err != nil {
		return err
	}
	finished := make(map[string]bool, len(done))
	for _, file := range done {
		finished[file.Version] = true
	}
	for _, rev := range revisions {
		total := rev.Total
		switch {
		case rev.ran() && rev.Applied == rev.Total:
			total = rev.Applied + 1
		case !rev.partial(), !rev.ran() && finished[rev.Version]:
			total = rev.Applied
		}
		if total == rev.Total {
			continue
		}
		// Only the row as it was read: another run may be at work on it.
		if err := db.Table(atlasRevisionsTable).
			Where("version = ? AND applied = ? AND total = ?", rev.Version, rev.Applied, rev.Total).
			UpdateColumn("total", total).Error; err != nil {
			return fmt.Errorf("migrations: correct the atlas revision of %s: %w", rev.Version, err)
		}
	}
	return nil
}

// appliedInAtlas is the files Atlas has applied, all of each.
func appliedInAtlas(revisions []atlasRevision, files []MigrationFile) []MigrationFile {
	applied := make(map[string]bool, len(revisions))
	for _, rev := range revisions {
		applied[rev.Version] = !rev.partial()
	}
	var out []MigrationFile
	for _, file := range files {
		if applied[file.Version] {
			out = append(out, file)
		}
	}
	return out
}

// errLedgerBehind is a database where framework_migrations does not have the
// last migration Atlas ran, so the latest batch is not the latest change.
var errLedgerBehind = errors.New("migrations: " + revisionsTable + " is behind Atlas")

// ledgerBehind is an errLedgerBehind that names those migrations and says what
// to do, or nil when there are none.
//
// One that is applied and not recorded is what a gombit db migrate that was
// killed leaves, or one that failed before #481. One that is applied in part
// cannot be recorded, and Atlas refuses to run anything older than it: were an
// earlier migration rolled back, no later migrate could apply it again.
func ledgerBehind(db *gorm.DB, files []MigrationFile, recorded []Revision) error {
	revisions, err := listAtlasRevisions(db)
	if err != nil {
		return err
	}
	inLedger := appliedVersionSet(recorded)
	if unrecorded := appliedInAtlas(revisions, pendingFiles(files, inLedger)); len(unrecorded) > 0 {
		names := make([]string, len(unrecorded))
		for i, file := range unrecorded {
			names[i] = file.Version + "_" + file.Name
		}
		return fmt.Errorf("%w: %s applied but not recorded; run gombit db migrate to record what is applied", errLedgerBehind, strings.Join(names, ", "))
	}
	for _, rev := range revisions {
		if _, ok := inLedger[rev.Version]; !ok && rev.partial() {
			return fmt.Errorf("%w: %s failed after %d statement(s); fix the rest of it and run gombit db migrate", errLedgerBehind, rev.Version, rev.Applied)
		}
	}
	return nil
}

func pendingFiles(files []MigrationFile, applied map[string]Revision) []MigrationFile {
	pending := make([]MigrationFile, 0)
	for _, file := range files {
		if _, ok := applied[file.Version]; !ok {
			pending = append(pending, file)
		}
	}
	return pending
}
