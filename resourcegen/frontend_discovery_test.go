package resourcegen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFrontendListFixture(t *testing.T, workDir, pkg, name, content string) {
	t.Helper()
	dir := filepath.Join(workDir, "frontend", "src", pkg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFrontendRegistryIgnoresHandwrittenListPages(t *testing.T) {
	workDir := t.TempDir()
	writeFrontendListFixture(t, workDir, "author", "list.tsx", tsBanner()+"export function AuthorListPage() {}\n")
	writeFrontendListFixture(t, workDir, "legacy", "list.ts", strings.ReplaceAll(tsBanner(), "\n", "\r\n"))
	writeFrontendListFixture(t, workDir, "reports", "list.tsx", "export function ReportList() {}\n")
	writeFrontendListFixture(t, workDir, "samples", "list.tsx", "export const message = \""+GeneratedBanner+"\";\n")

	book, err := parseResourceName("Book")
	if err != nil {
		t.Fatal(err)
	}
	got := string(renderResourcesTS(collectFrontendResources(workDir, book)))
	for _, pkg := range []string{"author", "book", "legacy"} {
		if !strings.Contains(got, `from "./`+pkg+`/list"`) || !strings.Contains(got, `from "./`+pkg+`/form"`) {
			t.Errorf("registry missing generated page for %q", pkg)
		}
	}
	for _, pkg := range []string{"reports", "samples"} {
		if strings.Contains(got, `from "./`+pkg+`/`) || strings.Contains(got, `slug: "`+pkg+`"`) ||
			strings.Contains(got, `path: "`+pkg) {
			t.Errorf("registry includes hand-written page for %q", pkg)
		}
	}
}

func TestFrontendPathConflictRequiresGeneratedListHeader(t *testing.T) {
	workDir := t.TempDir()
	report, err := parseResourceName("Report")
	if err != nil {
		t.Fatal(err)
	}
	const handwritten = "export function ReportList() {}\n"
	writeFrontendListFixture(t, workDir, "reports", "list.tsx", handwritten)
	if err := checkHTTPPathConflict(workDir, report); err != nil {
		t.Errorf("hand-written page incorrectly rejected Report: %v", err)
	}
	path := filepath.Join(workDir, "frontend", "src", "reports", "list.tsx")
	if got := readFile(t, path); got != handwritten {
		t.Fatalf("hand-written page changed: %q", got)
	}
	writeFrontendListFixture(t, workDir, "reports", "list.tsx", tsBanner()+handwritten)
	if err := checkHTTPPathConflict(workDir, report); err == nil || !strings.Contains(err.Error(), `"/reports"`) {
		t.Fatalf("path conflict for a generated page = %v, want /reports collision", err)
	}
}

// The registry and the pages must agree on every component name and path,
// whichever resource make resource is run for (#473).
func TestFrontendRegistryImportsWhatPagesExport(t *testing.T) {
	inputs := []string{"APIKey", "OrderId", "HTTPLog", "UrlId", "IdX", "order_line", "Book"}
	for _, ui := range []string{"minimal", "mui"} {
		for _, current := range inputs {
			t.Run(ui+"/"+current, func(t *testing.T) {
				workDir := t.TempDir()
				var currentName ResourceName
				want := map[string]ResourceName{}
				for _, input := range inputs {
					name, err := parseResourceName(input)
					if err != nil {
						t.Fatal(err)
					}
					want[name.Package] = name
					if input == current {
						// Its pages are not on disk yet.
						currentName = name
						continue
					}
					page := renderListTSX(newRenderContext("example.com/demo", name, nil, defaultAPIPrefix, ui, false, false))
					if !strings.Contains(page, "export function "+name.TypeName+"ListPage(") {
						t.Fatalf("%s list page does not export %sListPage", input, name.TypeName)
					}
					writeFrontendListFixture(t, workDir, name.Package, "list.tsx", page)
				}

				resources := collectFrontendResources(workDir, currentName)
				if len(resources) != len(want) {
					t.Fatalf("registry has %d resources, want %d", len(resources), len(want))
				}
				got := string(renderResourcesTS(resources))
				for pkg, name := range want {
					for _, line := range []string{
						`import { ` + name.TypeName + `ListPage } from "./` + pkg + `/list";`,
						`import { ` + name.TypeName + `FormPage } from "./` + pkg + `/form";`,
						`title: "` + name.TypeName + `",`,
						`{ path: "` + name.Kebab + `", element: <` + name.TypeName + `ListPage /> },`,
						`{ path: "` + name.Kebab + `/new", element: <` + name.TypeName + `FormPage /> },`,
					} {
						if !strings.Contains(got, line) {
							t.Errorf("registry missing %s", line)
						}
					}
				}
			})
		}
	}
}

func TestListPageTypeName(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
	}{
		{"generated", "export function APIKeyListPage() {\n", "APIKey"},
		{"crlf", "\r\nexport function APIKeyListPage() {\r\n", "APIKey"},
		{"after a helper", "export function cellValue(v: unknown) {\n}\nexport function OrderIdListPage() {\n", "OrderId"},
		{"form component", "export function APIKeyFormPage() {\n", ""},
		{"no type name", "export function ListPage() {\n", ""},
		{"not a component", "export function apiKeyListPage() {\n", ""},
		{"not exported", "function APIKeyListPage() {\n", ""},
		{"mentioned in a comment", " * export function APIKeyListPage() {\n", ""},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "list.tsx")
			if err := os.WriteFile(path, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			got, ok := listPageTypeName(path)
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("listPageTypeName() = %q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}

// A resource is found by its package too: an API-only one has no page (#725).
func TestPathConflictWithoutPages(t *testing.T) {
	workDir := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(workDir, "internal", path)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("bus/"+ResourceMarkerFile, "")
	write("box/routes.go", "package box\n")
	write("crate/crate.go", "package crate\n") // the app's own, no resource
	write("product/routes.go", "package product\n\nconst path = \"/products\"\n")
	write("web/routes.go", "package web\n") // reserved, and serves another path
	for input, usedBy := range map[string]string{
		"Buse": "bus", "Boxe": "box", "Products": "product",
		"Bus": "", "Crates": "", "Webs": "",
	} {
		name, err := parseResourceName(input)
		if err != nil {
			t.Fatal(err)
		}
		err = checkHTTPPathConflict(workDir, name)
		if usedBy == "" && err != nil {
			t.Errorf("%s (%s) = %v, want no conflict", input, name.HTTPPath, err)
		}
		if usedBy != "" && (err == nil || !strings.Contains(err.Error(), `already used by "`+usedBy+`"`)) {
			t.Errorf("%s (%s) = %v, want a conflict with %s", input, name.HTTPPath, err, usedBy)
		}
	}
}

// The path check compares the path a resource on disk really has: url_ids and
// url_id both serve /url-ids.
func TestPathConflictUsesTheDirectoryName(t *testing.T) {
	workDir := t.TempDir()
	writeFrontendListFixture(t, workDir, "url_id", "list.tsx", tsBanner()+"export function UrlIdListPage() {\n")
	for input, conflict := range map[string]bool{"UrlIds": true, "UrlId": false, "Urlid": false} {
		name, err := parseResourceName(input)
		if err != nil {
			t.Fatal(err)
		}
		err = checkHTTPPathConflict(workDir, name)
		if (err != nil) != conflict {
			t.Errorf("checkHTTPPathConflict(%s) = %v, want conflict %v", input, err, conflict)
		}
	}
}
