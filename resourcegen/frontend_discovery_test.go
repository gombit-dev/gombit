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
