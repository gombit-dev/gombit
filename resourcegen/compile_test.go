package resourcegen

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
)

// buildGenerated renders res and compiles the files beside model, the source
// of the package's model file, against this module. The files exist only in an
// overlay, so nothing is written to the source tree.
func buildGenerated(t *testing.T, res modelResource, model string) (dto, handler string) {
	t.Helper()
	dto = string(mustFormatGo(renderModelDTOs(res)))
	handler, err := renderModelHandler(res)
	if err != nil {
		t.Fatalf("renderModelHandler: %v", err)
	}
	handler = string(mustFormatGo(handler))
	if testing.Short() {
		return dto, handler
	}

	root, tmp := resourcegenModuleRoot(t), t.TempDir()
	replace := map[string]string{}
	for name, src := range map[string]string{
		"model.go":       model,
		"dto.gen.go":     dto,
		"handler.gen.go": handler,
		"hooks.go":       string(mustFormatGo(renderModelHooks(res))),
	} {
		writeFile(t, filepath.Join(tmp, name), src)
		replace[filepath.Join(root, "resourcegen", "_generated", res.Package, name)] = filepath.Join(tmp, name)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tmp, "overlay.json"), string(overlay))
	build := exec.Command("go", "build", "-mod=readonly", "-overlay", filepath.Join(tmp, "overlay.json"), "./resourcegen/_generated/"+res.Package) // #nosec G204 -- the test's own package name
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the generated files do not build: %v\n%s\n--- dto.gen.go ---\n%s\n--- handler.gen.go ---\n%s", err, out, dto, handler)
	}
	return dto, handler
}
