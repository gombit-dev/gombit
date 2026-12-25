package resourcegen

import (
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/types"
)

// A file field may be only in the request or only in the response (#727). Each
// model is alone in its package: another file field would use the imports.
func TestGeneratedFileFieldPoliciesCompile(t *testing.T) {
	type both struct {
		ID         uint        `gorm:"primaryKey"`
		Attachment *types.File `gorm:"size:512"`
	}
	type writeOnly struct {
		ID         uint        `gorm:"primaryKey"`
		Attachment *types.File `gorm:"size:512" gombit:"write"`
	}
	type readOnly struct {
		ID         uint        `gorm:"primaryKey"`
		Attachment *types.File `gorm:"size:512" gombit:"read"`
	}
	type serverSet struct {
		ID         uint        `gorm:"primaryKey"`
		Attachment types.Image `gorm:"size:512;not null" gombit:"read,server"`
	}
	type mixed struct {
		ID     uint        `gorm:"primaryKey"`
		Source *types.File `gorm:"size:512" gombit:"write"`
		Result *types.File `gorm:"size:512" gombit:"read,server"`
	}
	for _, tc := range []struct {
		name            string
		model           any
		fields          string
		upload, resolve bool
	}{
		{"both", &both{}, "Attachment *types.File", true, true},
		{"writeOnly", &writeOnly{}, "Attachment *types.File", true, false},
		{"readOnly", &readOnly{}, "Attachment *types.File", false, true},
		{"serverSet", &serverSet{}, "Attachment types.Image", false, true},
		{"mixed", &mixed{}, "Source, Result *types.File", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := buildModelResource(tc.model, strings.ToLower(tc.name))
			if err != nil {
				t.Fatalf("buildModelResource: %v", err)
			}
			dto, handler := buildGenerated(t, res, "package "+res.Package+"\n\nimport \"github.com/gombit-dev/gombit/types\"\n\ntype "+tc.name+" struct {\n\tID uint\n\t"+tc.fields+"\n}\n")
			if !strings.Contains(dto, "Policy = upload.Policy{") {
				t.Errorf("dto.gen.go has no upload policy:\n%s", dto)
			}
			for part, want := range map[string]bool{"filefield.Authorize": tc.upload, "h.Claims.CreateWith": tc.upload, "filefield.Resolve": tc.resolve} {
				if got := strings.Contains(handler, part); got != want {
					t.Errorf("handler.gen.go has %s: %v, want %v\n%s", part, got, want, handler)
				}
			}
		})
	}
}
