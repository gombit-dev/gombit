package resourcegen

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	apptypes "github.com/gombit-dev/gombit/resourcegen/testdata/apptypes/types"
	"github.com/gombit-dev/gombit/types"
)

type aliasedTypes struct {
	ID    uuid.UUID        `gorm:"primaryKey"`
	Kind  apptypes.Kind    // first, so that it takes the alias types
	Day   apptypes.Date    // not a calendar date
	Price types.Decimal    `validate:"min=0;max=1000;default=5"`
	Opens *types.TimeOfDay `validate:"default=09:00:00"`
	Span  types.Duration   `validate:"default=1h"`
	Token uuid.UUID        `gombit:"read,write,filterable"`
	Other *apptypes.UUID   `gorm:"type:char(36)"`
}

const aliasedTypesModel = `

import (
	"github.com/google/uuid"

	apptypes "github.com/gombit-dev/gombit/resourcegen/testdata/apptypes/types"
	"github.com/gombit-dev/gombit/types"
)

type aliasedTypes struct {
	ID    uuid.UUID
	Kind  apptypes.Kind
	Day   apptypes.Date
	Price types.Decimal
	Opens *types.TimeOfDay
	Span  types.Duration
	Token uuid.UUID
	Other *apptypes.UUID
}
`

// The generated code is the same whatever alias a type's package is imported
// under (#726): the package's own name is taken, or an app's types package is.
func TestGeneratedCodeDoesNotDependOnImportAliases(t *testing.T) {
	for _, pkg := range []string{"plain", "types", "uuid"} {
		t.Run(pkg, func(t *testing.T) {
			res, err := buildModelResource(&aliasedTypes{}, pkg)
			if err != nil {
				t.Fatalf("buildModelResource: %v", err)
			}
			dto, handler := buildGenerated(t, res, "package "+pkg+aliasedTypesModel)
			for _, want := range []string{
				`.DecimalWithin(*b.Price, "0", "1000")`,
				`.MustDecimal("5")`,
				`.MustTimeOfDay("09:00:00")`,
				`.MustDuration("1h")`,
				`json:"opens,omitempty" pattern:"` + types.TimeOfDayPattern + `" nullable:"true" doc:"Opens"`,
				`json:"span,omitempty" format:"duration" nullable:"true" doc:"Span"`,
				`json:"token" format:"uuid" doc:"Token"`,
				`json:"other" format:"uuid" nullable:"true" doc:"Other"`,
				`json:"day" doc:"Day"`,
			} {
				if !strings.Contains(dto, want) {
					t.Errorf("dto.gen.go has no %q:\n%s", want, dto)
				}
			}
			for _, want := range []string{"uuid.Parse(input.ID)", "database.FilterUUID"} {
				if !strings.Contains(handler, want) {
					t.Errorf("handler.gen.go has no %q:\n%s", want, handler)
				}
			}
		})
	}
}
