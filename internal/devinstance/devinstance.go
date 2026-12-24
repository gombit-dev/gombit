// Package devinstance names what `gombit dev` and the app it starts share, so
// that the OpenAPI watcher can tell its own backend from another server on the
// same address (#510).
package devinstance

const (
	// Env carries a random id from `gombit dev` to the backend it starts.
	Env = "GOMBIT_DEV_INSTANCE"
	// Header returns that id with the app's OpenAPI document.
	Header = "Gombit-Dev-Instance"
	// SpecPath is the document the watcher reads.
	SpecPath = "/openapi.json"
)
