//go:build conformance

package conformance_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/database/conformance/models"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pricedItem is models.Item with a rule across two of its columns.
type pricedItem struct {
	models.Item
}

func (pricedItem) TableName() string { return "items" }

func (i pricedItem) Validate(context.Context, *gorm.DB) error {
	if i.Discount.GreaterThan(i.Price) {
		return database.NewValidationError("invalid", map[string][]string{"discount": {"is over the price"}})
	}
	return nil
}

// TestValidateUpdate: an update that only names its row has it read, and
// locked, for Validate (issue #487).
func TestValidateUpdate(t *testing.T) {
	db := newHarness(t).openDB()
	create := func(t *testing.T, code string) uint {
		t.Helper()
		item := pricedItem{models.Item{Code: code, Name: "validated", Price: decimal.NewFromInt(10)}}
		if err := db.Create(&item).Error; err != nil {
			t.Fatalf("Create: %v", err)
		}
		return item.ID
	}
	check := func(t *testing.T, label string, err error, valid bool) {
		t.Helper()
		var ve *database.ValidationError
		if valid && err != nil || !valid && !errors.As(err, &ve) {
			t.Fatalf("%s on %s: error = %v, want valid = %t", label, db.Driver(), err, valid)
		}
	}
	first, second := create(t, "validate-1"), create(t, "validate-2")

	where := func() *gorm.DB { return db.Model(&pricedItem{}).Where("items.id = ?", first) }
	check(t, "discount over the price", where().Update("discount", 11).Error, false)
	check(t, "discount", where().Update("discount", 5).Error, true)
	check(t, "price under the stored discount", where().Update("price", 4).Error, false)
	check(t, "struct", where().Updates(pricedItem{models.Item{Price: decimal.NewFromInt(4)}}).Error, false)
	check(t, "key", db.Model(&pricedItem{models.Item{Model: gorm.Model{ID: first}}}).Update("price", 4).Error, false)

	switch db.Driver() {
	case database.DriverMySQL:
		// MySQL's UPDATE takes ORDER BY and LIMIT: only the second is updated.
		both := func() *gorm.DB {
			return db.Model(&pricedItem{}).Where("id IN ?", []uint{first, second}).Limit(1)
		}
		check(t, "the last", both().Order("id DESC").Update("price", 4).Error, true)
		check(t, "the first", both().Order("id").Update("price", 4).Error, false)
	default:
		from := func(id uint) *gorm.DB {
			return db.Model(&pricedItem{}).
				Clauses(clause.From{Tables: []clause.Table{{Name: "items", Alias: "o"}}}).
				Where("items.id = o.id AND o.id = ?", id)
		}
		check(t, "from", from(first).Update("price", 4).Error, false)
		check(t, "from, valid", from(second).Update("price", 4).Error, true)
		check(t, "from, qualified table", from(second).Table("items").Update("discount", 5).Error, false)
	}

	t.Run("concurrent", func(t *testing.T) {
		if db.Driver() == database.DriverSQLite {
			t.Skip("SQLite has one writer")
		}
		id := create(t, "validate-concurrent")
		tx := db.Begin()
		defer tx.Rollback()
		if err := tx.Model(&pricedItem{}).Where("id = ?", id).Update("discount", 8).Error; err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- db.Model(&pricedItem{}).Where("id = ?", id).Update("price", 7).Error }()
		select {
		case err := <-done:
			t.Fatalf("the second update did not wait for the first: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := tx.Commit().Error; err != nil {
			t.Fatal(err)
		}
		check(t, "price under the discount just committed", <-done, false)
	})
}
