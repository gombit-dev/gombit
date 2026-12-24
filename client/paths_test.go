package client

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRewriteSpecPathsForTypedClient(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		live      string
		paths     []string
		wantPaths []string
		wantSame  bool
		notFound  bool
	}{
		{
			name:     "already typed prefix",
			live:     "/api/v1",
			paths:    []string{"/api/v1/widgets", "/api/v1/widgets/{id}"},
			wantSame: true,
		},
		{
			name:      "custom prefix one resource",
			live:      "/svc/v2",
			paths:     []string{"/svc/v2/widgets", "/svc/v2/widgets/{id}"},
			wantPaths: []string{"/api/v1/widgets", "/api/v1/widgets/{id}"},
		},
		{
			// Issue #506: the longest common prefix is /svc/auth.
			name:      "every path has the same first segment",
			live:      "/svc",
			paths:     []string{"/svc/auth/login", "/svc/auth/refresh", "/svc/auth/logout", "/svc/auth/me"},
			wantPaths: []string{"/api/v1/auth/login", "/api/v1/auth/refresh", "/api/v1/auth/logout", "/api/v1/auth/me"},
		},
		{
			name:      "the typed prefix is under the live one",
			live:      "/api",
			paths:     []string{"/api/v1/widgets", "/api/v1/widgets/{id}"},
			wantPaths: []string{"/api/v1/v1/widgets", "/api/v1/v1/widgets/{id}"},
		},
		{
			name:      "single detail path",
			live:      "/svc/v2",
			paths:     []string{"/svc/v2/widgets/{id}"},
			wantPaths: []string{"/api/v1/widgets/{id}"},
		},
		{
			name:      "a path that is the prefix, and paths outside it",
			live:      "/svc",
			paths:     []string{"/svc", "/svc/widgets", "/svcs/widgets", "/hooks/stripe"},
			wantPaths: []string{"/api/v1", "/api/v1/widgets", "/svcs/widgets", "/hooks/stripe"},
		},
		{
			name:     "no path under the prefix",
			live:     "/api/v1",
			paths:    []string{"/svc/v2/widgets", "/svc/v2/me"},
			wantSame: true,
			notFound: true,
		},
		{
			name:     "no path under a custom prefix",
			live:     "/svc",
			paths:    []string{"/api/v1/widgets"},
			wantSame: true,
			notFound: true,
		},
		{
			name:     "empty paths object",
			live:     "/svc",
			wantSame: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spec := specWithPaths(t, tt.paths)
			got, found, err := rewriteSpecPathsForTypedClient(spec, tt.live)
			if err != nil {
				t.Fatalf("rewriteSpecPathsForTypedClient() error = %v", err)
			}
			if found == tt.notFound {
				t.Errorf("found = %v, want %v", found, !tt.notFound)
			}
			if tt.wantSame {
				if string(got) != string(spec) {
					t.Fatalf("spec = %s, want the original bytes", got)
				}
				return
			}
			if gotKeys := pathKeys(t, got); !sameStringSet(gotKeys, tt.wantPaths) {
				t.Fatalf("path keys = %v, want %v", gotKeys, tt.wantPaths)
			}
		})
	}
}

// TestRewriteSpecPathsKeepsTheLiveOperation: the client sends /api/v1/x to the
// live prefix, so that key has to describe the operation there, not one that
// the app has at /api/v1/x itself.
func TestRewriteSpecPathsKeepsTheLiveOperation(t *testing.T) {
	t.Parallel()
	for range 20 { // map order must not decide it
		out, _, err := rewriteSpecPathsForTypedClient([]byte(`{"paths":{"/api/v1/x":{"get":{"operationId":"old"}},"/svc/x":{"get":{"operationId":"live"}}}}`), "/svc")
		if err != nil {
			t.Fatal(err)
		}
		if want := `{"paths":{"/api/v1/x":{"get":{"operationId":"live"}}}}`; string(out) != want {
			t.Fatalf("spec = %s, want %s", out, want)
		}
	}
}

func TestRewriteSpecPathsKeepsNumbers(t *testing.T) {
	t.Parallel()
	const numbers = `"x-numbers":[9223372036854775807,-9223372036854775808,18446744073709551615,0.1,1e21]`
	out, _, err := rewriteSpecPathsForTypedClient([]byte(`{"paths":{"/svc/x":{}},`+numbers+`}`), "/svc")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), numbers) {
		t.Fatalf("spec = %s, want it to keep %s", out, numbers)
	}
}

func TestLiveAPIPrefix(t *testing.T) {
	t.Parallel()
	for option, want := range map[string]string{"": "/api/v1", "/svc": "/svc", "/svc/v2/": "/svc/v2"} {
		if got, err := liveAPIPrefix(option); err != nil || got != want {
			t.Errorf("liveAPIPrefix(%q) = %q, %v, want %q", option, got, err, want)
		}
	}
	for _, option := range []string{"svc", "/", "/svc//v2"} {
		if got, err := liveAPIPrefix(option); err == nil {
			t.Errorf("liveAPIPrefix(%q) = %q, want an error", option, got)
		}
	}
}

func specWithPaths(t *testing.T, paths []string) []byte {
	t.Helper()
	doc := map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "t", "version": "0"},
		"paths":   map[string]any{},
	}
	pathMap := doc["paths"].(map[string]any)
	for _, path := range paths {
		pathMap[path] = map[string]any{"get": map[string]any{"operationId": "op"}}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func pathKeys(t *testing.T, spec []byte) []string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(spec, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	raw, _ := doc["paths"].(map[string]any)
	keys := make([]string, 0, len(raw))
	for path := range raw {
		keys = append(keys, path)
	}
	return keys
}

func sameStringSet(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]int, len(want))
	for _, w := range want {
		seen[w]++
	}
	for _, g := range got {
		seen[g]--
		if seen[g] < 0 {
			return false
		}
	}
	return true
}
