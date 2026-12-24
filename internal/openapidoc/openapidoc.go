// Package openapidoc validates an OpenAPI document that gombit's commands fetch,
// before they compare it with a committed one or write it.
package openapidoc

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/pb33f/libopenapi"
	openapivalidator "github.com/pb33f/libopenapi-validator"
)

// Validate returns an error unless data is a valid OpenAPI 3.1 document.
func Validate(data []byte) error {
	var probe map[string]any
	if err := json.Unmarshal(data, &probe); err != nil {
		return fmt.Errorf("parse OpenAPI document: %w", err)
	}
	version, _ := probe["openapi"].(string)
	if !strings.HasPrefix(version, "3.1.") && version != "3.1" {
		if version == "" {
			return errors.New("parse OpenAPI document: missing openapi 3.1 version")
		}
		return fmt.Errorf("parse OpenAPI document: openapi version %q is not 3.1", version)
	}

	document, err := libopenapi.NewDocument(data)
	if err != nil {
		return fmt.Errorf("parse OpenAPI document: %w", err)
	}
	validator, validatorErrs := openapivalidator.NewValidator(document)
	if len(validatorErrs) > 0 {
		return fmt.Errorf("create OpenAPI validator: %v", validatorErrs)
	}
	valid, documentErrs := validator.ValidateDocument()
	if !valid || len(documentErrs) > 0 {
		return fmt.Errorf("invalid OpenAPI 3.1 document: %v", documentErrs)
	}
	return nil
}
