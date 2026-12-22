package resourcegen

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

// The request bound of an unsigned column, as Huma enforces it: every value
// that would wrap to a negative int64 is refused (#472), the edge ones included,
// which Huma's float64 comparison cannot tell from math.MaxInt64.
func TestUnsignedRequestBound(t *testing.T) {
	type Item struct {
		ID     uint    `gorm:"primaryKey"`
		N      uint    `gorm:"not null"`
		Opt    *uint   ``
		Wide   uint64  `validate:"min=1"`
		Capped uint    `validate:"max=100"`
		Loose  uint64  `validate:"max=18446744073709551615"`
		Def    uint    `validate:"default=3"`
		Small  uint32  ``
		Tiny   uint8   ``
		Signed int64   ``
		Ratio  float64 ``
	}
	res, err := buildModelResource(&Item{}, "resourcegen")
	if err != nil {
		t.Fatal(err)
	}
	model := reflect.TypeOf(Item{})
	const bound = `exclusiveMaximum:"9223372036854775808"`
	bounded := map[string]bool{"N": true, "Opt": true, "Wide": true, "Loose": true, "Def": true}
	seen := 0
	for _, f := range res.requestFields() {
		seen++
		tag := f.requestTag()
		if got := strings.Contains(tag, bound); got != bounded[f.GoName] {
			t.Errorf("%s: tag %s, want the bound: %v", f.GoName, tag, bounded[f.GoName])
		}
		if !bounded[f.GoName] {
			continue
		}
		sf, _ := model.FieldByName(f.GoName)
		body := reflect.StructOf([]reflect.StructField{{Name: "V", Type: sf.Type, Tag: reflect.StructTag(tag)}})
		registry := huma.NewMapRegistry("#/components/schemas/", func(reflect.Type, string) string { return "Body" })
		schema := huma.SchemaFromType(registry, body)
		for value, accepted := range map[string]bool{
			"1":                    true,
			"9007199254740991":     true, // 2^53-1, the largest JSON number every client keeps exact
			"9223372036854775295":  true,
			"9223372036854775808":  false, // MaxInt64+1
			"9223372036854776832":  false, // still 2^63 as a float64
			"18446744073709551615": false,
		} {
			var in any
			if err := json.Unmarshal([]byte(`{"`+f.jsonName()+`":`+value+`}`), &in); err != nil {
				t.Fatal(err)
			}
			result := &huma.ValidateResult{}
			huma.Validate(registry, schema, huma.NewPathBuffer(nil, 0), huma.ModeWriteToServer, in, result)
			if (len(result.Errors) == 0) != accepted {
				t.Errorf("%s = %s: errors %v, want accepted: %v", f.GoName, value, result.Errors, accepted)
			}
		}
	}
	if seen != model.NumField()-1 {
		t.Fatalf("%d request fields checked, want %d", seen, model.NumField()-1)
	}
}
