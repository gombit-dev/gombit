package contract

import "github.com/danielgtaylor/huma/v2"

const (
	// OpenAPIPath is the Huma OpenAPI prefix. Clients fetch /openapi.json.
	OpenAPIPath = "/openapi"
	// DocsPath is the FastAPI-style interactive docs UI.
	DocsPath = "/docs"

	// MaxRequestBodyBytes is the framework JSON request body limit (8 MiB).
	// framework.requestBodyLimitMiddleware enforces it on JSON POST/PUT/PATCH,
	// and HumaConfigFor raises Huma's per-operation default to the same value
	// for root-API operations that are not Hidden; Hidden and huma.NewGroup
	// operations need an explicit MaxBodyBytes (#499).
	MaxRequestBodyBytes int64 = 8 << 20

	// humaDefaultMaxBodyBytes is Huma's ensureMaxBodyBytes default (1 MiB),
	// applied to any non-multipart body operation that leaves MaxBodyBytes unset.
	humaDefaultMaxBodyBytes int64 = 1024 * 1024
)

// HumaConfig returns the default Huma configuration for a Gombit app.
//
// Interactive docs are enabled at /docs (Swagger UI). The schema browser stays
// disabled. Pass docsEnabled=false to omit the docs route (production default).
func HumaConfig(title, version string) huma.Config {
	return HumaConfigFor(title, version, true)
}

// HumaConfigFor returns Huma configuration with docs explicitly enabled or not.
//
// It also raises Huma's per-operation MaxBodyBytes default from 1 MiB to
// MaxRequestBodyBytes (8 MiB) via OnAddOperation, so typed routes match the
// framework JSON body limit (#499). Huma normalizes an unset limit and an
// explicit 1 MiB to the same value before OnAddOperation runs, so both are
// raised for non-multipart operations; any other explicit MaxBodyBytes
// (including -1 unlimited) is kept. An operation whose documented request
// body includes multipart/form-data is left alone, whatever its Go input
// type: Huma never applies its default to a real multipart RawBody, so an
// explicit 1 MiB means the caller chose it, and the hook treats documented
// multipart content the same way.
//
// OnAddOperation only runs for operations that Huma adds to the root API and
// that are not Hidden. A Hidden operation never reaches the hook and keeps
// Huma's 1 MiB default. An operation registered through huma.NewGroup is
// documented from a copy: the hook raises its OpenAPI record to 8 MiB, but the
// handler keeps the 1 MiB default. An operation that documents
// multipart/form-data but takes a non-multipart RawBody is also left alone by
// the hook and keeps Huma's 1 MiB default. Set MaxBodyBytes explicitly on
// those operations to give the handler the 8 MiB cap.
func HumaConfigFor(title, version string, docsEnabled bool) huma.Config {
	if title == "" {
		title = "Gombit"
	}
	if version == "" {
		version = "0.0.0"
	}
	config := huma.DefaultConfig(title, version)
	config.OpenAPIPath = OpenAPIPath
	config.SchemasPath = ""
	// Drop Huma's SchemaLinkTransformer. Its create hook injects a `$schema`
	// URL property into every response body (and into request input schemas,
	// so it leaks into the generated TS request types). The D10 envelope is
	// exactly {data, meta?} / {error}; a `$schema` key is off-contract. Clearing
	// CreateHooks is the supported way to opt out — it is the only default hook
	// and setting SchemasPath="" alone does not remove it. See #225.
	config.CreateHooks = nil
	// Encode before writing, so a response that cannot be encoded becomes a
	// D10 500 instead of a 200 with a plain-text body (#442). framework.New
	// replaces this with a format that also logs the failure.
	config.Formats = JSONFormats(nil)
	config.OnAddOperation = append(config.OnAddOperation, raiseHumaDefaultMaxBodyBytes)
	if docsEnabled {
		config.DocsPath = DocsPath
		config.DocsRenderer = huma.DocsRendererSwaggerUI
		return config
	}
	config.DocsPath = ""
	return config
}

// raiseHumaDefaultMaxBodyBytes replaces Huma's 1 MiB default MaxBodyBytes with
// MaxRequestBodyBytes after huma.Register's ensureMaxBodyBytes has run.
func raiseHumaDefaultMaxBodyBytes(_ *huma.OpenAPI, op *huma.Operation) {
	if op.MaxBodyBytes != humaDefaultMaxBodyBytes {
		return
	}
	// Leave any operation whose documented request body includes
	// multipart/form-data alone, whatever its Go input type. Huma applies no
	// default to a multipart RawBody, so 1 MiB there is an explicit choice;
	// and this hook only has the documented operation, so it cannot tell that
	// case apart from a non-multipart RawBody documented as multipart.
	if op.RequestBody != nil && op.RequestBody.Content["multipart/form-data"] != nil {
		return
	}
	op.MaxBodyBytes = MaxRequestBodyBytes
}
