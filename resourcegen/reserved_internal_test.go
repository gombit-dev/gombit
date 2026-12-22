package resourcegen

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/migrations"
	"github.com/gombit-dev/gombit/storage/claims"
	"github.com/gombit-dev/gombit/types"
	"github.com/gombit-dev/gombit/upgrade"
)

// TestPlannedOperationIDsCoverBothStorageKinds pins the planner side of the
// operation-ID invariant to the storage kinds the handler registers uploads for:
// `file` and `image` are both storage-backed, so both must appear in the planned
// set (the framework's reserved IDs are checked against exactly this set).
func TestPlannedOperationIDsCoverBothStorageKinds(t *testing.T) {
	fields, err := parseFields([]string{"attachment:file:required", "cover:image"}, "document")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	name, err := parseResourceName("Document")
	if err != nil {
		t.Fatalf("parseResourceName: %v", err)
	}

	ids := resourceOperationIDs(name, fields)
	for _, want := range []string{"upload-document-attachment", "upload-document-cover"} {
		if !containsString(ids, want) {
			t.Fatalf("resourceOperationIDs() = %v, want it to include %q", ids, want)
		}
	}
}

// storageKindsModel carries both storage-backed column kinds, so the test can
// compare the IDs the generator actually mounts with the IDs the planner reserves.
type storageKindsModel struct {
	gorm.Model
	Title      string     `gorm:"not null"`
	Attachment types.File `gorm:"not null"`
	Cover      *types.Image
}

// TestGeneratedHandlerRegistersUploadForBothStorageKinds is the generator side of
// the same invariant: a resource with a file and an image column registers an
// upload operation for each, which is what makes the planned set the right one to
// check against reservedOperationIDs.
func TestGeneratedHandlerRegistersUploadForBothStorageKinds(t *testing.T) {
	res, err := buildModelResource(&storageKindsModel{}, "storagekinds")
	if err != nil {
		t.Fatalf("buildModelResource: %v", err)
	}
	src, err := renderModelHandler(res)
	if err != nil {
		t.Fatalf("renderModelHandler: %v", err)
	}
	assertParses(t, src)

	for _, want := range []string{`"upload-storage_kinds_model-attachment"`, `"upload-storage_kinds_model-cover"`} {
		if !strings.Contains(src, want) {
			t.Fatalf("generated handler is missing operation ID %s:\n%s", want, src)
		}
	}
}

func containsString(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// TestReservesEveryFrameworkTable holds reservedTables to the tables the
// framework really has, in both directions: every model's table and every
// many-to-many join table it declares, as GORM reads them, plus the migration
// bookkeeping tables. upgrade.FrameworkModels is held to every Models() the
// framework exports, so comparing with it here catches a package that gains
// tables this test does not parse (#468).
func TestReservesEveryFrameworkTable(t *testing.T) {
	models := append(auth.Models(), claims.Models()...)
	if len(models) != len(upgrade.FrameworkModels) {
		t.Fatalf("this test parses %d framework models, upgrade.FrameworkModels has %d: add the missing package's Models()", len(models), len(upgrade.FrameworkModels))
	}
	want := map[string]string{}
	cache := &sync.Map{}
	for _, m := range models {
		sch, err := schema.Parse(m, cache, schema.NamingStrategy{})
		if err != nil {
			t.Fatalf("schema.Parse(%T): %v", m, err)
		}
		owner := strings.TrimPrefix(sch.ModelType.PkgPath(), "github.com/gombit-dev/gombit/") + "." + sch.Name
		want[sch.Table] = owner
		for _, rel := range sch.Relationships.Many2Many {
			want[rel.JoinTable.Table] = owner
		}
	}
	for _, table := range migrations.BookkeepingTables {
		want[table] = migrationBookkeeping
	}
	for table, owner := range want {
		if got, ok := reservedTables[table]; !ok || got != owner {
			t.Errorf("reservedTables[%q] = %q (present %v), want %q", table, got, ok, owner)
		}
	}
	for table := range reservedTables {
		if _, ok := want[table]; !ok {
			t.Errorf("reservedTables lists %q, which the framework does not have", table)
		}
	}
}

// TestResourceTablesAreTheOnesGORMCreates pins resourceTables to GORM's own
// naming: the model's table comes from its type name, whose spelling the
// package name does not keep (AuthTOTPFactor), and a many_to_many field adds
// its join table.
func TestResourceTablesAreTheOnesGORMCreates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields []string
		want   []string
	}{
		{"Book", []string{"title:string"}, []string{"books"}},
		{"user", nil, []string{"users"}},
		{"Users", nil, []string{"users"}},
		{"refresh-token", nil, []string{"refresh_tokens"}},
		{"AuthTOTPFactor", nil, []string{"auth_totp_factors"}},
		{"Car", []string{"name:string", "tags:many_to_many:Tag"}, []string{"cars", "car_tags"}},
	} {
		name, err := parseResourceName(tc.name)
		if err != nil {
			t.Fatalf("parseResourceName(%q): %v", tc.name, err)
		}
		fields := []Field{}
		if tc.fields != nil {
			if fields, err = parseFields(tc.fields, name.Package); err != nil {
				t.Fatalf("parseFields(%v): %v", tc.fields, err)
			}
		}
		if got := resourceTables(name, fields); !slices.Equal(got, tc.want) {
			t.Errorf("resourceTables(%s, %v) = %v, want %v", tc.name, tc.fields, got, tc.want)
		}
	}
}
