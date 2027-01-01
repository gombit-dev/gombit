//go:build integration

package resourcegen

import (
	"flag"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	checkPostgresDSN = flag.String("resourcegen.postgres-dsn", "", "PostgreSQL DSN for check-constraint tests")
	checkMysqlDSN    = flag.String("resourcegen.mysql-dsn", "", "MySQL DSN for check-constraint tests")
)

func TestCheckConstraintRejectsOutOfRangePostgres(t *testing.T) {
	if *checkPostgresDSN == "" {
		t.Skip("set -resourcegen.postgres-dsn")
	}
	db, err := gorm.Open(postgres.Open(*checkPostgresDSN), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	assertCheckRejects(t, db, "check_people_pg")
}

func TestCheckConstraintRejectsOutOfRangeMySQL(t *testing.T) {
	if *checkMysqlDSN == "" {
		t.Skip("set -resourcegen.mysql-dsn")
	}
	db, err := gorm.Open(mysql.Open(*checkMysqlDSN), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	assertCheckRejects(t, db, "check_people_my")
}

func assertCheckRejects(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	type person struct {
		ID  uint `gorm:"primaryKey"`
		Age int  `gorm:"check:age >= 0 AND age <= 150"`
	}
	if err := db.Table(table).AutoMigrate(&person{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DROP TABLE IF EXISTS " + table) })
	if err := db.Table(table).Create(&person{Age: 200}).Error; err == nil {
		t.Fatal("age 200 must violate the check constraint")
	}
	if err := db.Table(table).Create(&person{Age: 0}).Error; err != nil {
		t.Fatalf("age 0 is inside the range: %v", err)
	}
}

// The limits of checkMySQLIndexes are the server's.
func TestMySQLIndexLimits(t *testing.T) {
	if *checkMysqlDSN == "" {
		t.Skip("set -resourcegen.mysql-dsn")
	}
	db, err := gorm.Open(mysql.Open(*checkMysqlDSN), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	const table = "resourcegen_index_limits"
	drop := func() { db.Exec("DROP TABLE IF EXISTS " + table) }
	t.Cleanup(drop)
	for column, ok := range map[string]bool{
		"varchar(768)": true,
		"varchar(769)": false,
		"text":         false,
	} {
		drop()
		err := db.Exec("CREATE TABLE " + table + " (id bigint PRIMARY KEY, v " + column + ", UNIQUE INDEX idx_v (v)) CHARACTER SET utf8mb4").Error
		if (err == nil) != ok {
			t.Errorf("unique index on %s: error = %v, want accepted = %v", column, err, ok)
		}
	}
}

// The names make resource accepts for a bounded column are held to the
// servers' own keywords, so a new version that reserves one fails here.
func TestCheckNamesTheServersAccept(t *testing.T) {
	for _, tc := range []struct{ name, dsn, keywords string }{
		{"postgres", *checkPostgresDSN, "SELECT word FROM pg_get_keywords()"},
		{"mysql", *checkMysqlDSN, "SELECT LOWER(word) FROM information_schema.keywords"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.dsn == "" {
				t.Skip("set -resourcegen." + tc.name + "-dsn")
			}
			dialector := postgres.Open(tc.dsn)
			if tc.name == "mysql" {
				dialector = mysql.Open(tc.dsn)
			}
			db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			var keywords []string
			if err := db.Raw(tc.keywords).Scan(&keywords).Error; err != nil {
				t.Fatal(err)
			}
			assertCheckNames(t, db, keywords)
		})
	}
}
