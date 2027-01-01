package resourcegen

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/scaffold"
)

func newJoinTableApp(t *testing.T) (appDir string, make func(name string, fields ...string) error) {
	t.Helper()
	workDir := t.TempDir()
	if err := scaffold.Generate(context.Background(), scaffold.Options{
		Name: "demo", Database: "sqlite", WorkDir: workDir, Stdout: ioDiscard{},
	}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	previousLook := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("atlas missing") }
	t.Cleanup(func() { lookPath = previousLook })
	appDir = filepath.Join(workDir, "demo")
	return appDir, func(name string, fields ...string) error {
		return Generate(context.Background(), Options{
			WorkDir: appDir, Name: name, Fields: fields, Stdout: ioDiscard{}, skipAtlas: true,
		})
	}
}

func mustMake(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("make resource: %v", err)
	}
}

// refused holds a make resource to an error naming want, and to writing
// nothing: neither the package dir nor the app's model registry.
func refused(t *testing.T, appDir, pkg string, run func() error, want ...string) {
	t.Helper()
	registry := filepath.Join(appDir, "internal", "platform", "database.go")
	before := readFile(t, registry)
	err := run()
	if err == nil {
		t.Fatalf("make resource error = nil, want one naming %q", want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error = %q, want it to name %q", err, w)
		}
	}
	if _, statErr := os.Stat(filepath.Join(appDir, "internal", pkg)); !os.IsNotExist(statErr) {
		t.Errorf("internal/%s was written", pkg)
	}
	if readFile(t, registry) != before {
		t.Error("the model registry changed")
	}
}

func TestResourceNamedLikeAJoinTableIsRefused(t *testing.T) {
	appDir, makeResource := newJoinTableApp(t)
	mustMake(t, makeResource("Tag", "name:string"))
	mustMake(t, makeResource("Car", "name:string", "tags:many_to_many:Tag"))
	refused(t, appDir, "cartag", func() error { return makeResource("CarTag", "note:string") },
		`"CarTag"`, `"car_tags"`, "Car.Tags")

	// Car's own join table is not a conflict when it is made again, and a
	// resource with other tables is made.
	mustMake(t, makeResource("Car", "name:string", "tags:many_to_many:Tag"))
	mustMake(t, makeResource("Truck", "name:string", "tags:many_to_many:Tag"))
}

func TestJoinTableNamedLikeAResourceIsRefused(t *testing.T) {
	appDir, makeResource := newJoinTableApp(t)
	mustMake(t, makeResource("Tag", "name:string"))
	mustMake(t, makeResource("CarTag", "note:string"))
	refused(t, appDir, "car", func() error { return makeResource("Car", "name:string", "tags:many_to_many:Tag") },
		`"tags"`, `"car_tags"`, "CarTag")
	mustMake(t, makeResource("Car", "name:string", "labels:many_to_many:Tag"))
}

func TestJoinTablesReadFromEditedModels(t *testing.T) {
	appDir, makeResource := newJoinTableApp(t)
	mustMake(t, makeResource("Tag", "name:string"))
	mustMake(t, makeResource("Car", "name:string"))
	edit := func(pkg, source string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(appDir, "internal", pkg, "extra.go"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	model := filepath.Join(appDir, "internal", "car", "car.go")
	source := readFile(t, model)
	embedded := strings.Replace(source, "type Car struct {", "type Car struct {\n\tLabels", 1)
	if embedded == source {
		t.Fatalf("no Car struct in:\n%s", source)
	}
	if err := os.WriteFile(model, []byte(embedded), 0o600); err != nil {
		t.Fatal(err)
	}
	// The join table comes from an embedded struct, the own table from
	// TableName.
	edit("car", "package car\n\ntype Labels struct {\n\tMarks []string `gorm:\"many2many:car_marks\"`\n}\n")
	edit("tag", "package tag\n\nfunc (*Tag) TableName() string { return \"van_doors\" }\n")
	refused(t, appDir, "carmark", func() error { return makeResource("CarMark", "note:string") }, "car_marks", "Car.Marks")
	refused(t, appDir, "van", func() error { return makeResource("Van", "doors:many_to_many:Car") }, "van_doors", "Tag")

	// A table only the running program knows is no conflict.
	edit("tag", "package tag\n\nvar table = \"x\"\n\nfunc (Tag) TableName() string { return table }\n")
	mustMake(t, makeResource("Van", "doors:many_to_many:Car"))
}

func TestTwoFieldsWithOneJoinTableAreRefused(t *testing.T) {
	appDir, makeResource := newJoinTableApp(t)
	mustMake(t, makeResource("Tag", "name:string"))
	mustMake(t, makeResource("Car", "name:string"))
	model := filepath.Join(appDir, "internal", "car", "car.go")
	source := readFile(t, model)
	if err := os.WriteFile(model, []byte(strings.Replace(source, "type Car struct {",
		"type Car struct {\n\tAxles []string `gorm:\"many2many:truck_axles;\"`", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, appDir, "truck", func() error { return makeResource("Truck", "axles:many_to_many:Tag") }, "truck_axles", "Car.Axles")
}
