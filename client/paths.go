package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gombit-dev/gombit/internal/urlbase"
)

// TypedAPIPrefix is D8 / DEFAULT_API_PREFIX. Scaffolded pages and the
// placeholder OpenAPI client use these path keys. gombit client generate
// rewrites live Huma paths to this prefix before openapi-typescript so
// `client.GET("/api/v1/...")` keeps typechecking after GOMBIT_API_PREFIX
// changes. rewriteAPIRequest maps them back to the live prefix on the wire.
const TypedAPIPrefix = "/api/v1"

// liveAPIPrefix is the canonical form of an APIPrefix option.
func liveAPIPrefix(option string) (string, error) {
	if option == "" {
		return TypedAPIPrefix, nil
	}
	live := urlbase.CanonicalAPIPrefix(option)
	if live == "" {
		return "", fmt.Errorf("client: API prefix %q %s", option, urlbase.APIPrefixProblem(option))
	}
	return live, nil
}

// rewriteSpecPathsForTypedClient copies spec and rewrites the OpenAPI path
// keys under live, the API prefix the app runs with, to TypedAPIPrefix. The
// caller's document on disk is not modified (examples/client contract-drift
// still compares live Huma paths). A path outside live keeps its key, and a
// spec with nothing to rewrite is returned unchanged.
//
// live has to be given: the paths alone do not tell it (issue #506). When all
// of them are /svc/auth/..., the prefix can be /svc or /svc/auth.
//
// found reports whether a path is under live. A spec that has paths, but none
// there, most likely comes from an app that runs with another prefix.
func rewriteSpecPathsForTypedClient(spec []byte, live string) (out []byte, found bool, err error) {
	var doc map[string]any
	decoder := json.NewDecoder(bytes.NewReader(spec))
	decoder.UseNumber() // an int64 bound does not fit a float64
	if err := decoder.Decode(&doc); err != nil {
		return nil, false, fmt.Errorf("client: parse spec for path rewrite: %w", err)
	}
	rawPaths, ok := doc["paths"].(map[string]any)
	if !ok || len(rawPaths) == 0 {
		return spec, true, nil
	}

	rewritten := make(map[string]any, len(rawPaths))
	for path, value := range rawPaths {
		if path == live || strings.HasPrefix(path, live+"/") {
			rewritten[TypedAPIPrefix+path[len(live):]] = value
			found = true
		}
	}
	if !found || live == TypedAPIPrefix {
		return spec, found, nil
	}
	for path, value := range rawPaths {
		if path == live || strings.HasPrefix(path, live+"/") {
			continue
		}
		// An app can also have a path that is literally /api/v1/x. The client
		// sends that key to live, so a path under live keeps it.
		if _, taken := rewritten[path]; !taken {
			rewritten[path] = value
		}
	}
	doc["paths"] = rewritten
	out, err = json.Marshal(doc)
	if err != nil {
		return nil, false, fmt.Errorf("client: marshal rewritten spec: %w", err)
	}
	return out, true, nil
}
