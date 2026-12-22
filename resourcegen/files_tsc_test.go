//go:build !integration

package resourcegen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDecimalDefaultIsAString typechecks the generated form default. It lives
// outside the integration build so the Postgres and MySQL jobs, which run
// `go test -tags integration ./resourcegen` without installing adminui
// node_modules, do not execute it. The test job installs that typescript
// binary first. A missing binary fails with the exec error.
func TestDecimalDefaultIsAString(t *testing.T) {
	fields, err := parseFields([]string{"price:decimal:default=19.99"}, "person")
	if err != nil {
		t.Fatal(err)
	}
	name, err := parseResourceName("Person")
	if err != nil {
		t.Fatal(err)
	}
	form := renderFormTSX(newRenderContext("github.com/example/demo", name, fields, "/api/v1", "minimal", false, false))
	start := strings.Index(form, "type FormValues")
	end := strings.Index(form, "export function")
	if start < 0 || end < start {
		t.Fatalf("form missing FormValues:\n%s", form)
	}
	values := form[start:end]
	defStart := strings.Index(form, "defaultValues:")
	if defStart < 0 {
		t.Fatalf("form missing defaultValues:\n%s", form)
	}
	rel := form[defStart:]
	brace := strings.Index(rel, "}")
	if brace < 0 {
		t.Fatalf("form missing defaultValues close:\n%s", form)
	}
	obj := strings.TrimSpace(strings.TrimPrefix(rel[:brace+1], "defaultValues:"))
	snippet := values + "const check: FormValues = " + obj + ";\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "form.ts")
	if err := os.WriteFile(path, []byte(snippet), 0o600); err != nil {
		t.Fatal(err)
	}
	tsc := filepath.Join(resourcegenModuleRoot(t), "internal", "adminui", "node_modules", "typescript", "bin", "tsc")
	cmd := exec.Command(tsc, "--strict", "--noEmit", "--target", "ES2022", path) // #nosec G204 -- tsc is the repo's own typescript binary
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("decimal default does not typecheck as a string: %v\n%s\n--- snippet ---\n%s", err, out, snippet)
	}
}

// TestGeneratedPagesTypecheck runs the scaffold's own typecheck over whole
// generated pages, for both UI presets. The scaffolded build is
// `tsc --noEmit && vite build`, so a page that does not typecheck stops the
// app's frontend from building (#474). The API modules are stubbed: their types
// come from the app's OpenAPI document, which does not exist here.
func TestGeneratedPagesTypecheck(t *testing.T) {
	root := resourcegenModuleRoot(t)
	config, err := os.ReadFile(filepath.Join(root, "scaffold", "templates", "frontend", "tsconfig.json.tmpl")) // #nosec G304 -- repo file
	if err != nil {
		t.Fatal(err)
	}
	fields, err := parseFields([]string{
		"price:decimal:required,min=0,max=100",
		"discount:decimal:nullable,min=-007.50,max=010.50",
		"floor:decimal:min=-1",
		"ceiling:decimal(10,2):max=99.99,default=1.50",
		"plain:decimal",
		"quantity:int:required,min=0,max=150",
		"stock:uint:nullable,max=10",
		"title:string:required,max_length=8,regex=^[a-z]+$",
		"note:text",
		"active:bool:default=true",
		"starts_at:time",
		"day:date",
		"state:enum(draft,live):required",
	}, "priced")
	if err != nil {
		t.Fatal(err)
	}
	name, err := parseResourceName("Priced")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	files := map[string]string{
		"tsconfig.json": string(config),
		"src/api/client.ts": `import type { paths } from "./generated/schema";
type Resource = paths[keyof paths];
type ListBody = Resource["get"]["responses"][200]["content"]["application/json"];
type CreateBody = Resource["post"]["requestBody"]["content"]["application/json"];
export declare function useApiClient(): {
  GET(path: keyof paths): Promise<{ data?: ListBody }>;
  POST(path: keyof paths, init: { body: CreateBody }): Promise<{ data?: unknown }>;
};
`,
		"src/api/formErrors.ts": `import type { FieldValues, UseFormSetError } from "react-hook-form";
export declare function applyContractErrors<T extends FieldValues>(setError: UseFormSetError<T>, err: unknown): boolean;
`,
		"src/api/generated/client.ts": `export declare function unwrap<T>(result: { data?: T }): Promise<T | undefined>;
`,
		"src/api/generated/schema.ts": `type Row = Record<string, string | number | boolean | null>;
export type paths = {
  "` + defaultAPIPrefix + name.HTTPPath + `": {
    get: { responses: { 200: { content: { "application/json": { data?: Row[] | null } } } } };
    post: { requestBody: { content: { "application/json": Row } } };
  };
};
`,
	}
	for _, ui := range []string{"minimal", "mui"} {
		ctx := newRenderContext("github.com/example/demo", name, fields, defaultAPIPrefix, ui, false, false)
		files["src/"+ui+"/form.tsx"] = renderFormTSX(ctx)
		files["src/"+ui+"/list.tsx"] = renderListTSX(ctx)
	}
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	modules := filepath.Join(root, "internal", "adminui", "node_modules")
	if err := os.Symlink(modules, filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(modules, "typescript", "bin", "tsc"), "--noEmit", "--project", dir) // #nosec G204 -- tsc is the repo's own typescript binary
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated pages do not typecheck: %v\n%s", err, out)
	}
}
