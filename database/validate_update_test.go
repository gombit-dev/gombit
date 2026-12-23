package database

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/config"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type StockDetails struct {
	Origin string
}

type stockRow struct {
	gorm.Model
	*StockDetails
	Name    string
	Price   int
	Limit   *int
	Version int
}

// Validate needs every field a partial row lacks.
func (r *stockRow) Validate(_ context.Context, _ *gorm.DB) error {
	fields := map[string][]string{}
	if r.Name == "" {
		fields["name"] = []string{"is required"}
	}
	if r.Price <= 0 {
		fields["price"] = []string{"must be positive"}
	}
	if r.Limit != nil && *r.Limit < r.Price {
		fields["limit"] = []string{"must be at least the price"}
	}
	if r.StockDetails == nil || r.Origin == "" || r.Origin == "nowhere" {
		fields["origin"] = []string{"must be a place"}
	}
	if len(fields) > 0 {
		return NewValidationError("The request contains invalid fields.", fields)
	}
	return nil
}

func stock(t *testing.T, db *DB, name string, price int) stockRow {
	t.Helper()
	limit := 100
	row := stockRow{Name: name, Price: price, Limit: &limit, StockDetails: &StockDetails{Origin: "here"}}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return row
}

func stockDB(t *testing.T) *DB {
	t.Helper()
	db := openSQLite(t)
	if err := db.AutoMigrate(&stockRow{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	return db
}

func invalidFields(err error) string {
	var ve *ValidationError
	if !errors.As(err, &ve) {
		return fmt.Sprintf("%v", err)
	}
	var names []string
	for _, f := range []string{"limit", "name", "origin", "price"} {
		if ve.Fields[f] != nil {
			names = append(names, f)
		}
	}
	return strings.Join(names, ",")
}

// TestValidateSeesTheUpdate: Validate gets the row as the update leaves it,
// however the update and its row are given (issue #487).
func TestValidateSeesTheUpdate(t *testing.T) {
	type dto struct {
		Price  *int
		Origin string
	}
	minus, twenty, fifty := -1, 20, 50

	updates := []struct {
		name    string
		run     func(tx *gorm.DB) error
		invalid string // the fields Validate refuses; "" for a valid update
	}{
		{"struct", func(tx *gorm.DB) error { return tx.Updates(stockRow{Price: -1}).Error }, "price"},
		{"struct pointer", func(tx *gorm.DB) error { return tx.Updates(&stockRow{Price: -1}).Error }, "price"},
		{"struct, valid", func(tx *gorm.DB) error { return tx.Updates(stockRow{Price: 20}).Error }, ""},
		{"struct, zero value not written", func(tx *gorm.DB) error { return tx.Updates(stockRow{Price: 0, Version: 2}).Error }, ""},
		{"struct, zero value selected", func(tx *gorm.DB) error { return tx.Select("price").Updates(stockRow{Price: 0}).Error }, "price"},
		{"struct, value not selected", func(tx *gorm.DB) error { return tx.Select("version").Updates(stockRow{Price: -1, Version: 2}).Error }, ""},
		{"struct, value omitted", func(tx *gorm.DB) error { return tx.Omit("price").Updates(stockRow{Price: -1, Version: 2}).Error }, ""},
		{"other struct", func(tx *gorm.DB) error { return tx.Updates(dto{Price: &minus, Origin: "nowhere"}).Error }, "origin,price"},
		{"other struct, valid", func(tx *gorm.DB) error { return tx.Updates(&dto{Price: &twenty}).Error }, ""},
		{"map", func(tx *gorm.DB) error {
			return tx.Updates(map[string]any{"price": -1, "Name": "", "origin": "nowhere"}).Error
		}, "name,origin,price"},
		{"map, valid", func(tx *gorm.DB) error { return tx.Updates(map[string]any{"price": 20, "origin": "there"}).Error }, ""},
		{"column", func(tx *gorm.DB) error { return tx.Update("price", -1).Error }, "price"},
		{"column, valid", func(tx *gorm.DB) error { return tx.Update("price", 20).Error }, ""},
		{"column, no hooks", func(tx *gorm.DB) error { return tx.UpdateColumn("price", -1).Error }, "price"},
		{"pointer field", func(tx *gorm.DB) error { return tx.Update("limit", 1).Error }, "limit"},
		{"pointer field, pointer", func(tx *gorm.DB) error { return tx.Update("limit", &minus).Error }, "limit"},
		{"pointer field, valid", func(tx *gorm.DB) error { return tx.Update("limit", &fifty).Error }, ""},
		{"pointer field, null", func(tx *gorm.DB) error { return tx.Update("limit", nil).Error }, ""},
		{"expression", func(tx *gorm.DB) error { return tx.Update("price", gorm.Expr("price + ?", 1)).Error }, ""},
		{"expression with a value", func(tx *gorm.DB) error {
			return tx.Updates(map[string]any{"price": gorm.Expr("price + ?", 1), "name": ""}).Error
		}, "name"},
	}
	rows := []struct {
		name string
		row  func(db *DB, row *stockRow) *gorm.DB
	}{
		{"loaded row", func(db *DB, row *stockRow) *gorm.DB { return db.Model(row) }},
		{"loaded rows", func(db *DB, row *stockRow) *gorm.DB { return db.Model(&[]*stockRow{row}) }},
		{"key", func(db *DB, row *stockRow) *gorm.DB { return db.Model(&stockRow{Model: gorm.Model{ID: row.ID}}) }},
		{"keys", func(db *DB, row *stockRow) *gorm.DB {
			return db.Model([]stockRow{{Model: gorm.Model{ID: row.ID}}})
		}},
		{"condition", func(db *DB, row *stockRow) *gorm.DB { return db.Model(&stockRow{}).Where("id = ?", row.ID) }},
		{"or condition", func(db *DB, row *stockRow) *gorm.DB {
			return db.Model(&stockRow{}).Where("id = ?", row.ID).Or("name = ?", "none")
		}},
		{"from", func(db *DB, row *stockRow) *gorm.DB {
			return db.Model(&stockRow{}).
				Clauses(clause.From{Tables: []clause.Table{{Name: "stock_rows", Alias: "o"}}}).
				Where("stock_rows.id = o.id AND o.id = ?", row.ID)
		}},
		{"table alias", func(db *DB, row *stockRow) *gorm.DB {
			return db.Table("stock_rows AS s").Model(&stockRow{}).Where("s.id = ?", row.ID)
		}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			for _, u := range updates {
				if r.name == "from" && strings.HasPrefix(u.name, "expression") {
					continue // price is ambiguous
				}
				t.Run(u.name, func(t *testing.T) {
					db := stockDB(t)
					row := stock(t, db, "a", 10)
					other := stock(t, db, "b", 10)
					var before stockRow
					if err := db.First(&before, row.ID).Error; err != nil {
						t.Fatal(err)
					}

					err := u.run(r.row(db, &row))
					if u.invalid == "" && err != nil {
						t.Fatalf("error = %v, want nil", err)
					}
					if u.invalid != "" && invalidFields(err) != u.invalid {
						t.Fatalf("invalid fields = %s, want %s", invalidFields(err), u.invalid)
					}

					var after stockRow
					if err := db.First(&after, row.ID).Error; err != nil {
						t.Fatal(err)
					}
					same := after.Price == before.Price && after.Name == before.Name && *after.StockDetails == *before.StockDetails &&
						after.Version == before.Version && after.Limit != nil && *after.Limit == *before.Limit
					if same != (u.invalid != "") {
						t.Fatalf("stored row %+v (was %+v), want it changed: %t", after, before, u.invalid == "")
					}
					if u.invalid != "" && (row.Price != 10 || row.Name != "a" || *row.Limit != 100 || row.Origin != "here") {
						t.Fatalf("the caller's row became %+v", row)
					}
					var untouched stockRow
					if err := db.First(&untouched, other.ID).Error; err != nil || untouched.Price != 10 {
						t.Fatalf("other row = %+v, %v", untouched, err)
					}
				})
			}
		})
	}
}

// TestValidateReadsTheRowsAnUpdateMatches: every one of them, and no other.
func TestValidateReadsTheRowsAnUpdateMatches(t *testing.T) {
	db := stockDB(t)
	low, high, gone := stock(t, db, "low", 10), stock(t, db, "high", 90), stock(t, db, "gone", 95)
	if err := db.Delete(&gone).Error; err != nil {
		t.Fatal(err)
	}
	many := make([]stockRow, validateBatchSize+1)
	for i := range many {
		many[i] = stockRow{Name: "many", Price: 1, StockDetails: &StockDetails{Origin: "here"}}
	}
	ten := 10
	many[validateBatchSize].Limit = &ten
	if err := db.CreateInBatches(&many, 100).Error; err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		tx   *gorm.DB
		want string
	}{
		{"one of two invalid", db.Model(&stockRow{}).Where("id IN ?", []uint{low.ID, high.ID}).Update("limit", 50), "limit"},
		{"both valid", db.Model(&stockRow{}).Where("id IN ?", []uint{low.ID, high.ID}).Update("limit", 92), "<nil>"},
		{"a deleted row is not updated", db.Model(&stockRow{}).Where("name IN ?", []string{"low", "gone"}).Update("limit", 93), "<nil>"},
		{"unless unscoped", db.Unscoped().Model(&stockRow{}).Where("name IN ?", []string{"low", "gone"}).Update("limit", 94), "limit"},
		{"no row", db.Model(&stockRow{}).Where("id = ?", 1<<30).Update("price", -1), "<nil>"},
		{"no key in the struct", db.Where("id = ?", low.ID).Updates(&stockRow{Price: 11}), "<nil>"},
		{"no key in the struct, invalid", db.Where("id = ?", low.ID).Updates(&stockRow{Price: 99}), "limit"},
		{"another table's condition", db.Model(&stockRow{}).Where("id IN (?)", db.Model(&stockRow{}).Select("id").Where("name = ?", "low")).Update("price", 99), "limit"},
		{"the last of many", db.Model(&stockRow{}).Where("name = ?", "many").Update("price", 11), "limit"},
		{"many", db.Model(&stockRow{}).Where("name = ?", "many").Update("price", 9), "<nil>"},
		{"every row", db.Session(&gorm.Session{AllowGlobalUpdate: true}).Model(&stockRow{}).Update("price", 91), "limit"},
	} {
		if got := invalidFields(c.tx.Error); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}

	if err := db.Model(&stockRow{}).Update("price", 20).Error; !errors.Is(err, gorm.ErrMissingWhereClause) {
		t.Errorf("no condition: %v, want ErrMissingWhereClause", err)
	}
	dry := db.Session(&gorm.Session{DryRun: true}).Model(&stockRow{}).Where("id = ?", low.ID).Update("price", -1)
	if dry.Error != nil || !strings.HasPrefix(dry.Statement.SQL.String(), "UPDATE") {
		t.Errorf("dry run: %q, %v", dry.Statement.SQL.String(), dry.Error)
	}
}

type pairRow struct {
	Left  int `gorm:"primaryKey;autoIncrement:false"`
	Right int `gorm:"primaryKey;autoIncrement:false"`
	Price int
}

func (r pairRow) Validate(_ context.Context, _ *gorm.DB) error {
	if r.Price < r.Left+r.Right {
		return NewValidationError("too low", map[string][]string{"price": {"is too low"}})
	}
	return nil
}

func TestValidateUpdateOfACompositeKey(t *testing.T) {
	db := openSQLite(t)
	if err := db.AutoMigrate(&pairRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create([]pairRow{{0, 1, 9}, {1, 1, 9}, {1, 5, 9}}).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		model any
		want  string
	}{
		{"key", &pairRow{Left: 1, Right: 1}, "<nil>"},
		{"zero in the key", &pairRow{Left: 0, Right: 1}, "<nil>"},
		{"too low for the key", &pairRow{Left: 1, Right: 5}, "price"},
		{"keys", []pairRow{{Left: 1, Right: 1}, {Left: 1, Right: 5}}, "price"},
	} {
		if got := invalidFields(db.Model(c.model).Update("price", 3).Error); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

type LabelDetails struct {
	Label string `gorm:"size:20"`
}

type labelRow struct {
	ID uint `gorm:"primaryKey"`
	*LabelDetails
	Name string `gorm:"size:20"`
}

// TestNilEmbeddedPointerIsLeftNil: reading the values a statement writes
// neither panics on a struct passed by value nor changes the caller's.
func TestNilEmbeddedPointerIsLeftNil(t *testing.T) {
	db := openSQLite(t)
	if err := db.AutoMigrate(&labelRow{}); err != nil {
		t.Fatal(err)
	}
	row := labelRow{Name: "a"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.LabelDetails != nil {
		t.Errorf("Create made the row's nil embedded pointer %+v", row.LabelDetails)
	}
	if err := db.Model(&row).Updates(labelRow{Name: "b"}).Error; err != nil {
		t.Fatal(err)
	}
}

// TestValidateUpdateWaitsForSQLiteWriters: an update that reads its rows first
// waits for another connection's write, as any update does. A transaction that
// read before that write could not write after it.
func TestValidateUpdateWaitsForSQLiteWriters(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "app.db") + "?_journal_mode=WAL&_busy_timeout=30000"
	var handles [2]*DB
	for i := range handles {
		db, err := Open(config.DatabaseConfig{Driver: config.DatabaseDriverSQLite, DSN: dsn})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		handles[i] = db
	}
	if err := handles[0].AutoMigrate(&pairRow{}); err != nil {
		t.Fatal(err)
	}
	if err := handles[0].Create(&pairRow{Left: 1, Right: 1, Price: 9}).Error; err != nil {
		t.Fatal(err)
	}

	errs := make(chan error, len(handles))
	for _, db := range handles {
		go func() {
			for i := range 100 {
				if err := db.Model(&pairRow{}).Where("price > ?", 0).Update("price", 10+i).Error; err != nil {
					errs <- fmt.Errorf("update %d: %w", i, err)
					return
				}
			}
			errs <- nil
		}()
	}
	for range handles {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}
