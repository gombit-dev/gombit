//go:build integration

package database

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/contract"
)

var (
	postgresDSN = flag.String("database.postgres-dsn", "", "PostgreSQL DSN for database integration tests")
	mysqlDSN    = flag.String("database.mysql-dsn", "", "MySQL DSN for database integration tests")
)

func TestOpenPostgresRoundTrip(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}

	testOpenRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}, DriverPostgres)
}

func TestOpenMySQLRoundTrip(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}

	testOpenRoundTrip(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}, DriverMySQL)
}

func TestMapPersistErrorPostgresConstraintViolations(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	db := openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	})
	testForeignKeyAndNotNullViolations(t, db)
	testCheckViolations(t, db)
}

func TestMapPersistErrorMySQLConstraintViolations(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	db := openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	})
	testForeignKeyAndNotNullViolations(t, db)
	testCheckViolations(t, db)
}

func TestTimeRangeWritePathsOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	db := openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: *postgresDSN})
	migrateRanged(t, db)
	testTimeRangeWritePaths(t, db)
	migrateRanged(t, db)
	testTimeRangeUnsetAndInRange(t, db)
	migrateRanged(t, db)
	testTimeRangeWhatGORMWrites(t, db)
	migrateRanged(t, db)
	testTimeRangeStoredZero(t, db)
}

func TestTimeRangeWritePathsOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	db := openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverMySQL, DSN: *mysqlDSN})
	migrateRanged(t, db)
	testTimeRangeWritePaths(t, db)
	migrateRanged(t, db)
	testTimeRangeUnsetAndInRange(t, db)
	migrateRanged(t, db)
	testTimeRangeWhatGORMWrites(t, db)
}

func TestFloatWritesOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	testFloatWrites(t, openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: *postgresDSN}))
}

func TestFloatWritesOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	testFloatWrites(t, openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverMySQL, DSN: *mysqlDSN}))
}

func TestTextWritesOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	db := openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: *postgresDSN})
	testTextWrites(t, db)
	testDataExceptionsOnDriver(t, db)
}

func TestTextWritesOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	db := openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverMySQL, DSN: *mysqlDSN})
	testTextWrites(t, db)
	testDataExceptionsOnDriver(t, db)
}

func TestScopeEditColumnsOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	testScopeEditColumns(t, openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverPostgres, DSN: *postgresDSN}))
}

func TestScopeEditColumnsOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	testScopeEditColumns(t, openIntegrationDB(t, config.DatabaseConfig{Driver: config.DatabaseDriverMySQL, DSN: *mysqlDSN}))
}

func TestTimeBoundsRoundTripOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	testTimeBoundsRoundTrip(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}))
}

func TestTimeBoundsRoundTripOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	testTimeBoundsRoundTrip(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}))
}

func TestFarPageIsEmptyOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	testFarPageIsEmpty(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}))
}

func TestFarPageIsEmptyOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	testFarPageIsEmpty(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}))
}

// The database logger never logs a parameter value and classifies errors as
// MapPersistError does on every driver (issue #439); Postgres also checks its
// $n placeholders survive.
func TestNewLoggerOnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	testLoggerOnDriver(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}))
}

func TestNewLoggerOnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	testLoggerOnDriver(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}))
}

func TestListQueryHelpersPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	assertListQueryHelpers(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}))
}

func TestListQueryHelpersMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	assertListQueryHelpers(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}))
}

func TestFilterEqBeyondTheColumnPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	assertFilterEqBeyondTheColumn(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}))
}

func TestFilterEqBeyondTheColumnMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	assertFilterEqBeyondTheColumn(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}))
}

func TestAggregateHelpersPostgres(t *testing.T) {
	if *postgresDSN == "" {
		t.Skip("set -database.postgres-dsn to run Postgres integration tests")
	}
	assertAggregateHelpers(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverPostgres,
		DSN:    *postgresDSN,
	}))
}

func TestAggregateHelpersMySQL(t *testing.T) {
	if *mysqlDSN == "" {
		t.Skip("set -database.mysql-dsn to run MySQL integration tests")
	}
	assertAggregateHelpers(t, openIntegrationDB(t, config.DatabaseConfig{
		Driver: config.DatabaseDriverMySQL,
		DSN:    *mysqlDSN,
	}))
}

type integrationFKCategory struct {
	ID uint `gorm:"primaryKey"`
}

type integrationFKWidget struct {
	ID         uint `gorm:"primaryKey"`
	CategoryID uint
	Category   integrationFKCategory `gorm:"constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;"`
}

type integrationNotNullWidget struct {
	ID   uint    `gorm:"primaryKey"`
	Name *string `gorm:"not null"`
}

// integrationDuplicateCode names both words a text match on "unique" or
// "duplicate" would take for a duplicate key (issue #456).
type integrationDuplicateCode struct {
	ID         uint    `gorm:"primaryKey"`
	UniqueCode *string `gorm:"not null"`
}

func (integrationDuplicateCode) TableName() string { return "integration_duplicate_codes" }

type integrationCheckBooking struct {
	ID      uint `gorm:"primaryKey"`
	StartAt int64
	EndAt   int64 `gorm:"check:chk_integration_booking_order,end_at > start_at"`
}

func openIntegrationDB(t *testing.T, cfg config.DatabaseConfig) *DB {
	t.Helper()
	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open() error = %v, want nil", err)
	}
	t.Cleanup(func() {
		_ = db.Migrator().DropTable(&integrationFKWidget{}, &integrationFKCategory{}, &integrationNotNullWidget{}, &integrationDuplicateCode{}, &integrationCheckBooking{})
		if err := db.Close(); err != nil {
			t.Fatalf("Close() error = %v, want nil", err)
		}
	})
	return db
}

// testForeignKeyAndNotNullViolations proves, against a real driver, that a
// foreign-key violation and a NOT NULL violation are both classified as a
// D10 validation error rather than internal. The driver error text differs
// across SQLite/Postgres/MySQL (see IsForeignKeyViolation/IsNotNullViolation
// doc comments), so this must run against the real database, not a
// fabricated error string.
func testForeignKeyAndNotNullViolations(t *testing.T, db *DB) {
	t.Helper()
	if err := db.AutoMigrate(&integrationFKCategory{}, &integrationFKWidget{}, &integrationNotNullWidget{}, &integrationDuplicateCode{}); err != nil {
		t.Fatalf("AutoMigrate() error = %v", err)
	}

	fkErr := db.Create(&integrationFKWidget{CategoryID: 999}).Error
	if fkErr == nil {
		t.Fatal("Create() with a nonexistent foreign key error = nil, want a foreign key violation")
	}
	if !IsForeignKeyViolation(fkErr) {
		t.Fatalf("IsForeignKeyViolation(%v) = false, want true", fkErr)
	}
	mapped := MapPersistError(context.Background(), fkErr, "resource already exists", "persist widget")
	assertMapped(t, mapped, fkErr, http.StatusUnprocessableEntity, contract.CodeValidationError)

	nnErr := db.Create(&integrationNotNullWidget{Name: nil}).Error
	if nnErr == nil {
		t.Fatal("Create() with a nil required field error = nil, want a NOT NULL violation")
	}
	if !IsNotNullViolation(nnErr) {
		t.Fatalf("IsNotNullViolation(%v) = false, want true", nnErr)
	}
	mapped = MapPersistError(context.Background(), nnErr, "resource already exists", "persist widget")
	assertMapped(t, mapped, nnErr, http.StatusUnprocessableEntity, contract.CodeValidationError)

	// The driver's message names the column (unique_code) and, on
	// PostgreSQL, the table (integration_duplicate_codes): still a NOT NULL
	// violation, not a duplicate (issue #456).
	codeErr := db.Create(&integrationDuplicateCode{}).Error
	if codeErr == nil {
		t.Fatal("Create() with a nil unique_code error = nil, want a NOT NULL violation")
	}
	if IsUniqueViolation(codeErr) || !IsNotNullViolation(codeErr) {
		t.Fatalf("unique_code NOT NULL error %v: IsUniqueViolation = %v, IsNotNullViolation = %v; want false, true",
			codeErr, IsUniqueViolation(codeErr), IsNotNullViolation(codeErr))
	}
	mapped = MapPersistError(context.Background(), codeErr, "resource already exists", "persist code")
	assertMapped(t, mapped, codeErr, http.StatusUnprocessableEntity, contract.CodeValidationError)

	// A foreign-key violation on delete means something else still
	// references the row being deleted — a state conflict, not the
	// "referenced something invalid" meaning it has on create/update, so
	// this must use MapDeleteError and land as a conflict, not validation.
	category := integrationFKCategory{}
	if err := db.Create(&category).Error; err != nil {
		t.Fatalf("create category fixture: %v", err)
	}
	if err := db.Create(&integrationFKWidget{CategoryID: category.ID}).Error; err != nil {
		t.Fatalf("create widget fixture: %v", err)
	}
	delErr := db.Delete(&category).Error
	if delErr == nil {
		t.Fatal("Delete() of a still-referenced category error = nil, want a foreign key violation")
	}
	if !IsForeignKeyViolation(delErr) {
		t.Fatalf("IsForeignKeyViolation(%v) = false, want true", delErr)
	}
	mapped = MapDeleteError(context.Background(), delErr, "resource is still referenced by other records", "delete widget")
	assertMapped(t, mapped, delErr, http.StatusConflict, "conflict")
}

func testCheckViolations(t *testing.T, db *DB) {
	t.Helper()
	if err := db.AutoMigrate(&integrationCheckBooking{}); err != nil {
		t.Fatalf("AutoMigrate(integrationCheckBooking) error = %v", err)
	}

	createErr := db.Create(&integrationCheckBooking{StartAt: 10, EndAt: 5}).Error
	if createErr == nil {
		t.Fatal("Create() violating check constraint error = nil, want check violation")
	}
	if !IsCheckViolation(createErr) {
		t.Fatalf("IsCheckViolation(%v) = false, want true", createErr)
	}
	mapped := MapPersistError(context.Background(), createErr, "resource already exists", "create booking")
	assertMapped(t, mapped, createErr, http.StatusUnprocessableEntity, contract.CodeValidationError)

	booking := integrationCheckBooking{StartAt: 10, EndAt: 20}
	if err := db.Create(&booking).Error; err != nil {
		t.Fatalf("Create() valid booking error = %v", err)
	}
	updateErr := db.Model(&booking).Updates(map[string]any{"end_at": 5}).Error
	if updateErr == nil {
		t.Fatal("Updates() violating check constraint error = nil, want check violation")
	}
	if !IsCheckViolation(updateErr) {
		t.Fatalf("IsCheckViolation(%v) = false, want true", updateErr)
	}
	mapped = MapPersistError(context.Background(), updateErr, "resource already exists", "update booking")
	assertMapped(t, mapped, updateErr, http.StatusUnprocessableEntity, contract.CodeValidationError)
}

func testOpenRoundTrip(t *testing.T, cfg config.DatabaseConfig, wantDriver Driver) {
	t.Helper()

	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open() error = %v, want nil", err)
	}
	t.Cleanup(func() {
		_ = db.Migrator().DropTable(&testWidget{})
		if err := db.Close(); err != nil {
			t.Fatalf("Close() error = %v, want nil", err)
		}
	})

	if got := db.Driver(); got != wantDriver {
		t.Fatalf("Driver() = %q, want %q", got, wantDriver)
	}
	if err := db.AutoMigrate(&testWidget{}); err != nil {
		t.Fatalf("AutoMigrate() error = %v, want nil", err)
	}
	if err := db.Create(&testWidget{Name: string(wantDriver)}).Error; err != nil {
		t.Fatalf("Create() error = %v, want nil", err)
	}

	var count int64
	if err := db.Model(&testWidget{}).Where("name = ?", string(wantDriver)).Count(&count).Error; err != nil {
		t.Fatalf("Count() error = %v, want nil", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}

// testDataExceptionsOnDriver writes past the GORM callbacks (raw SQL), so the
// database itself refuses the value, and checks MapPersistError answers 422:
// PostgreSQL's NUL byte (22021) and numeric overflow (22003), MySQL's data
// too long (1406, keyed on the column) and out of range (1264).
func testDataExceptionsOnDriver(t *testing.T, db *DB) {
	t.Helper()
	migrateText(t, db)
	_ = db.Exec("DROP TABLE IF EXISTS data_exceptions").Error
	if err := db.Exec("CREATE TABLE data_exceptions (name varchar(10), amount decimal(5,2))").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec("DROP TABLE IF EXISTS data_exceptions").Error })
	cases := map[string]struct {
		err   error
		field string
	}{
		"numeric overflow": {db.Exec("INSERT INTO data_exceptions (amount) VALUES (?)", "123456.7").Error, "amount"},
		"too long":         {db.Exec("INSERT INTO data_exceptions (name) VALUES (?)", "elevenchars").Error, "name"},
	}
	if db.Driver() == DriverPostgres {
		cases["NUL byte"] = struct {
			err   error
			field string
		}{db.Exec("INSERT INTO data_exceptions (name) VALUES (?)", "a\x00b").Error, ""}
	}
	for what, c := range cases {
		if !IsDataException(c.err) {
			t.Errorf("%s: %v is not a data exception", what, c.err)
			continue
		}
		var env *contract.ErrorEnvelope
		if !errors.As(MapPersistError(context.Background(), c.err, "conflict", "internal"), &env) || env.GetStatus() != http.StatusUnprocessableEntity {
			t.Errorf("%s: MapPersistError = %+v, want a 422", what, env)
			continue
		}

	}
}
