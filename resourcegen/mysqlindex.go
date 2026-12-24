package resourcegen

import (
	"fmt"
	"strconv"

	"gorm.io/gorm/schema"

	"github.com/gombit-dev/gombit/config"
)

// mysqlMaxIndexedChars is the longest string column MySQL can index whole: an
// InnoDB key holds 3072 bytes, and a utf8mb4 character takes up to 4.
const mysqlMaxIndexedChars = 768

// checkMySQLIndexes fails when a field of a MySQL app asks for an index that
// MySQL cannot make: on a TEXT column, which needs a prefix length, or on a
// string longer than a key. The migration would fail, and so would every later
// one and the server's start, once the model is written (#730).
//
// An index on a prefix is no substitute. As a unique index it would refuse two
// values that only begin alike.
func checkMySQLIndexes(driver config.DatabaseDriver, fields []Field) error {
	if driver != config.DatabaseDriverMySQL {
		return nil
	}
	for _, f := range fields {
		tag := schema.ParseTagSetting(f.gormTag(), ";")
		modifier := "index"
		if _, unique := tag["UNIQUEINDEX"]; unique {
			modifier = "unique"
		} else if _, index := tag["INDEX"]; !index {
			continue
		}
		if tag["TYPE"] == "text" {
			return fmt.Errorf("resourcegen: field %q is %s and cannot take %s on MySQL, which does not index a whole TEXT column; drop %s, or use a string of at most %d characters",
				f.JSONName, f.Type, modifier, modifier, mysqlMaxIndexedChars)
		}
		if size, err := strconv.Atoi(tag["SIZE"]); err == nil && size > mysqlMaxIndexedChars {
			return fmt.Errorf("resourcegen: field %q holds %d characters and cannot take %s on MySQL, which indexes at most %d; drop %s, or lower max_length",
				f.JSONName, size, modifier, mysqlMaxIndexedChars, modifier)
		}
	}
	return nil
}
