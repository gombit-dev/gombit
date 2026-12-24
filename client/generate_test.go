package client

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/contract"
)

func TestGenerateWritesCompilingClient(t *testing.T) {
	requireNode(t)

	workDir := t.TempDir()
	specPath := writeSampleSpec(t, workDir)
	outDir := filepath.Join(workDir, "frontend", "src", "api", "generated")
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)

	err := Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		Stdout:   stdout,
		Stderr:   stderr,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v; stderr=%s", err, stderr.String())
	}
	for _, name := range []string{"schema.ts", "client.ts", "error.ts"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	if !strings.Contains(stdout.String(), "created") {
		t.Fatalf("stdout = %q, want created files", stdout.String())
	}
	if !strings.Contains(stdout.String(), openapiFetchPackage) {
		t.Fatalf("stdout = %q, want %s dependency hint", stdout.String(), openapiFetchPackage)
	}

	schema := readFile(t, filepath.Join(outDir, "schema.ts"))
	if !strings.Contains(schema, generatedBanner) {
		t.Fatal("schema.ts missing generated banner")
	}
	if !strings.Contains(schema, "/api/v1/widgets") {
		t.Fatalf("schema.ts missing sample path; head=%s", truncate(schema, 400))
	}
	if strings.Contains(schema, "/raw/ping") {
		t.Fatal("schema.ts unexpectedly contains raw Gin route")
	}

	errorSrc := readFile(t, filepath.Join(outDir, "error.ts"))
	for _, want := range []string{"D10ErrorBody", "request_id", "fields", "ContractError"} {
		if !strings.Contains(errorSrc, want) {
			t.Fatalf("error.ts missing %s", want)
		}
	}
	clientSrc := readFile(t, filepath.Join(outDir, "client.ts"))
	if strings.Contains(clientSrc, "localStorage") || strings.Contains(clientSrc, "sessionStorage") {
		t.Fatal("generated client must not use web storage for tokens")
	}
	if !strings.Contains(clientSrc, "getAccessToken") {
		t.Fatal("client.ts missing in-memory token hook")
	}

	typecheckGenerated(t, workDir, outDir)
}

func TestGenerateNormalizesCustomPrefixPathKeys(t *testing.T) {
	requireNode(t)

	workDir := t.TempDir()
	specPath := writeSpecWithPrefix(t, workDir, "/svc/v2")
	raw := readFile(t, specPath)
	if !strings.Contains(raw, `"/svc/v2/widgets"`) {
		t.Fatalf("precondition: spec missing live /svc/v2 path: %s", truncate(raw, 200))
	}
	if strings.Contains(raw, `"/api/v1/widgets"`) {
		t.Fatal("precondition: live spec unexpectedly already uses /api/v1 path keys")
	}

	outDir := filepath.Join(workDir, "frontend", "src", "api", "generated")
	stderr := new(bytes.Buffer)
	err := Generate(context.Background(), Options{
		WorkDir:   workDir,
		SpecPath:  specPath,
		OutDir:    outDir,
		APIPrefix: "/svc/v2",
		Stdout:    ioDiscard{},
		Stderr:    stderr,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v; stderr=%s", err, stderr.String())
	}

	// The committed / on-disk OpenAPI document keeps live Huma paths
	// (contract-drift compares that document, not the typed client keys).
	if got := readFile(t, specPath); !strings.Contains(got, `"/svc/v2/widgets"`) {
		t.Fatal("Generate() rewrote the caller's OpenAPI document")
	}

	schema := readFile(t, filepath.Join(outDir, "schema.ts"))
	if !strings.Contains(schema, `"/api/v1/widgets"`) {
		t.Fatalf("schema.ts missing typed /api/v1/widgets key; head=%s", truncate(schema, 400))
	}
	if strings.Contains(schema, "/svc/v2/") {
		t.Fatalf("schema.ts still has live prefix /svc/v2: %s", truncate(schema, 400))
	}

	typecheckGenerated(t, workDir, outDir)
}

func TestGenerateDryRunDoesNotWrite(t *testing.T) {
	workDir := t.TempDir()
	specPath := writeSampleSpec(t, workDir)
	outDir := filepath.Join(workDir, "out")
	stdout := new(bytes.Buffer)

	err := Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		DryRun:   true,
		Stdout:   stdout,
	})
	if err != nil {
		t.Fatalf("Generate(dry-run) error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "schema.ts")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote schema.ts")
	}
	if !strings.Contains(stdout.String(), "create") {
		t.Fatalf("dry-run stdout = %q, want create", stdout.String())
	}
}

func TestGenerateDryRunRefusesUserOwnedFile(t *testing.T) {
	workDir := t.TempDir()
	specPath := writeSampleSpec(t, workDir)
	outDir := filepath.Join(workDir, "out")
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	owned := filepath.Join(outDir, "client.ts")
	if err := os.WriteFile(owned, []byte("export const mine = true;\n"), 0o600); err != nil {
		t.Fatalf("write user file: %v", err)
	}

	stdout := new(bytes.Buffer)
	err := Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		DryRun:   true,
		Stdout:   stdout,
	})
	if err == nil {
		t.Fatal("Generate(dry-run) error = nil, want refuse overwrite")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("Generate(dry-run) error = %q, want --force", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("dry-run stdout = %q, want empty after refuse", stdout.String())
	}
	if got := readFile(t, owned); got != "export const mine = true;\n" {
		t.Fatal("dry-run changed user-owned client.ts")
	}

	stdout.Reset()
	err = Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		DryRun:   true,
		Force:    true,
		Stdout:   stdout,
	})
	if err != nil {
		t.Fatalf("Generate(dry-run, force) error = %v", err)
	}
	if !strings.Contains(stdout.String(), "modify") {
		t.Fatalf("dry-run force stdout = %q, want modify", stdout.String())
	}
	if got := readFile(t, owned); got != "export const mine = true;\n" {
		t.Fatal("dry-run force wrote client.ts")
	}
}

func TestGenerateRefusesUserOwnedFile(t *testing.T) {
	requireNode(t)

	workDir := t.TempDir()
	specPath := writeSampleSpec(t, workDir)
	outDir := filepath.Join(workDir, "out")
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	owned := filepath.Join(outDir, "client.ts")
	if err := os.WriteFile(owned, []byte("export const mine = true;\n"), 0o600); err != nil {
		t.Fatalf("write user file: %v", err)
	}

	err := Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
	})
	if err == nil {
		t.Fatal("Generate() error = nil, want refuse overwrite")
	}
	if !errors.Is(err, ErrNotGenerated) {
		t.Fatalf("Generate() error = %v, want ErrNotGenerated", err)
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("Generate() error = %q, want --force", err)
	}

	stdout := new(bytes.Buffer)
	err = Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		DryRun:   true,
		Stdout:   stdout,
	})
	if err == nil {
		t.Fatal("Generate(dry-run) error = nil, want refuse overwrite")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("Generate(dry-run) error = %q, want --force", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("dry-run stdout = %q, want empty after refuse", stdout.String())
	}
	if got := readFile(t, owned); got != "export const mine = true;\n" {
		t.Fatal("dry-run changed user-owned client.ts")
	}

	err = Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		Force:    true,
		Stdout:   ioDiscard{},
		Stderr:   ioDiscard{},
	})
	if err != nil {
		t.Fatalf("Generate(force) error = %v", err)
	}
	got := readFile(t, owned)
	if !strings.Contains(got, generatedBanner) {
		t.Fatal("force did not replace user-owned client.ts")
	}
}

func TestGenerateIsIdempotent(t *testing.T) {
	requireNode(t)

	workDir := t.TempDir()
	specPath := writeSampleSpec(t, workDir)
	outDir := filepath.Join(workDir, "out")
	opts := Options{
		WorkDir:  workDir,
		SpecPath: specPath,
		OutDir:   outDir,
		Stdout:   ioDiscard{},
		Stderr:   ioDiscard{},
	}
	if err := Generate(context.Background(), opts); err != nil {
		t.Fatalf("first Generate() error = %v", err)
	}
	first := map[string]string{
		"schema.ts": readFile(t, filepath.Join(outDir, "schema.ts")),
		"client.ts": readFile(t, filepath.Join(outDir, "client.ts")),
		"error.ts":  readFile(t, filepath.Join(outDir, "error.ts")),
	}
	if err := Generate(context.Background(), opts); err != nil {
		t.Fatalf("second Generate() error = %v", err)
	}
	for _, name := range []string{"schema.ts", "client.ts", "error.ts"} {
		second := readFile(t, filepath.Join(outDir, name))
		if first[name] != second {
			t.Fatalf("re-generate changed %s", name)
		}
	}
}

func TestGenerateRequiresSpec(t *testing.T) {
	err := Generate(context.Background(), Options{
		WorkDir:  t.TempDir(),
		SpecPath: "missing.json",
	})
	if err == nil {
		t.Fatal("Generate() error = nil, want missing spec")
	}
}

func TestGenerateRejectsEmptySpec(t *testing.T) {
	workDir := t.TempDir()
	path := filepath.Join(workDir, "openapi.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("write empty spec: %v", err)
	}
	err := Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: path,
	})
	if err == nil {
		t.Fatal("Generate() error = nil, want empty spec")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Fatalf("Generate() error = %q, want empty", err)
	}
}

func TestGenerateRejectsNon31Spec(t *testing.T) {
	workDir := t.TempDir()
	path := filepath.Join(workDir, "openapi.json")
	if err := os.WriteFile(path, []byte(`{"openapi":"3.0.3","info":{"title":"t","version":"0"},"paths":{}}`), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	err := Generate(context.Background(), Options{
		WorkDir:  workDir,
		SpecPath: path,
	})
	if err == nil {
		t.Fatal("Generate() error = nil, want non-3.1 spec")
	}
	if !strings.Contains(err.Error(), "3.1") {
		t.Fatalf("Generate() error = %q, want 3.1", err)
	}
}

func writeSampleSpec(t *testing.T, workDir string) string {
	t.Helper()
	return writeSpecWithPrefix(t, workDir, "")
}

func writeSpecWithPrefix(t *testing.T, workDir, prefix string) string {
	t.Helper()
	app, err := sampleAppWithPrefix(prefix)
	if err != nil {
		t.Fatalf("sampleAppWithPrefix(%q) error = %v", prefix, err)
	}
	path := filepath.Join(workDir, "openapi.json")
	if err := contract.WriteOpenAPI(path, app.API()); err != nil {
		t.Fatalf("WriteOpenAPI: %v", err)
	}
	return path
}

func typecheckGenerated(t *testing.T, workDir, outDir string) {
	t.Helper()

	relOut, err := filepath.Rel(workDir, outDir)
	if err != nil {
		t.Fatalf("rel: %v", err)
	}
	relOut = filepath.ToSlash(relOut)

	writeFile(t, filepath.Join(workDir, "package.json"), `{
  "name": "gombit-client-compile",
  "private": true,
  "type": "module",
  "dependencies": {
    "openapi-fetch": "`+strings.TrimPrefix(openapiFetchPackage, "openapi-fetch@")+`"
  },
  "devDependencies": {
    "typescript": "5.9.3"
  }
}
`)
	writeFile(t, filepath.Join(workDir, "tsconfig.json"), `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ES2022",
    "moduleResolution": "bundler",
    "strict": true,
    "skipLibCheck": true,
    "noEmit": true
  },
  "include": ["usage.ts", "`+relOut+`/**/*.ts"]
}
`)
	writeFile(t, filepath.Join(workDir, "usage.ts"), `
import {
  ContractError,
  createGombitClient,
  isD10ErrorBody,
  unwrap,
} from "./`+relOut+`/client";

const client = createGombitClient({
  baseUrl: "http://127.0.0.1:8080",
  getAccessToken: () => undefined,
});

export async function listWidgets() {
  const result = await client.GET("/api/v1/widgets");
  if (result.error) {
    if (isD10ErrorBody(result.error)) {
      const code: string = result.error.error.code;
      const fields = result.error.error.fields;
      void code;
      void fields;
    }
    throw ContractError.fromResponse(result.response, result.error);
  }
  return unwrap(result);
}

export async function createWidget() {
  return unwrap(await client.POST("/api/v1/widgets", {
    body: { name: "Second widget", color: "green" },
  }));
}

// unwrap's declared type is part of the contract, and tsc is the only harness
// that can read it: the runtime harnesses in client/testdata run the same
// bytes and see the same undefined either way.
type Exact<A, B> = [A] extends [B]
  ? [B] extends [A]
    ? true
    : false
  : false;

// A response whose contract declares no body has a data type no value
// inhabits, so the success value unwrap resolves is undefined, and nothing
// else.
declare const noContentResult: {
  data: never;
  error?: never;
  response: Response;
};
async function resolvedNoContent() {
  return unwrap(noContentResult);
}
const noContentIsUndefined: Exact<
  Awaited<ReturnType<typeof resolvedNoContent>>,
  undefined
> = true;
void noContentIsUndefined;

export async function bodyWasWithheld() {
  const result = await unwrap<{ id: number }>({
    response: new Response(null, { status: 200 }),
  });
  // @ts-expect-error — unwrap cannot hand back a data type it never received.
  const promised: { id: number } = result;
  void promised;
}

// The row a scaffolded list page reads off the result, typechecked against
// the client this generator emits rather than a copy of its types: narrowing
// the undefined is what leaves the array usable.
export async function listWidgetRows() {
  const listed = await unwrap(await client.GET("/api/v1/widgets"));
  const rows: { color?: string; id: string; name: string }[] =
    listed && Array.isArray(listed.data) ? listed.data : [];
  return rows;
}
`)

	install := exec.Command("npm", "install", "--no-fund", "--no-audit")
	install.Dir = workDir
	install.Env = append(os.Environ(), "npm_config_update_notifier=false")
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("npm install: %v\n%s", err, out)
	}
	//nolint:gosec // workDir is t.TempDir; tsc is invoked with fixed args
	tsc := exec.Command("npx", "--no-install", "tsc", "--noEmit", "-p", workDir)
	tsc.Dir = workDir
	if out, err := tsc.CombinedOutput(); err != nil {
		t.Fatalf("tsc --noEmit: %v\n%s", err, out)
	}
}

// A relative WorkDir is applied once to SpecPath and OutDir, also for the npx
// process, which runs in WorkDir (issue #698).
func TestRelativeWorkDir(t *testing.T) {
	npx := standInNPX(t, `cp "$3" "$5"`)
	const spec = `{"openapi":"3.1.0","paths":{"/api/v1/widgets":{}}}`
	for name, write := range map[string]func() error{
		"Generate": func() error {
			if err := os.WriteFile(filepath.Join("app", "openapi.json"), []byte(spec), 0o600); err != nil {
				return err
			}
			return Generate(context.Background(), Options{WorkDir: "app", OutDir: "out", NPXBinary: npx})
		},
		"CheckDrift": func() error {
			return CheckDrift(context.Background(), DriftOptions{
				WorkDir: "app", SpecPath: "openapi.json", OutDir: "out", SpecBytes: []byte(spec), Write: true, NPXBinary: npx,
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir("app", 0o750); err != nil {
				t.Fatal(err)
			}
			if err := write(); err != nil {
				t.Fatal(err)
			}
			if schema := readFile(t, filepath.Join("app", "out", "schema.ts")); !strings.Contains(schema, "/api/v1/widgets") {
				t.Errorf("schema.ts = %s, want the path of the document", schema)
			}
			if _, err := os.Stat(filepath.Join("app", "app")); !os.IsNotExist(err) {
				t.Errorf("app/app exists (%v), want nothing written there", err)
			}
		})
	}
}

// An openapi-typescript that exits 0 without a schema is a failure: the
// client's schema.ts must not become an empty file.
func TestGenerateRefusesAnEmptySchema(t *testing.T) {
	dir := t.TempDir()
	writeSampleSpec(t, dir)
	err := Generate(context.Background(), Options{WorkDir: dir, SpecPath: "openapi.json", OutDir: "out", NPXBinary: standInNPX(t, ":")})
	if err == nil || !strings.Contains(err.Error(), "wrote no schema") {
		t.Errorf("Generate() error = %v, want one that says no schema was written", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "out")); len(entries) != 0 {
		t.Errorf("out has %v, want nothing", entries)
	}
}

// standInNPX is an npx that runs command, called as
// npx --yes openapi-typescript@x <document> -o <schema>.
func standInNPX(t *testing.T, command string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in npx is a shell script")
	}
	path := filepath.Join(t.TempDir(), "npx")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+command+"\n"), 0o700); err != nil { // #nosec G306 -- it has to be executable.
		t.Fatal(err)
	}
	return path
}

func requireNode(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("npx openapi-typescript path handling differs on Windows")
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm not available")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	// #nosec G304 -- test fixture path
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) {
	return len(p), nil
}
