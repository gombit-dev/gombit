package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestClientCheckURLFetchesLiveSpecInsteadOfSampleApp exercises the path a
// generated app uses: gombit is a separately compiled binary with no
// Go-level access to the app's huma.API, so `client check --url` must fetch
// the live /openapi.json and compare/write against that, never against the
// framework's own SampleApp.
func TestClientCheckURLFetchesLiveSpecInsteadOfSampleApp(t *testing.T) {
	const liveSpec = `{"openapi":"3.1.0","info":{"title":"generated-app-from-url-test","version":"0.0.0"},"paths":{}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(liveSpec))
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)

	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{
		"client", "check", "--write", "--url", srv.URL,
	})
	if err != nil {
		t.Fatalf("gombit client check --write --url: %v\nstderr: %s", err, stderr.String())
	}

	// #nosec G304 -- test-controlled path under t.TempDir()
	written, err := os.ReadFile(filepath.Join(dir, "openapi.json"))
	if err != nil {
		t.Fatalf("read written spec: %v", err)
	}
	if !strings.Contains(string(written), "generated-app-from-url-test") {
		t.Fatalf("written spec = %s, want content fetched from --url", written)
	}
}

// TestClientCheckURLRefusesAnotherDocument: a body that is not an OpenAPI
// document, such as a health endpoint's, is an error for the commands that take
// --url, and --write leaves the committed document as it is (#717).
func TestClientCheckURLRefusesAnotherDocument(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	const committed = `{"openapi":"3.1.0","info":{"title":"app","version":"1.0.0"},"paths":{}}`
	for _, command := range [][]string{{"client", "check"}, {"upgrade", "contract"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile("openapi.json", []byte(committed), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			err := ExecuteRoot(context.Background(), NewRoot(&stdout, &stderr), append(command, "--write", "--url", srv.URL))
			if err == nil || !strings.Contains(err.Error(), "missing openapi 3.1 version") {
				t.Errorf("error = %v; want the document refused", err)
			}
			if got, err := os.ReadFile("openapi.json"); err != nil || string(got) != committed {
				t.Errorf("openapi.json = %s, %v; want it as it was", got, err)
			}
		})
	}
}

func TestClientCheckDefaultsMatchGenerateNotExamplesClient(t *testing.T) {
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{"client", "check", "--help"})
	if err != nil {
		t.Fatalf("gombit client check --help: %v", err)
	}
	out := stdout.String() + stderr.String()
	if strings.Contains(out, `default "examples/client`) {
		t.Fatalf("client check --help still defaults to framework-repo-only examples/client paths:\n%s", out)
	}
	if !strings.Contains(out, `default "openapi.json"`) {
		t.Fatalf("client check --help missing openapi.json default:\n%s", out)
	}
	if !strings.Contains(out, `default "frontend/src/api/generated"`) {
		t.Fatalf("client check --help missing frontend/src/api/generated default:\n%s", out)
	}
	if !strings.Contains(out, "--url") {
		t.Fatalf("client check --help missing --url flag:\n%s", out)
	}
}

// TestClientCheckNeedsAURLInAnApp is issue #737: with no --url, the check
// compared an app with the framework's sample widget API, and --write replaced
// its document and client with that API's.
func TestClientCheckNeedsAURLInAnApp(t *testing.T) {
	app := t.TempDir()
	const spec = `{"openapi":"3.1.0","info":{"title":"the app","version":"0"},"paths":{}}`
	writeAppFile(t, app, "go.mod", "module example.com/shop\n\nrequire github.com/gombit-dev/gombit v0.11.0\n")
	writeAppFile(t, app, "openapi.json", spec)
	writeAppFile(t, app, "frontend/keep", "")
	bare := t.TempDir()

	for _, dir := range []string{app, filepath.Join(app, "frontend"), bare} {
		t.Chdir(dir)
		for _, args := range [][]string{
			{"client", "check"},
			{"client", "check", "--write"},
			{"client", "check", "--write", "--spec", "openapi.json", "--out", "client"},
		} {
			var stdout, stderr bytes.Buffer
			err := ExecuteRoot(context.Background(), NewRoot(&stdout, &stderr), args)
			if err == nil || !strings.Contains(err.Error(), "--url is required") {
				t.Errorf("gombit %s in %s = %v, want --url required", strings.Join(args, " "), dir, err)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(app, "openapi.json")) // #nosec G304 -- under t.TempDir()
	if err != nil || string(data) != spec {
		t.Errorf("openapi.json = %s, %v; want it untouched", data, err)
	}
	for _, path := range []string{filepath.Join(app, "frontend", "src"), filepath.Join(app, "client"), filepath.Join(bare, "openapi.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s was written (%v)", path, err)
		}
	}
}

// TestClientCheckOfTheSampleNamesItsPaths is issue #740: in the framework's
// repository the defaults of --spec and --out are not the sample client, and
// --write left an openapi.json and a frontend/ at its root.
func TestClientCheckOfTheSampleNamesItsPaths(t *testing.T) {
	repo := t.TempDir()
	writeAppFile(t, repo, "go.mod", "module github.com/gombit-dev/gombit\n")
	writeAppFile(t, repo, "client/doc.go", "package client\n")
	npx := echoNPX(t)
	run := func(args ...string) error {
		var stdout, stderr bytes.Buffer
		return ExecuteRoot(context.Background(), NewRoot(&stdout, &stderr), append([]string{"client", "check", "--npx", npx}, args...))
	}

	t.Chdir(filepath.Join(repo, "client")) // as go generate runs it
	for _, args := range [][]string{{"--write"}, {}, {"--write", "--spec", "s.json"}, {"--write", "--out", "o"}} {
		if err := run(args...); err == nil || !strings.Contains(err.Error(), "--spec examples/client/openapi.json --out examples/client/") {
			t.Errorf("client check %v = %v, want the sample's paths named", args, err)
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 1 {
		t.Errorf("the directory has %v, %v; want nothing written", entries, err)
	}
	if err := run("--write", "--spec", "s.json", "--out", "o"); err != nil {
		t.Fatalf("with both paths: %v", err)
	}
	if err := run("--spec", "s.json", "--out", "o"); err != nil {
		t.Fatalf("after --write: %v", err)
	}
}

// TestClientCheckDriftNamesTheWholeCommand: the command the drift error names
// has to be the one that fixes it. It was a bare --write (#737).
func TestClientCheckDriftNamesTheWholeCommand(t *testing.T) {
	npx := echoNPX(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"openapi":"3.1.0","info":{"title":"t","version":"0"},"paths":{"/api/v1/new":{}}}`))
	}))
	defer srv.Close()
	t.Chdir(t.TempDir())
	writeAppFile(t, ".", "my spec.json", `{"openapi":"3.1.0","info":{"title":"t","version":"0"},"paths":{}}`)
	withUser := strings.Replace(srv.URL, "http://", "http://ci:hunter2@", 1)

	var stdout, stderr bytes.Buffer
	err := ExecuteRoot(context.Background(), NewRoot(&stdout, &stderr), []string{
		"client", "check", "--npx", npx, "--url", withUser, "--spec", "my spec.json",
	})
	if err == nil {
		t.Fatal("no drift reported")
	}
	if !strings.Contains(err.Error(), "gombit client check --write --url ") || !strings.Contains(err.Error(), `--spec "my spec.json"`) ||
		!strings.Contains(err.Error(), "--npx "+npx) || strings.Contains(err.Error(), "--out") {
		t.Errorf("error = %v, want the flags given and no other", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error shows the password: %v", err)
	}
}
