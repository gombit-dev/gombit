package openapidoc

import (
	"strings"
	"testing"

	validatorerrors "github.com/pb33f/libopenapi-validator/errors"
)

func TestValidate(t *testing.T) {
	for doc, valid := range map[string]bool{
		`{"openapi":"3.1.0","info":{"title":"app","version":"1"},"paths":{}}`: true,
		`{"openapi":"3.1.0"}`: false,
		`{"openapi":"3.0.3","info":{"title":"app","version":"1"},"paths":{}}`: false,
		`{"status":"ok"}`: false,
		`<html>`:          false,
	} {
		if err := Validate([]byte(doc)); (err == nil) != valid {
			t.Errorf("Validate(%s) = %v, want valid %v", doc, err, valid)
		}
	}
}

// A validator that can't load its own schema says nothing about the document.
func TestValidatorFailureIsNotAnInvalidDocument(t *testing.T) {
	err := documentError(false, []*validatorerrors.ValidationError{{ValidationSubType: "compilation", Reason: "the schema is broken"}})
	if err == nil || strings.Contains(err.Error(), "invalid OpenAPI") || !strings.Contains(err.Error(), "the schema is broken") {
		t.Errorf("a validator failure = %v", err)
	}
	err = documentError(false, []*validatorerrors.ValidationError{{ValidationSubType: "schema", Reason: "missing property"}})
	if err == nil || !strings.Contains(err.Error(), "invalid OpenAPI 3.1 document") {
		t.Errorf("an invalid document = %v", err)
	}
}
