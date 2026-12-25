package migrations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
)

func TestMigrateRollbackStatusSQLiteRoundTrip(t *testing.T) {
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"),
		"CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL);")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260101000000_create_widgets.down.sql"),
		"DROP TABLE widgets;")
	writeFile(t, filepath.Join(migrationDir, "20260102000000_add_widget_note.sql"),
		"ALTER TABLE widgets ADD COLUMN note TEXT;")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260102000000_add_widget_note.down.sql"),
		"ALTER TABLE widgets DROP COLUMN note;")

	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn}
	runner := &applyFakeAtlas{t: t}
	fixedNow := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)
	stdout := new(bytes.Buffer)

	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: "database/migrations",
		AtlasBinary:  "atlas",
		Database:     cfg,
		Stdout:       stdout,
		Stderr:       io.Discard,
		runner:       runner,
		now:          func() time.Time { return fixedNow },
	}

	if err := Status(context.Background(), opts); err != nil {
		t.Fatalf("Status() before migrate error = %v", err)
	}
	if !strings.Contains(stdout.String(), "pending") || !strings.Contains(stdout.String(), "20260101000000") {
		t.Fatalf("status before migrate = %q, want pending migrations", stdout.String())
	}
	stdout.Reset()

	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if !strings.Contains(stdout.String(), "Applied 2 migration(s) in batch 1") {
		t.Fatalf("migrate stdout = %q", stdout.String())
	}
	if len(runner.applyCalls) != 1 {
		t.Fatalf("atlas apply calls = %d, want 1", len(runner.applyCalls))
	}
	stdout.Reset()

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	if !db.Migrator().HasTable("widgets") {
		t.Fatal("expected widgets table after migrate")
	}
	revisions, err := listRevisions(db.DB)
	if err != nil {
		t.Fatalf("listRevisions() error = %v", err)
	}
	if len(revisions) != 2 || revisions[0].Batch != 1 || revisions[0].AppliedAt.UTC() != fixedNow {
		t.Fatalf("revisions = %#v", revisions)
	}
	if !db.Migrator().HasTable(atlasRevisionsTable) {
		t.Fatal("expected atlas_schema_revisions after fake apply")
	}

	if err := Status(context.Background(), opts); err != nil {
		t.Fatalf("Status() after migrate error = %v", err)
	}
	if !strings.Contains(stdout.String(), "applied") || strings.Contains(stdout.String(), "pending\t") {
		t.Fatalf("status after migrate = %q", stdout.String())
	}
	stdout.Reset()

	if err := Rollback(context.Background(), opts); err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	if !strings.Contains(stdout.String(), "Rolled back batch 1 (2 migration(s))") {
		t.Fatalf("rollback stdout = %q", stdout.String())
	}
	if db.Migrator().HasTable("widgets") {
		t.Fatal("widgets table should be gone after rollback")
	}
	revisions, err = listRevisions(db.DB)
	if err != nil {
		t.Fatalf("listRevisions() after rollback error = %v", err)
	}
	if len(revisions) != 0 {
		t.Fatalf("revisions after rollback = %#v", revisions)
	}
	var atlasCount int64
	if err := db.Table(atlasRevisionsTable).Count(&atlasCount).Error; err != nil {
		t.Fatalf("count atlas revisions: %v", err)
	}
	if atlasCount != 0 {
		t.Fatalf("atlas revisions after rollback = %d, want 0", atlasCount)
	}
	stdout.Reset()

	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() after rollback error = %v", err)
	}
	if !db.Migrator().HasTable("widgets") {
		t.Fatal("expected widgets table after re-migrate")
	}
}

func TestMigrateNoPending(t *testing.T) {
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn}
	stdout := new(bytes.Buffer)
	runner := &applyFakeAtlas{t: t}

	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: migrationDir,
		Database:     cfg,
		Stdout:       stdout,
		runner:       runner,
	}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if !strings.Contains(stdout.String(), "No pending migrations") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if len(runner.applyCalls) != 0 {
		t.Fatalf("unexpected atlas apply calls: %d", len(runner.applyCalls))
	}
}

func TestRollbackMissingDownFails(t *testing.T) {
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"),
		"CREATE TABLE widgets (id INTEGER PRIMARY KEY);")

	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn}
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: migrationDir,
		Database:     cfg,
		Stdout:       io.Discard,
		runner:       &applyFakeAtlas{t: t},
	}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	err := Rollback(context.Background(), opts)
	if err == nil {
		t.Fatal("Rollback() error = nil, want missing down error")
	}
	if !strings.Contains(err.Error(), "missing down migration") {
		t.Fatalf("Rollback() error = %q", err)
	}
}

// TestMissingMigrationDirIsAnError is issue #705: a typo in --dir looked like a
// database with nothing to migrate.
func TestMissingMigrationDirIsAnError(t *testing.T) {
	workDir := t.TempDir()
	dbFile := filepath.Join(workDir, "app.db")
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: "database/migration",
		Database:     config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + dbFile},
	}
	ctx := context.Background()
	for name, run := range map[string]func() error{
		"migrate":  func() error { return Migrate(ctx, opts) },
		"rollback": func() error { return Rollback(ctx, opts) },
		"status":   func() error { return Status(ctx, opts) },
		"reset":    func() error { return Reset(ctx, ResetOptions{ApplyOptions: opts}) },
		"check":    func() error { _, err := InspectDatabase(ctx, opts); return err },
	} {
		err := run()
		if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), filepath.Join(workDir, "database", "migration")+" does not exist") {
			t.Errorf("%s = %v, want the missing directory", name, err)
		}
		if _, err := os.Stat(dbFile); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s opened the database (stat: %v)", name, err)
		}
	}
}

func TestRollbackNothingToDo(t *testing.T) {
	workDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workDir, "database", "migrations"), 0o750); err != nil {
		t.Fatal(err)
	}
	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	stdout := new(bytes.Buffer)
	err := Rollback(context.Background(), ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: filepath.Join(workDir, "database", "migrations"),
		Database:     config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn},
		Stdout:       stdout,
	})
	if err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	if !strings.Contains(stdout.String(), "Nothing to roll back") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestMigrateRecordsOnlyVersionsPresentInAtlas(t *testing.T) {
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"),
		"CREATE TABLE widgets (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(migrationDir, "20260102000000_create_gadgets.sql"),
		"CREATE TABLE gadgets (id INTEGER PRIMARY KEY);")

	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn}
	stderr := new(bytes.Buffer)
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: migrationDir,
		Database:     cfg,
		Stdout:       io.Discard,
		Stderr:       stderr,
		runner: &applyFakeAtlas{
			t:             t,
			applyVersions: map[string]bool{"20260101000000": true},
		},
	}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	revisions, err := listRevisions(db.DB)
	if err != nil {
		t.Fatalf("listRevisions() error = %v", err)
	}
	if len(revisions) != 1 || revisions[0].Version != "20260101000000" {
		t.Fatalf("revisions = %#v, want only 20260101000000", revisions)
	}
	if !strings.Contains(stderr.String(), "recording 1 of 2 pending") {
		t.Fatalf("stderr = %q, want partial-record warning", stderr.String())
	}
}

// Note: a happy-path multi-statement SQLite test is intentionally not here.
// mattn/go-sqlite3 already executes a multi-statement string sequentially in
// one Exec, and Rollback runs inside a transaction on SQLite, so such a test
// would pass identically before and after the statement-splitting fix for
// #249 and prove nothing. The real regression coverage for that fix is
// TestMigrateRollbackStatusMySQL (migrations/integration_test.go, requires a
// live MySQL DSN) and the statement-numbering check below.

func TestRollbackMidStatementFailureNamesStatementNumber(t *testing.T) {
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"),
		"CREATE TABLE widgets (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260101000000_create_widgets.down.sql"),
		"DROP TABLE widgets;\nTHIS IS NOT VALID SQL;")

	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn}
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: migrationDir,
		Database:     cfg,
		Stdout:       io.Discard,
		runner:       &applyFakeAtlas{t: t},
	}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	err := Rollback(context.Background(), opts)
	if err == nil {
		t.Fatal("Rollback() error = nil, want second-statement failure")
	}
	if !strings.Contains(err.Error(), "execute statement 2 of") {
		t.Fatalf("Rollback() error = %q, want it to name the failing statement", err)
	}
	if !strings.Contains(err.Error(), "framework_migrations unchanged") {
		t.Fatalf("Rollback() error = %q, want unchanged revisions guidance", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	if !db.Migrator().HasTable("widgets") {
		t.Fatal("expected widgets table to remain: rollback runs in a transaction on SQLite, so the successful first statement must be rolled back too")
	}
}

func TestRollbackMidBatchFailureAbortsTransaction(t *testing.T) {
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_create_widgets.sql"),
		"CREATE TABLE widgets (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260101000000_create_widgets.down.sql"),
		"THIS IS NOT VALID SQL;")
	writeFile(t, filepath.Join(migrationDir, "20260102000000_create_gadgets.sql"),
		"CREATE TABLE gadgets (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260102000000_create_gadgets.down.sql"),
		"DROP TABLE gadgets;")

	dsn := "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn}
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: migrationDir,
		Database:     cfg,
		Stdout:       io.Discard,
		runner:       &applyFakeAtlas{t: t},
	}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	err := Rollback(context.Background(), opts)
	if err == nil {
		t.Fatal("Rollback() error = nil, want mid-batch failure")
	}
	if !strings.Contains(err.Error(), "framework_migrations unchanged") {
		t.Fatalf("Rollback() error = %q, want unchanged revisions guidance", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()
	if !db.Migrator().HasTable("widgets") || !db.Migrator().HasTable("gadgets") {
		t.Fatal("expected both tables to remain after aborted transactional rollback")
	}
	revisions, err := listRevisions(db.DB)
	if err != nil {
		t.Fatalf("listRevisions() error = %v", err)
	}
	if len(revisions) != 2 {
		t.Fatalf("revisions len = %d, want 2 after aborted rollback", len(revisions))
	}
}

// failingMigration is an app with migration a applied as batch 1, and b and c
// pending, of which c fails.
func failingMigration(t *testing.T) (ApplyOptions, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	workDir := t.TempDir()
	migrationDir := filepath.Join(workDir, "database", "migrations")
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	opts := ApplyOptions{
		WorkDir:      workDir,
		MigrationDir: migrationDir,
		Database:     config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"},
		Stdout:       stdout,
		Stderr:       stderr,
		runner:       &applyFakeAtlas{t: t},
	}
	writeFile(t, filepath.Join(migrationDir, "20260101000000_a.sql"), "CREATE TABLE a (id INTEGER PRIMARY KEY);")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260101000000_a.down.sql"), "DROP TABLE a;")
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	writeFile(t, filepath.Join(migrationDir, "20260102000000_b.sql"), "CREATE TABLE b (id INTEGER PRIMARY KEY, a_id INTEGER REFERENCES a(id));")
	writeFile(t, filepath.Join(migrationDir, "downs", "20260102000000_b.down.sql"), "DROP TABLE b;")
	writeFile(t, filepath.Join(migrationDir, "20260103000000_c.sql"), "INSERT INTO nope (id) VALUES (1);")
	stdout.Reset()
	return opts, stdout, stderr
}

func recordedBatches(t *testing.T, opts ApplyOptions) string {
	t.Helper()
	db, err := database.Open(opts.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	revisions, err := listRevisions(db.DB)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, rev := range revisions {
		out = append(out, fmt.Sprintf("%s:%d", rev.Name, rev.Batch))
	}
	return strings.Join(out, " ")
}

// A migrate that fails partway records what it applied before the failure, so
// status and rollback see it (#481).
func TestMigrateRecordsWhatAFailedApplyApplied(t *testing.T) {
	opts, stdout, stderr := failingMigration(t)
	for range 2 { // the second time, only c is left to try
		if err := Migrate(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "atlas migrate apply") {
			t.Fatalf("Migrate() error = %v, want the failed apply", err)
		}
		if got := recordedBatches(t, opts); got != "a:1 b:2" {
			t.Fatalf("recorded = %q, want a:1 b:2", got)
		}
	}
	if got := strings.Count(stdout.String(), "Recorded 1 applied migration(s) in batch 2."); got != 1 {
		t.Fatalf("stdout = %q, want one report of b", stdout.String())
	}

	stdout.Reset()
	if err := Status(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "pending  20260102000000") || !strings.Contains(stdout.String(), "pending  20260103000000") || strings.Contains(stderr.String(), "not recorded") {
		t.Fatalf("status = %q, stderr = %q, want only c pending", stdout.String(), stderr.String())
	}

	if err := Rollback(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if got := recordedBatches(t, opts); got != "a:1" {
		t.Fatalf("recorded after rollback = %q, want a:1", got)
	}
}

// A database left as #481 did, or by a migrate that was killed: b is applied
// and not recorded. Rolling back the latest batch would drop a from under it.
func TestRollbackRefusesAnUnrecordedMigration(t *testing.T) {
	opts, _, stderr := failingMigration(t)
	ctx := context.Background()
	if err := Migrate(ctx, opts); err == nil {
		t.Fatal("Migrate() error = nil, want the failed apply")
	}
	db, err := database.Open(opts.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := deleteRevisions(db.DB, []string{"20260102000000"}); err != nil {
		t.Fatal(err)
	}

	const want = "20260102000000_b applied but not recorded; run gombit db migrate"
	if err := Rollback(ctx, opts); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Rollback() error = %v, want it to contain %q", err, want)
	}
	if !db.Migrator().HasTable("a") {
		t.Fatal("the refused rollback dropped a")
	}
	if err := Status(ctx, opts); err != nil || !strings.Contains(stderr.String(), want) {
		t.Fatalf("Status() error = %v, stderr = %q, want a warning", err, stderr.String())
	}

	// c still fails, and b is recorded all the same.
	if err := Migrate(ctx, opts); err == nil {
		t.Fatal("Migrate() error = nil, want the failed apply")
	}
	if got := recordedBatches(t, opts); got != "a:1 b:2" {
		t.Fatalf("recorded = %q, want a:1 b:2", got)
	}
	if err := Rollback(ctx, opts); err != nil {
		t.Fatal(err)
	}
}

// Rolling b back from under a c that is applied in part leaves Atlas a history
// it refuses to add b to again.
func TestRollbackRefusesUnderAPartialMigration(t *testing.T) {
	opts, _, stderr := failingMigration(t)
	ctx := context.Background()
	if err := Migrate(ctx, opts); err == nil {
		t.Fatal("Migrate() error = nil, want the failed apply")
	}
	db, err := database.Open(opts.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Exec("INSERT INTO " + atlasRevisionsTable + " (version, description, type, applied, total, partial_hashes) VALUES ('20260103000000', 'c', 2, 1, 2, '[\"h1:x\"]')").Error; err != nil {
		t.Fatal(err)
	}
	const want = "20260103000000 failed after 1 statement(s); fix the rest of it and run gombit db migrate"
	if err := Rollback(ctx, opts); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Rollback() error = %v, want it to contain %q", err, want)
	}
	if got := recordedBatches(t, opts); got != "a:1 b:2" || !db.Migrator().HasTable("b") {
		t.Fatalf("recorded = %q, want the refused rollback to change nothing", got)
	}
	if err := Status(ctx, opts); err != nil || !strings.Contains(stderr.String(), want) {
		t.Fatalf("Status() error = %v, stderr = %q, want a warning", err, stderr.String())
	}
}

// overlappingRunner is Atlas while another gombit db migrate records versions.
type overlappingRunner struct {
	applyFakeAtlas
	db       config.DatabaseConfig
	versions []string
}

func (r *overlappingRunner) Run(ctx context.Context, dir string, name string, args []string, stdout io.Writer, stderr io.Writer) error {
	if err := r.applyFakeAtlas.Run(ctx, dir, name, args, stdout, stderr); err != nil {
		return err
	}
	db, err := database.Open(r.db)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var files []MigrationFile
	for _, version := range r.versions {
		files = append(files, MigrationFile{Version: version, Name: "other"})
	}
	return insertBatch(db.DB, 7, files, time.Now())
}

// A migrate that fails on Atlas's lock records what the one holding it has
// applied so far. That one succeeds all the same.
func TestMigrateBesideAnotherThatRecords(t *testing.T) {
	for name, tc := range map[string]struct {
		versions     []string
		stdout, want string
	}{
		"some": {[]string{"20260101000000"}, "Applied 1 migration(s) in batch 8.", "other:7 b:8"},
		"all":  {[]string{"20260101000000", "20260102000000"}, "2 migration(s) are already recorded", "other:7 other:7"},
	} {
		t.Run(name, func(t *testing.T) {
			workDir := t.TempDir()
			stdout := new(bytes.Buffer)
			opts := ApplyOptions{
				WorkDir:  workDir,
				Database: config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"},
				Stdout:   stdout,
			}
			opts.runner = &overlappingRunner{applyFakeAtlas: applyFakeAtlas{t: t}, db: opts.Database, versions: tc.versions}
			dir := filepath.Join(workDir, filepath.FromSlash(defaultMigrationDir))
			writeFile(t, filepath.Join(dir, "20260101000000_a.sql"), "CREATE TABLE a (id INTEGER PRIMARY KEY);")
			writeFile(t, filepath.Join(dir, "20260102000000_b.sql"), "CREATE TABLE b (id INTEGER PRIMARY KEY);")
			if err := Migrate(context.Background(), opts); err != nil {
				t.Fatalf("Migrate() error = %v, want nil: every migration is applied", err)
			}
			if got := recordedBatches(t, opts); got != tc.want || !strings.Contains(stdout.String(), tc.stdout) {
				t.Fatalf("recorded = %q, stdout = %q, want %q and %q", got, stdout.String(), tc.want, tc.stdout)
			}
		})
	}
}

// The gap between reading the ledger and adding to it.
func TestInsertBatchKeepsARecordedVersion(t *testing.T) {
	db, err := database.Open(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + filepath.Join(t.TempDir(), "app.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := ensureRevisionsTable(db.DB); err != nil {
		t.Fatal(err)
	}
	a, b := MigrationFile{Version: "1", Name: "a"}, MigrationFile{Version: "2", Name: "b"}
	if err := insertBatch(db.DB, 1, []MigrationFile{a}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := insertBatch(db.DB, 2, []MigrationFile{a, b}, time.Now()); err != nil {
		t.Fatal(err)
	}
	revisions, err := listRevisions(db.DB)
	if err != nil || len(revisions) != 2 || revisions[0].Batch != 1 || revisions[1].Batch != 2 {
		t.Fatalf("revisions = %+v, %v, want a in batch 1 and b in batch 2", revisions, err)
	}
}

// The rows are what Atlas writes.
func TestAppliedInAtlas(t *testing.T) {
	var (
		revisions []atlasRevision
		files     = []MigrationFile{{Version: "0", Name: "not_there"}}
		want      []string
	)
	for i, row := range []struct {
		name           string
		applied, total int
		hashes         string
		want           bool
	}{
		{"executed", 3, 3, "null", true},
		{"sql_null", 3, 3, "", true},
		{"baseline_or_set", 0, 0, "null", true},
		// Atlas keeps the total of the file it first saw.
		{"repaired_by_removing", 1, 2, "null", true},
		{"repaired_by_adding", 3, 2, "null", true},
		// atlas migrate set leaves both as they are, and Atlas runs the rest.
		{"failed_partway", 1, 3, `["h1:x"]`, false},
		{"failed_again_with_more", 2, 2, `["h1:x", "h1:y"]`, false},
		{"failed_at_once", 0, 1, "null", false},
	} {
		version := fmt.Sprint(i + 1)
		revisions = append(revisions, atlasRevision{Version: version, Applied: row.applied, Total: row.total, PartialHashes: []byte(row.hashes)})
		files = append(files, MigrationFile{Version: version, Name: row.name})
		if row.want {
			want = append(want, row.name)
		}
	}
	var got []string
	for _, file := range appliedInAtlas(revisions, files) {
		got = append(got, file.Name)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("applied = %v, want %v", got, want)
	}
}

type applyFakeAtlas struct {
	t             *testing.T
	applyCalls    [][]string
	applyVersions map[string]bool
}

func (r *applyFakeAtlas) Run(ctx context.Context, dir string, name string, args []string, stdout io.Writer, stderr io.Writer) error {
	r.t.Helper()
	if len(args) < 2 || args[0] != "migrate" {
		return fmt.Errorf("unexpected args: %v", args)
	}
	switch args[1] {
	case "apply":
		r.applyCalls = append(r.applyCalls, append([]string{}, args...))
		return r.apply(dir, args, stdout)
	case "status":
		_, _ = io.WriteString(stdout, "fake atlas status\n")
		return nil
	default:
		return fmt.Errorf("unexpected atlas subcommand: %v", args)
	}
}

func (r *applyFakeAtlas) apply(workDir string, args []string, stdout io.Writer) error {
	r.t.Helper()
	urlValue, dirURL, err := parseAtlasURLAndDir(args)
	if err != nil {
		return err
	}
	migrationDir := strings.TrimPrefix(dirURL, "file://")
	if !filepath.IsAbs(migrationDir) {
		migrationDir = filepath.Join(workDir, migrationDir)
	}

	dsn := strings.TrimPrefix(urlValue, "sqlite://")
	db, err := database.Open(config.DatabaseConfig{
		Driver: config.DatabaseDriverSQLite,
		DSN:    "file:" + dsn,
	})
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec(fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %s (
  version varchar(255) PRIMARY KEY,
  description text,
  type integer NOT NULL,
  applied integer NOT NULL,
  total integer NOT NULL,
  partial_hashes json
)`, atlasRevisionsTable)).Error; err != nil {
		return err
	}

	files, err := ListMigrationFiles(migrationDir)
	if err != nil {
		return err
	}
	var existing []string
	if err := db.Table(atlasRevisionsTable).Select("version").Find(&existing).Error; err != nil {
		return err
	}
	applied := make(map[string]struct{}, len(existing))
	for _, version := range existing {
		applied[version] = struct{}{}
	}

	for _, file := range files {
		if _, ok := applied[file.Version]; ok {
			continue
		}
		if r.applyVersions != nil && !r.applyVersions[file.Version] {
			continue
		}
		sqlBytes, err := os.ReadFile(file.UpPath)
		if err != nil {
			return err
		}
		if err := db.Exec(string(sqlBytes)).Error; err != nil {
			return err
		}
		if err := db.Exec(
			fmt.Sprintf("INSERT INTO %s (version, description, type, applied, total) VALUES (?, ?, 2, 1, 1)", atlasRevisionsTable),
			file.Version,
			file.Name,
		).Error; err != nil {
			return err
		}
	}
	_, _ = io.WriteString(stdout, "fake atlas apply ok\n")
	return nil
}

func parseAtlasURLAndDir(args []string) (atlasURL string, dirURL string, err error) {
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--url":
			atlasURL = args[i+1]
		case "--dir":
			dirURL = args[i+1]
		}
	}
	if atlasURL == "" || dirURL == "" {
		return "", "", fmt.Errorf("missing --url/--dir in %v", args)
	}
	return atlasURL, dirURL, nil
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestCorrectAtlasTotals: Atlas panics on a finished migration whose counts
// differ, and skips the rest of an unfinished one whose counts are equal.
func TestCorrectAtlasTotals(t *testing.T) {
	db, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "totals.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := correctAtlasTotals(db.DB, nil); err != nil {
		t.Fatalf("without the table of Atlas: %v", err)
	}
	if err := db.Exec("CREATE TABLE " + atlasRevisionsTable + " (version text PRIMARY KEY, applied integer, total integer, partial_hashes json)").Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name           string
		applied, total int
		hashes         any
		// want is the total after a failed apply, and done after one that
		// succeeded.
		want, done int
	}{
		{"executed", 2, 2, "null", 2, 2},
		{"baseline_or_set", 0, 0, nil, 0, 0},
		{"repaired_by_removing", 1, 2, "null", 1, 1},
		{"repaired_by_adding", 3, 2, "null", 3, 3},
		{"failed_partway", 1, 3, `["h1:x"]`, 3, 3},
		{"failed_again_with_more", 2, 2, `["h1:x", "h1:y"]`, 3, 3},
		{"failed_at_once", 0, 1, "null", 1, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			if err := db.Exec("DELETE FROM " + atlasRevisionsTable).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO "+atlasRevisionsTable+" VALUES ('1', ?, ?, ?)", row.applied, row.total, row.hashes).Error; err != nil {
				t.Fatal(err)
			}
			for _, step := range []struct {
				files []MigrationFile
				want  int
			}{{nil, row.want}, {[]MigrationFile{{Version: "1"}}, row.done}} {
				if err := correctAtlasTotals(db.DB, step.files); err != nil {
					t.Fatal(err)
				}
				got, err := listAtlasRevisions(db.DB)
				if err != nil || len(got) != 1 || got[0].Total != step.want || got[0].Applied != row.applied {
					t.Fatalf("done %v: revisions = %+v, %v, want %d of %d", step.files, got, err, row.applied, step.want)
				}
			}
		})
	}
}

// TestUnrecognizedFilesAreRefused: Atlas runs every *.sql file in the
// directory, so migrate must not start, rollback must not trust the ledger,
// and status must say so.
func TestUnrecognizedFilesAreRefused(t *testing.T) {
	workDir := t.TempDir()
	dir := filepath.Join(workDir, "database", "migrations")
	writeFile(t, filepath.Join(dir, "20260101000000_a.sql"), "CREATE TABLE a (id integer);")
	writeFile(t, filepath.Join(dir, "downs", "20260101000000_a.down.sql"), "DROP TABLE a;")
	cfg := config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: "file:" + filepath.Join(workDir, "app.db") + "?cache=shared&_fk=1"}
	runner := &applyFakeAtlas{t: t}
	stderr := new(bytes.Buffer)
	opts := ApplyOptions{WorkDir: workDir, Database: cfg, Stdout: io.Discard, Stderr: stderr, runner: runner}
	if err := Migrate(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"20260102000000.sql", "20260103000000_drop.legacy.sql", "notes.sql", "20260101000000_a.down.sql"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			writeFile(t, path, "DROP TABLE a;")
			defer func() { _ = os.Remove(path) }()
			for command, run := range map[string]func(context.Context, ApplyOptions) error{"Migrate": Migrate, "Rollback": Rollback} {
				var unrecognized *UnrecognizedFilesError
				if err := run(context.Background(), opts); !errors.As(err, &unrecognized) || !slices.Equal(unrecognized.Files, []string{name}) {
					t.Fatalf("%s() error = %v, want an UnrecognizedFilesError for %s", command, err, name)
				}
			}
			stderr.Reset()
			if err := Status(context.Background(), opts); err != nil || !strings.Contains(stderr.String(), "warning: ") || !strings.Contains(stderr.String(), name) {
				t.Fatalf("Status() error = %v, stderr = %s, want a warning about %s", err, stderr, name)
			}
		})
	}
	if err := Rollback(context.Background(), opts); err != nil {
		t.Fatalf("Rollback() without them: %v", err)
	}
}
