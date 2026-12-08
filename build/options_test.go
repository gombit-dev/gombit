package build

import (
	"testing"
)

func TestNormalizeDefaultsToTheStem(t *testing.T) {
	opts := Options{WorkDir: t.TempDir()}
	if err := opts.normalize(); err != nil {
		t.Fatalf("normalize() error = %v", err)
	}
	if opts.Out != "bin/server" {
		t.Fatalf("default Out = %q, want bin/server", opts.Out)
	}
	if !opts.outDefaulted {
		t.Fatal("normalize() did not mark the default as defaulted")
	}
}

func TestNormalizeLeavesExplicitOutAlone(t *testing.T) {
	for _, out := range []string{"bin/", "dist", "dist/app-v1.2", "bin/server.EXE", "out/app"} {
		opts := Options{WorkDir: t.TempDir(), Out: out}
		if err := opts.normalize(); err != nil {
			t.Fatalf("normalize(%q) error = %v", out, err)
		}
		if opts.Out != out {
			t.Fatalf("explicit Out = %q, want %q untouched", opts.Out, out)
		}
		if opts.outDefaulted {
			t.Fatalf("explicit Out %q marked as defaulted", out)
		}
	}
}

func TestWithGOEXE(t *testing.T) {
	cases := []struct{ in, goexe, want string }{
		{"bin/server", "", "bin/server"},
		{"bin/server", ".exe", "bin/server.exe"},
	}
	for _, tc := range cases {
		if got := withGOEXE(tc.in, tc.goexe); got != tc.want {
			t.Fatalf("withGOEXE(%q, %q) = %q, want %q", tc.in, tc.goexe, got, tc.want)
		}
	}
}
