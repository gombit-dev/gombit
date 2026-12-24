package build

import "testing"

// A fresh scaffold has no lockfile, and pnpm on PATH does not make it a pnpm
// app (#509).
func TestDetectPackageManagerPrefersNpmWithoutLockfile(t *testing.T) {
	t.Parallel()
	name, path, err := detectPackageManager(t.TempDir(), func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})
	if err != nil {
		t.Fatalf("detectPackageManager() error = %v", err)
	}
	if name != "npm" || path != "/usr/bin/npm" {
		t.Fatalf("manager = %q at %q, want npm at /usr/bin/npm", name, path)
	}
}
