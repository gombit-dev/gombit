package build

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestDefaultOutPathRespectsGOOS(t *testing.T) {
	t.Setenv("GOOS", "linux")
	if got := DefaultOutPath(); got != "bin/server" {
		t.Fatalf("DefaultOutPath() with GOOS=linux = %q, want bin/server", got)
	}

	t.Setenv("GOOS", "windows")
	if got := DefaultOutPath(); got != "bin/server.exe" {
		t.Fatalf("DefaultOutPath() with GOOS=windows = %q, want bin/server.exe", got)
	}
}

func TestWithWindowsExeAppendsOnlyWhenNeeded(t *testing.T) {
	t.Setenv("GOOS", "windows")
	cases := []struct {
		in, want string
	}{
		{"bin/server", "bin/server.exe"},
		{"bin/server.exe", "bin/server.exe"},
		{"bin/myapp", "bin/myapp.exe"},
		{filepath.FromSlash("out/app"), filepath.FromSlash("out/app") + ".exe"},
	}
	for _, tc := range cases {
		if got := withWindowsExe(tc.in); got != tc.want {
			t.Fatalf("withWindowsExe(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	t.Setenv("GOOS", "darwin")
	if got := withWindowsExe("bin/server"); got != "bin/server" {
		t.Fatalf("withWindowsExe on darwin = %q, want bin/server", got)
	}
}

func TestNormalizeAppliesWindowsExeToDefaultAndCustomOut(t *testing.T) {
	t.Setenv("GOOS", "windows")

	empty := Options{WorkDir: t.TempDir()}
	if err := empty.normalize(); err != nil {
		t.Fatalf("normalize() error = %v", err)
	}
	if empty.Out != "bin/server.exe" {
		t.Fatalf("default Out = %q, want bin/server.exe", empty.Out)
	}

	custom := Options{WorkDir: t.TempDir(), Out: "dist/app"}
	if err := custom.normalize(); err != nil {
		t.Fatalf("normalize() error = %v", err)
	}
	if custom.Out != "dist/app.exe" {
		t.Fatalf("custom Out = %q, want dist/app.exe", custom.Out)
	}

	already := Options{WorkDir: t.TempDir(), Out: "bin/server.exe"}
	if err := already.normalize(); err != nil {
		t.Fatalf("normalize() error = %v", err)
	}
	if already.Out != "bin/server.exe" {
		t.Fatalf("already-exe Out = %q, want bin/server.exe", already.Out)
	}
}

func TestNormalizeLeavesOutUnchangedOnHostGOOS(t *testing.T) {
	t.Setenv("GOOS", "")
	if runtime.GOOS == "windows" {
		t.Skip("host is windows; covered by GOOS=windows cases")
	}
	opts := Options{WorkDir: t.TempDir()}
	if err := opts.normalize(); err != nil {
		t.Fatalf("normalize() error = %v", err)
	}
	if opts.Out != DefaultOut {
		t.Fatalf("Out = %q, want %q", opts.Out, DefaultOut)
	}
}
