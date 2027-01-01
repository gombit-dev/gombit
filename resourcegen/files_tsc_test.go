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

// TestGeneratedPagesFollowTheClient typechecks generated pages against the
// types gombit client generate gives the resource, and against those of the
// resource after a field is renamed on the backend. The pages must be a
// TypeScript error then, as docs/tutorial.md says: a cast hid it (#733).
func TestGeneratedPagesFollowTheClient(t *testing.T) {
	root := resourcegenModuleRoot(t)
	config, err := os.ReadFile(filepath.Join(root, "scaffold", "templates", "frontend", "tsconfig.json.tmpl")) // #nosec G304 -- repo file
	if err != nil {
		t.Fatal(err)
	}
	fields, err := parseFields([]string{
		"title:string:required", "label:string:default=hi", "done:bool", "count:int:nullable",
		"meta:json", "extra:json:required", "discount:decimal:nullable", "cost:decimal:default=1.50",
		"starts_at:time", "ends_at:time:required", "opens:time_of_day", "closes:time_of_day:required",
		"day:date", "ref:uuid", "mail:email", "state:enum(draft,live):required", "doc:file", "photo:image:required",
	}, "task")
	if err != nil {
		t.Fatal(err)
	}
	// As openapi-typescript writes the create body and the row.
	const createBody = `
  title: string; label?: string; done: boolean; count: number;
  meta: (Record<string, never> | null) | (unknown[] | null); extra: Record<string, never> | unknown[];
  discount: string | null; cost?: string | null;
  starts_at: string | null; ends_at: string; opens: string | null; closes: string;
  day: string | null; ref: string | null; mail: string | null; state: "draft" | "live"; doc: string | null; photo: string;
`
	const row = `
  id: number; title: string; label: string; done: boolean; count: number;
  meta: (Record<string, never> | null) | (unknown[] | null); extra: Record<string, never> | unknown[];
  discount: string | null; cost: string;
  starts_at: string | null; ends_at: string; opens: string | null; closes: string;
  day: string | null; ref: string | null; mail: string | null; state: string; doc: FileInfo; photo: FileInfo;
`
	name, err := parseResourceName("Task")
	if err != nil {
		t.Fatal(err)
	}
	// A dir of pages per renamed field; "" renames none.
	renames := []string{"", "title", "label", "meta", "doc", "discount"}
	dir := t.TempDir()
	files := map[string]string{"tsconfig.json": string(config)}
	for _, renamed := range renames {
		rename := func(types string) string {
			if renamed == "" {
				return types
			}
			out := strings.NewReplacer(" "+renamed+":", " renamed:", " "+renamed+"?:", " renamed?:").Replace(types)
			if out == types {
				t.Fatalf("no field %s in the types", renamed)
			}
			return out
		}
		src := "src/as_is/"
		if renamed != "" {
			src = "src/" + renamed + "/"
		}
		path := defaultAPIPrefix + name.HTTPPath
		files[src+"api/client.ts"] = `import type { paths } from "./generated/schema";
type Grant = { data: { key: string; upload: { method: string; url: string } } };
type Post = {
  (path: "` + path + `", init: { body: paths["` + path + `"]["post"]["requestBody"]["content"]["application/json"] }): Promise<{ data?: unknown }>;
  (path: "` + path + `/uploads/doc" | "` + path + `/uploads/photo", init: { body: { size: number; content_type: string; filename?: string } }): Promise<{ data?: Grant }>;
};
export declare function useApiClient(): {
  GET(path: "` + path + `"): Promise<{ data?: paths["` + path + `"]["get"]["responses"][200]["content"]["application/json"] }>;
  POST: Post;
};
`
		files[src+"api/formErrors.ts"] = `import type { FieldValues, UseFormSetError } from "react-hook-form";
export declare function applyContractErrors<T extends FieldValues>(setError: UseFormSetError<T>, err: unknown): boolean;
`
		files[src+"api/generated/client.ts"] = `export declare function unwrap<T>(result: { data?: T }): Promise<T | undefined>;
`
		files[src+"api/generated/schema.ts"] = `type FileInfo = { key: string; filename?: string; url?: string };
type CreateBody = {` + rename(createBody) + `};
type Row = {` + rename(row) + `};
export type paths = {
  "` + path + `": {
    get: { responses: { 200: { content: { "application/json": { data?: Row[] | null } } } } };
    post: { requestBody: { content: { "application/json": CreateBody } } };
  };
};
`
		for _, ui := range []string{"minimal", "mui"} {
			ctx := newRenderContext("github.com/example/demo", name, fields, defaultAPIPrefix, ui, false, false)
			files[src+ui+"/form.tsx"] = renderFormTSX(ctx)
			files[src+ui+"/list.tsx"] = renderListTSX(ctx)
		}
	}
	for rel, content := range files {
		file := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	modules := filepath.Join(root, "internal", "adminui", "node_modules")
	if err := os.Symlink(modules, filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(modules, "typescript", "bin", "tsc"), "--noEmit", "--pretty", "false", "--project", dir) // #nosec G204 -- tsc is the repo's own typescript binary
	cmd.Dir = dir
	raw, err := cmd.CombinedOutput()
	out := string(raw)
	if err == nil {
		t.Fatal("tsc accepts the pages of a renamed field")
	}
	for _, renamed := range renames {
		if renamed == "" {
			continue
		}
		for _, page := range []string{"minimal/form.tsx", "minimal/list.tsx", "mui/form.tsx", "mui/list.tsx"} {
			found := false
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(line, "src/"+renamed+"/"+page) {
					found = true
					if !strings.Contains(line, "'"+renamed+"'") {
						t.Errorf("%s renamed: %s", renamed, line)
					}
				}
			}
			if !found {
				t.Errorf("%s renamed: %s is no TypeScript error", renamed, page)
			}
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "src/as_is/") || strings.HasPrefix(line, "error") || strings.Contains(line, "/api/") {
			t.Errorf("the pages do not typecheck against their own client: %s", line)
		}
	}
}
