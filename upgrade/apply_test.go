package upgrade_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"

	"github.com/gombit-dev/gombit/upgrade"
)

// goProxy writes a GOPROXY directory serving github.com/gombit-dev/gombit
// at versions, each a module with one package (fw), and returns its file
// URL.
func goProxy(t *testing.T, versions ...string) string {
	t.Helper()
	var modules []proxyModule
	for _, v := range versions {
		modules = append(modules, proxyModule{path: upgrade.FrameworkModulePath, version: v, files: map[string]string{
			"go.mod":   "module " + upgrade.FrameworkModulePath + "\n\ngo 1.21\n",
			"fw/fw.go": "package fw\n\n// Version is " + v + ".\nconst Version = \"" + v + "\"\n",
		}})
	}
	return moduleProxy(t, modules...)
}

// proxyModule is one version of a module a test proxy serves: its files,
// go.mod included, by slash path.
type proxyModule struct {
	path, version string
	files         map[string]string
}

// moduleProxy writes a GOPROXY directory serving modules, and returns its
// file URL.
func moduleProxy(t *testing.T, modules ...proxyModule) string {
	t.Helper()
	root := t.TempDir()
	lists := map[string][]string{}
	for _, m := range modules {
		at := filepath.Join(root, filepath.FromSlash(m.path), "@v")
		if err := os.MkdirAll(at, 0o750); err != nil {
			t.Fatal(err)
		}
		src := t.TempDir()
		for name, content := range m.files {
			file := filepath.Join(src, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var z bytes.Buffer
		if err := zip.CreateFromDir(&z, module.Version{Path: m.path, Version: m.version}, src); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{
			m.version + ".info": []byte(`{"Version":"` + m.version + `","Time":"2026-10-01T00:00:00Z"}`),
			m.version + ".mod":  []byte(m.files["go.mod"]),
			m.version + ".zip":  z.Bytes(),
		} {
			if err := os.WriteFile(filepath.Join(at, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		lists[at] = append(lists[at], m.version)
	}
	for at, versions := range lists {
		if err := os.WriteFile(filepath.Join(at, "list"), []byte(strings.Join(versions, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A file URL's path starts with a slash, also before a Windows drive
	// (file:///C:/...).
	path := filepath.ToSlash(root)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return "file://" + path
}

// offlineGo points the go command at proxy only, with a module cache of
// the test's own and no checksum database, so it never reaches the network.
func offlineGo(t *testing.T, proxy string) {
	t.Helper()
	t.Setenv("GOPROXY", proxy)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GONOSUMDB", "")
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GOFLAGS", "-mod=mod -modcacherw")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOWORK", "off")
}

const appMain = "package main\n\nimport \"github.com/gombit-dev/gombit/fw\"\n\nfunc main() { println(fw.Version) }\n"

// goApp writes an app requiring the framework at version, tidied (go.sum
// written) with the go command against the test proxy.
func goApp(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	goMod := "module example.com/demo\n\ngo 1.21\n\nrequire github.com/gombit-dev/gombit " + version + "\n"
	for name, content := range map[string]string{"go.mod": goMod, "main.go": appMain} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "mod", "tidy")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}
	return dir
}

const goFixture = `format: 1
releases:
  - version: v0.7.0
  - version: v0.7.1
    changes:
      - {id: c1, kind: manual, area: config, summary: Rename a setting., details: Rename it.}
  - version: v0.7.2
`

// TestApplyDependenciesWithTheGoCommand: the go command itself upgrades
// the requirement and go.sum, the result builds the target, and a version
// the module source does not have fails with Go's own message and leaves
// go.mod and go.sum as they were.
func TestApplyDependenciesWithTheGoCommand(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	offlineGo(t, goProxy(t, "v0.7.0", "v0.7.1"))
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	dir := goApp(t, "v0.7.0")

	a, err := upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := upgrade.Detect(dir); err != nil || b.Framework.Version != "v0.7.1" || b.Framework.Required != "v0.7.1" {
		t.Fatalf("after the upgrade: %+v, %v", b.Framework, err)
	}
	// go get records the target's sums and keeps the old ones (go mod tidy
	// would prune them); either way the change is reported.
	if strings.Join(a.GoMod.Added, "|") != "require github.com/gombit-dev/gombit v0.7.1" || len(a.GoSum.Added) != 2 {
		t.Fatalf("GoMod = %+v, GoSum = %+v", a.GoMod, a.GoSum)
	}
	build := exec.Command("go", "build", "./...")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the upgraded app does not build: %v\n%s", err, out)
	}

	// v0.7.2 is in the manifest, but no module source has it.
	goMod, _ := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304 -- under t.TempDir()
	goSum, _ := os.ReadFile(filepath.Join(dir, "go.sum")) // #nosec G304 -- as above
	_, err = upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.2")
	var goErr *upgrade.GoCommandError
	if !errors.As(err, &goErr) || !strings.Contains(err.Error(), "go get -modfile=go.mod github.com/gombit-dev/gombit@v0.7.2") ||
		!strings.Contains(goErr.Output, "v0.7.2") || !strings.Contains(err.Error(), "(go.mod and go.sum are restored)") {
		t.Fatalf("upgrade to a version no source has = %v; want the go command's own failure, restored", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "go.mod")); !bytes.Equal(after, goMod) { // #nosec G304 -- as above
		t.Fatal("a failed upgrade changed go.mod")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "go.sum")); !bytes.Equal(after, goSum) { // #nosec G304 -- as above
		t.Fatal("a failed upgrade changed go.sum")
	}
	t.Logf("go's own failure, as reported:\n%v", err)
}

// frameworkAt is the framework at version: package fw, and package old when
// it has that one. With dep, fw imports a module the framework requires, and
// fw's test-only sibling fwtest imports another.
func frameworkAt(version string, old, dep bool) proxyModule {
	goMod := "module " + upgrade.FrameworkModulePath + "\n\ngo 1.21\n"
	files := map[string]string{
		"fw/fw.go":         "package fw\n\nconst Version = \"" + version + "\"\n",
		"fwtest/fwtest.go": "package fwtest\n",
	}
	if old {
		files["old/old.go"] = "package old\n"
	}
	if dep {
		goMod += "\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/testdep v1.0.0\n)\n"
		files["fw/fw.go"] += "\nvar _ = dep.X\n"
		files["fw/fw.go"] = strings.Replace(files["fw/fw.go"], "package fw\n", "package fw\n\nimport \"example.com/dep\"\n", 1)
		files["fwtest/fwtest.go"] += "\nimport _ \"example.com/testdep\"\n"
	}
	files["go.mod"] = goMod
	return proxyModule{path: upgrade.FrameworkModulePath, version: version, files: files}
}

func depModule(name string) proxyModule {
	return proxyModule{path: "example.com/" + name, version: "v1.0.0", files: map[string]string{
		"go.mod": "module example.com/" + name + "\n\ngo 1.21\n", name + ".go": "package " + name + "\n\nconst X = 1\n",
	}}
}

// TestApplyDependenciesLeavesAnAppThatBuilds: when a framework package the
// app imports needs a new module with the target, the upgrade records it, so
// the app builds right away, and so do its tests with what only they import.
func TestApplyDependenciesLeavesAnAppThatBuilds(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	offlineGo(t, moduleProxy(t, frameworkAt("v0.7.0", false, false), frameworkAt("v0.7.1", false, true), depModule("dep"), depModule("testdep")))
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	dir := goApp(t, "v0.7.0")
	appTest := "package main\n\nimport _ \"github.com/gombit-dev/gombit/fwtest\"\n"
	if err := os.WriteFile(filepath.Join(dir, "main_test.go"), []byte(appTest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"build", "-mod=readonly", "./..."}, {"vet", "-mod=readonly", "./..."}} {
		cmd := exec.Command("go", args...) // #nosec G204 -- fixed arguments
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go %s after the upgrade: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

// TestApplyDependenciesWhenTheTargetRemovedAPackage: an app importing a
// package the target does not have is upgraded, not refused, since its code
// can only change after that, and the package is named; the app is not moved
// to a newer release that has the package.
func TestApplyDependenciesWhenTheTargetRemovedAPackage(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	newerGo := frameworkAt("v0.7.2", false, false)
	newerGo.files["go.mod"] = "module " + upgrade.FrameworkModulePath + "\n\ngo 1.999.0\n"
	for name, newer := range map[string][]proxyModule{
		"no newer release":             nil,
		"a newer release has it":       {frameworkAt("v0.7.2", true, false)},
		"a newer release needs new Go": {newerGo},
	} {
		t.Run(name, func(t *testing.T) {
			offlineGo(t, moduleProxy(t, append(newer, frameworkAt("v0.7.0", true, false), frameworkAt("v0.7.1", false, false))...))
			dir := goApp(t, "v0.7.0")
			if err := os.WriteFile(filepath.Join(dir, "old.go"), []byte("package main\n\nimport _ \"github.com/gombit-dev/gombit/old\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			a, err := upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1")
			if err != nil {
				t.Fatal(err)
			}
			if b, err := upgrade.Detect(dir); err != nil || b.Framework.Version != "v0.7.1" {
				t.Fatalf("after the upgrade: %+v, %v; want v0.7.1", b.Framework, err)
			}
			if len(a.FollowUp) != 1 || !strings.Contains(a.FollowUp[0], "with v0.7.1 no module it requires has github.com/gombit-dev/gombit/old;") {
				t.Fatalf("FollowUp = %q; want the removed package named", a.FollowUp)
			}
		})
	}
}

// TestApplyDependenciesRestoresWhenAModuleCannotBeFetched: a module the
// target needs and no source has is a failure like any other, restored.
func TestApplyDependenciesRestoresWhenAModuleCannotBeFetched(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	proxy := moduleProxy(t, frameworkAt("v0.7.0", false, false), frameworkAt("v0.7.1", false, true), depModule("dep"), depModule("testdep"))
	offlineGo(t, proxy)
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	dir := goApp(t, "v0.7.0")
	goMod, _ := os.ReadFile(filepath.Join(dir, "go.mod")) // #nosec G304 -- under t.TempDir()
	root := strings.TrimPrefix(proxy, "file://")
	if filepath.VolumeName(strings.TrimPrefix(root, "/")) != "" {
		root = strings.TrimPrefix(root, "/")
	}
	if err := os.Remove(filepath.Join(filepath.FromSlash(root), "example.com", "dep", "@v", "v1.0.0.zip")); err != nil {
		t.Fatal(err)
	}
	_, err = upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1")
	var goErr *upgrade.GoCommandError
	if !errors.As(err, &goErr) || !strings.Contains(goErr.Output, "example.com/dep") || !strings.Contains(err.Error(), "(go.mod and go.sum are restored)") {
		t.Fatalf("upgrade without a module = %v; want go's failure, restored", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "go.mod")); !bytes.Equal(after, goMod) { // #nosec G304 -- as above
		t.Fatalf("a failed upgrade changed go.mod:\n%s", after)
	}
}

// TestApplyDependenciesEditsReplacesWithTheGoCommand: the replace edits
// the plan makes are the go command's own (go mod edit): a dormant replace
// of the target version is dropped, and a self-replace of every version
// moves to the target, so the upgraded build is the target release.
func TestApplyDependenciesEditsReplacesWithTheGoCommand(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	offlineGo(t, goProxy(t, "v0.7.0", "v0.7.1"))
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		replace, wantGoMod, notGoMod string
	}{
		"a dormant replace of the target is dropped": {
			"replace github.com/gombit-dev/gombit v0.7.1 => ../next\n", "", "../next",
		},
		"a self-replace of every version moves": {
			"replace github.com/gombit-dev/gombit => github.com/gombit-dev/gombit v0.7.0\n",
			"replace github.com/gombit-dev/gombit => github.com/gombit-dev/gombit v0.7.1", "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := goApp(t, "v0.7.0")
			goMod := filepath.Join(dir, "go.mod")
			data, err := os.ReadFile(goMod) // #nosec G304 -- under t.TempDir()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(goMod, append(data, tc.replace...), 0o600); err != nil { // #nosec G703 -- under t.TempDir()
				t.Fatal(err)
			}
			if _, err := upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1"); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(goMod) // #nosec G304 -- as above
			if tc.wantGoMod != "" && !strings.Contains(string(after), tc.wantGoMod) {
				t.Fatalf("go.mod lacks %q:\n%s", tc.wantGoMod, after)
			}
			if tc.notGoMod != "" && strings.Contains(string(after), tc.notGoMod) {
				t.Fatalf("go.mod still has %q:\n%s", tc.notGoMod, after)
			}
			if b, err := upgrade.Detect(dir); err != nil || b.Framework.Version != "v0.7.1" {
				t.Fatalf("after the upgrade: %+v, %v", b.Framework, err)
			}
		})
	}
}

// TestApplyDependenciesVendoredApp: in a vendored app the upgrade says
// vendor/ must be refreshed, rather than leave a build that fails.
func TestApplyDependenciesVendoredApp(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	offlineGo(t, goProxy(t, "v0.7.0", "v0.7.1"))
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	dir := goApp(t, "v0.7.0")
	vendor := exec.Command("go", "mod", "vendor")
	vendor.Dir = dir
	if out, err := vendor.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v\n%s", err, out)
	}
	a, err := upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.FollowUp) != 1 || !strings.Contains(a.FollowUp[0], "go mod vendor") {
		t.Fatalf("FollowUp = %v; want the vendor refresh", a.FollowUp)
	}
	var out strings.Builder
	if err := a.Render(&out); err != nil || !strings.Contains(out.String(), "Next: vendor/ still holds the old modules") {
		t.Fatalf("Render = %q, %v", out.String(), err)
	}
}

// TestApplyDependenciesIgnoresAnInheritedModfile: with GOFLAGS naming an
// alternate -modfile, the go commands still edit the module's go.mod and
// go.sum (the ones snapshotted, verified and restored), and the alternate
// pair is left exactly as it was.
func TestApplyDependenciesIgnoresAnInheritedModfile(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	offlineGo(t, goProxy(t, "v0.7.0", "v0.7.1"))
	m, err := upgrade.ParseManifest([]byte(goFixture))
	if err != nil {
		t.Fatal(err)
	}
	dir := goApp(t, "v0.7.0")
	// Both files carry a dormant replace of the target, so the plan edits a
	// replace (go mod edit) as well as the require (go get).
	goMod := filepath.Join(dir, "go.mod")
	alternate := filepath.Join(dir, "alternate.mod")
	data, err := os.ReadFile(goMod) // #nosec G304 -- under t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, "replace github.com/gombit-dev/gombit v0.7.1 => ../next\n"...)
	for _, path := range []string{goMod, alternate} {
		if err := os.WriteFile(path, data, 0o600); err != nil { // #nosec G703 -- under t.TempDir()
			t.Fatal(err)
		}
	}
	altBefore, _ := os.ReadFile(alternate) // #nosec G304 -- as above
	t.Setenv("GOFLAGS", "-mod=mod -modcacherw -modfile=alternate.mod")

	if _, err := upgrade.ApplyDependencies(context.Background(), dir, m, "v0.7.1"); err != nil {
		t.Fatal(err)
	}
	if b, err := upgrade.Detect(dir); err != nil || b.Framework.Version != "v0.7.1" || b.Framework.Replace != nil {
		t.Fatalf("go.mod after the upgrade: %+v, %v; want v0.7.1 with the replace dropped", b.Framework, err)
	}
	if altAfter, _ := os.ReadFile(alternate); !bytes.Equal(altAfter, altBefore) { // #nosec G304 -- as above
		t.Fatalf("the upgrade changed alternate.mod:\n%s", altAfter)
	}
	if _, err := os.Stat(filepath.Join(dir, "alternate.sum")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the upgrade wrote alternate.sum (%v)", err)
	}
}
