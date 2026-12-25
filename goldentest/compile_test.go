package goldentest

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/generate"
)

// schemaStub is written only into a temp copy so `tsc --noEmit` can check
// make-resource list/form pages. Those files import ../api/generated/schema
// paths that exist after `gombit client generate` / `gombit dev`, not in the
// resource generator output. It is never committed in testdata/golden. The
// scaffold's own pages typecheck against it too: the sessions page needs
// delete and components.schemas.AuthSession.
const schemaStub = `export type components = {
  schemas: {
    AuthSession: {
      client_address: string;
      current: boolean;
      expires_at: string;
      id: string;
      last_refreshed_at: string;
      location: string;
      user_agent: string;
    };
  };
};
type StubParameters = {
  query?: never;
  header?: never;
  path?: { id?: string };
  cookie?: never;
};
type StubGet<Row> = {
  parameters?: StubParameters;
  responses: {
    200: {
      headers: { [name: string]: unknown };
      content: {
        "application/json": { data?: Array<Row> | null };
      };
    };
  };
};
type StubDelete = {
  parameters: {
    query?: { scope?: "others" | "all" };
    header?: never;
    path?: { id?: string };
    cookie?: never;
  };
  responses: {
    200: {
      headers: { [name: string]: unknown };
      content: {
        "application/json": { data?: Record<string, unknown> };
      };
    };
  };
};
type StubPost = {
  requestBody: {
    content: {
      "application/json": { [key: string]: unknown };
    };
  };
  responses: {
    200: {
      headers: { [name: string]: unknown };
      content: {
        "application/json": { data?: Record<string, unknown> };
      };
    };
  };
};
export type paths = {
  "/api/v1/auth/sessions": {
    parameters?: StubParameters;
    get: StubGet<components["schemas"]["AuthSession"]>;
    delete: StubDelete;
    post: StubPost;
  };
  [path: string]: {
    parameters?: StubParameters;
    get: StubGet<{ id?: unknown; name?: unknown; price?: unknown } & Record<string, unknown>>;
    delete: StubDelete;
    post: StubPost;
  };
};
`

func compileBackend(t *testing.T, appDir string) {
	t.Helper()
	copyDir := filepath.Join(t.TempDir(), "compile")
	copyTree(t, appDir, copyDir)
	appendLocalReplace(t, copyDir)

	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = copyDir
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}
	build := exec.Command("go", "build", "./...")
	build.Dir = copyDir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./...: %v\n%s", err, out)
	}
}

// generateAndCompileBackend proves a model-first make-resource app builds end to
// end: it runs `gombit generate` (Program Mode) to produce the generator-owned
// *.gen.go + seed hooks, then compiles. It works in a temp copy carrying the
// local framework replace (the committed golden stays replace-free), the same
// isolation compileBackend uses — plus the replace is what lets generate's loader
// `go run` resolve this working tree's resourcegen.RenderResource. The raw scaffold
// (model + marker, no handler) does not compile on its own, by design: generate
// produces the CRUD plumbing.
func generateAndCompileBackend(t *testing.T, appDir string) {
	t.Helper()
	copyDir := filepath.Join(t.TempDir(), "compile")
	copyTree(t, appDir, copyDir)
	appendLocalReplace(t, copyDir)

	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = copyDir
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}
	if err := generate.Generate(context.Background(), generate.Options{
		WorkDir: copyDir,
		Stdout:  io.Discard,
		Stderr:  io.Discard,
	}); err != nil {
		t.Fatalf("gombit generate: %v", err)
	}
	build := exec.Command("go", "build", "./...")
	build.Dir = copyDir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./...: %v\n%s", err, out)
	}
}

// generateAndTestBackend is generateAndCompileBackend, then `go test pkg`
// with one extra test file (relPath, content) written into the temp copy:
// the generated code, run.
func generateAndTestBackend(t *testing.T, appDir, relPath, content, pkg string) {
	t.Helper()
	copyDir := filepath.Join(t.TempDir(), "run")
	copyTree(t, appDir, copyDir)
	appendLocalReplace(t, copyDir)
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = copyDir
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}
	if err := generate.Generate(context.Background(), generate.Options{WorkDir: copyDir, Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("gombit generate: %v", err)
	}
	if err := os.WriteFile(filepath.Join(copyDir, relPath), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	test := exec.Command("go", "test", "-count=1", pkg) // #nosec G204 -- fixed test arguments
	test.Dir = copyDir
	if out, err := test.CombinedOutput(); err != nil {
		t.Fatalf("go test %s: %v\n%s", pkg, err, out)
	}
}

func appendLocalReplace(t *testing.T, appDir string) {
	t.Helper()
	goModPath := filepath.Join(appDir, "go.mod")
	// #nosec G304 -- temp copy of generated go.mod
	mod, err := os.OpenFile(goModPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open go.mod: %v", err)
	}
	_, writeErr := mod.WriteString("\nreplace " + gombitModule + " => " + moduleRoot(t) + "\n")
	if closeErr := mod.Close(); closeErr != nil {
		t.Fatalf("close go.mod: %v", closeErr)
	}
	if writeErr != nil {
		t.Fatalf("write replace: %v", writeErr)
	}
}

// typecheckFrontend returns the frontend directory it checked: a copy, with its
// dependencies installed.
func typecheckFrontend(t *testing.T, appDir string, stubGeneratedSchema bool) string {
	t.Helper()
	if !hasNode() {
		t.Skip("npx/npm not available")
	}

	copyDir := filepath.Join(t.TempDir(), "frontend-check")
	copyTree(t, appDir, copyDir)
	frontend := filepath.Join(copyDir, "frontend")
	if _, err := os.Stat(filepath.Join(frontend, "package.json")); err != nil {
		t.Fatalf("generated frontend/package.json: %v", err)
	}
	if stubGeneratedSchema {
		stubDir := filepath.Join(frontend, "src", "api", "generated")
		if err := os.MkdirAll(stubDir, 0o750); err != nil {
			t.Fatalf("mkdir schema stub: %v", err)
		}
		stubPath := filepath.Join(stubDir, "schema.ts")
		if err := os.WriteFile(stubPath, []byte(schemaStub), 0o600); err != nil {
			t.Fatalf("write schema stub: %v", err)
		}
	}

	install := exec.Command("npm", "install", "--no-fund", "--no-audit", "--ignore-scripts")
	install.Dir = frontend
	install.Env = append(os.Environ(), "npm_config_update_notifier=false")
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("npm install: %v\n%s", err, out)
	}
	//nolint:gosec // frontend is a generated tree; tsc args are fixed
	tsc := exec.Command("npx", "--no-install", "tsc", "--noEmit")
	tsc.Dir = frontend
	if out, err := tsc.CombinedOutput(); err != nil {
		t.Fatalf("npx tsc --noEmit: %v\n%s", err, out)
	}
	if !stubGeneratedSchema {
		//nolint:gosec // frontend is a generated tree; vite args are fixed
		build := exec.Command("npx", "--no-install", "vite", "build")
		build.Dir = frontend
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("npx vite build: %v\n%s", err, out)
		}
	}
	return frontend
}

// checkRefresh runs the API client in frontend, which typecheckFrontend
// returned, against a fake server (#580). See testdata/refresh_harness.mjs.
func checkRefresh(t *testing.T, frontend, auth string) {
	t.Helper()
	harness, err := os.ReadFile(filepath.Join("testdata", "refresh_harness.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	// #nosec G703 -- next to node_modules, in a temp dir: it imports Vite
	if err := os.WriteFile(filepath.Join(frontend, "refresh_harness.mjs"), harness, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "refresh_harness.mjs", auth) // #nosec G204 -- fixed arguments
	cmd.Dir = frontend
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("refresh harness (%s): %v\n%s", auth, err, out)
	}
}

func hasNode() bool {
	if _, err := exec.LookPath("npx"); err != nil {
		return false
	}
	if _, err := exec.LookPath("npm"); err != nil {
		return false
	}
	return true
}

func requireNode(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("npx openapi-typescript path handling differs on Windows")
	}
	if !hasNode() {
		t.Skip("npx/npm not available")
	}
}
