package resourcegen

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/migrations"
)

const fixtureMain = `package main

import (
	"context"
	"log"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/framework"

	"github.com/example/demo/internal/platform"
	"github.com/example/demo/internal/product"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	app, err := framework.New(framework.WithConfig(cfg))
	if err != nil {
		log.Fatal(err)
	}
	product.Register(app)
	if err := framework.Run(app); err != nil {
		log.Fatal(err)
	}
}
`

const fixturePlatform = `package platform

import (
	"github.com/gombit-dev/gombit/database"

	"github.com/example/demo/internal/product"
)

func AutoMigrate(db *database.DB) error {
	return db.AutoMigrate(&product.Product{})
}
`

const fixtureMainIfRunOnly = `package main

import (
	"log"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/framework"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	app, err := framework.New(framework.WithConfig(cfg))
	if err != nil {
		log.Fatal(err)
	}
	if err := framework.Run(app); err != nil {
		log.Fatal(err)
	}
}
`

const fixtureMainNestedIfRun = `package main

import (
	"log"

	"github.com/gombit-dev/gombit/framework"
)

func main() {
	app, err := framework.New()
	if err != nil {
		log.Fatal(err)
	}
	if app != nil {
		if err := framework.Run(app); err != nil {
			log.Fatal(err)
		}
	}
}
`

func TestAddImportAndRegisterIdempotent(t *testing.T) {
	t.Parallel()

	once, err := AddImportAndRegister([]byte(fixtureMain), "github.com/example/demo/internal/book", "book")
	if err != nil {
		t.Fatalf("AddImportAndRegister() error = %v", err)
	}
	count, err := CountRegisterCalls(once, "book")
	if err != nil {
		t.Fatalf("CountRegisterCalls: %v", err)
	}
	if count != 1 {
		t.Fatalf("book.Register count = %d, want 1\n%s", count, once)
	}
	if !strings.Contains(string(once), "github.com/example/demo/internal/book") {
		t.Fatalf("missing import:\n%s", once)
	}
	if countMust(t, once, "product") != 1 {
		t.Fatalf("product.Register was disturbed:\n%s", once)
	}

	twice, err := AddImportAndRegister(once, "github.com/example/demo/internal/book", "book")
	if err != nil {
		t.Fatalf("second AddImportAndRegister() error = %v", err)
	}
	count, err = CountRegisterCalls(twice, "book")
	if err != nil {
		t.Fatalf("CountRegisterCalls second: %v", err)
	}
	if count != 1 {
		t.Fatalf("second run duplicated Register: count = %d\n%s", count, twice)
	}
}

func TestAddImportAndRegisterBeforeIfInitRun(t *testing.T) {
	t.Parallel()

	once, err := AddImportAndRegister([]byte(fixtureMainIfRunOnly), "github.com/example/demo/internal/book", "book")
	if err != nil {
		t.Fatalf("AddImportAndRegister() error = %v", err)
	}
	if countMust(t, once, "book") != 1 {
		t.Fatalf("book.Register count = %d, want 1\n%s", countMust(t, once, "book"), once)
	}
	src := string(once)
	if !strings.Contains(src, "github.com/example/demo/internal/book") {
		t.Fatalf("missing import:\n%s", src)
	}
	registerIdx := strings.Index(src, "book.Register(app)")
	runIdx := strings.Index(src, "framework.Run(app)")
	if registerIdx < 0 || runIdx < 0 || registerIdx > runIdx {
		t.Fatalf("Register should appear before framework.Run:\n%s", src)
	}

	twice, err := AddImportAndRegister(once, "github.com/example/demo/internal/book", "book")
	if err != nil {
		t.Fatalf("second AddImportAndRegister() error = %v", err)
	}
	if countMust(t, twice, "book") != 1 {
		t.Fatalf("second run duplicated Register: count = %d\n%s", countMust(t, twice, "book"), twice)
	}
}

func TestAddImportAndRegisterNestedIfInitRun(t *testing.T) {
	t.Parallel()

	got, err := AddImportAndRegister([]byte(fixtureMainNestedIfRun), "github.com/example/demo/internal/book", "book")
	if err != nil {
		t.Fatalf("AddImportAndRegister() error = %v", err)
	}
	if countMust(t, got, "book") != 1 {
		t.Fatalf("book.Register count = %d, want 1\n%s", countMust(t, got, "book"), got)
	}
	src := string(got)
	registerIdx := strings.Index(src, "book.Register(app)")
	runIdx := strings.Index(src, "framework.Run(app)")
	if registerIdx < 0 || runIdx < 0 || registerIdx > runIdx {
		t.Fatalf("Register should appear before nested framework.Run:\n%s", src)
	}
}

func TestCollectAutoMigrateModelsIncludesExistingAndNew(t *testing.T) {
	t.Parallel()

	onlyProduct, err := CollectAutoMigrateModels([]byte(fixturePlatform))
	if err != nil {
		t.Fatalf("CollectAutoMigrateModels() error = %v", err)
	}
	if !hasCollectedModel(onlyProduct, "github.com/example/demo/internal/product", "Product") {
		t.Fatalf("models = %#v, want product.Product", onlyProduct)
	}
	if hasCollectedModel(onlyProduct, "github.com/example/demo/internal/book", "Book") {
		t.Fatalf("models = %#v, did not want book.Book before AddAutoMigrateModel", onlyProduct)
	}

	updated, err := AddAutoMigrateModel([]byte(fixturePlatform), "github.com/example/demo/internal/book", "book", "Book")
	if err != nil {
		t.Fatalf("AddAutoMigrateModel() error = %v", err)
	}
	got, err := CollectAutoMigrateModels(updated)
	if err != nil {
		t.Fatalf("CollectAutoMigrateModels(updated) error = %v", err)
	}
	if !hasCollectedModel(got, "github.com/example/demo/internal/product", "Product") {
		t.Fatalf("models = %#v, want product.Product", got)
	}
	if !hasCollectedModel(got, "github.com/example/demo/internal/book", "Book") {
		t.Fatalf("models = %#v, want book.Book", got)
	}
	if len(got) != 2 {
		t.Fatalf("models = %#v, want exactly product + book", got)
	}
}

func TestCollectAutoMigrateModelsNamedImport(t *testing.T) {
	t.Parallel()

	src := []byte(`package platform

import (
	"github.com/gombit-dev/gombit/database"

	productmodel "github.com/example/demo/internal/product"
	"github.com/example/demo/internal/book"
)

func AutoMigrate(db *database.DB) error {
	return db.AutoMigrate(&productmodel.Product{}, &book.Book{})
}
`)
	got, err := CollectAutoMigrateModels(src)
	if err != nil {
		t.Fatalf("CollectAutoMigrateModels() error = %v", err)
	}
	if !hasCollectedModel(got, "github.com/example/demo/internal/product", "Product") {
		t.Fatalf("models = %#v, want aliased product.Product", got)
	}
	if !hasCollectedModel(got, "github.com/example/demo/internal/book", "Book") {
		t.Fatalf("models = %#v, want book.Book", got)
	}
}

func hasCollectedModel(models []migrations.Model, importPath, typeName string) bool {
	for _, model := range models {
		if model.ImportPath == importPath && model.TypeName == typeName {
			return true
		}
	}
	return false
}

func TestAddAutoMigrateModelIdempotent(t *testing.T) {
	t.Parallel()

	once, err := AddAutoMigrateModel([]byte(fixturePlatform), "github.com/example/demo/internal/book", "book", "Book")
	if err != nil {
		t.Fatalf("AddAutoMigrateModel() error = %v", err)
	}
	if !strings.Contains(string(once), "&book.Book{}") {
		t.Fatalf("missing book model:\n%s", once)
	}
	if !strings.Contains(string(once), "&product.Product{}") {
		t.Fatalf("lost product model:\n%s", once)
	}

	twice, err := AddAutoMigrateModel(once, "github.com/example/demo/internal/book", "book", "Book")
	if err != nil {
		t.Fatalf("second AddAutoMigrateModel() error = %v", err)
	}
	if strings.Count(string(twice), "&book.Book{}") != 1 {
		t.Fatalf("duplicated AutoMigrate arg:\n%s", twice)
	}
}

func TestGoEditPathUsesParserASTNotRegexp(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	imports := map[string]bool{}
	for _, rel := range []string{"ast.go", "../internal/goedit/goedit.go", "../internal/goedit/register.go"} {
		path := filepath.Join(filepath.Dir(thisFile), filepath.FromSlash(rel))
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for _, imp := range file.Imports {
			imports[strings.Trim(imp.Path.Value, `"`)] = true
		}
	}
	for _, want := range []string{"go/ast", "go/parser", "go/format"} {
		if !imports[want] {
			t.Fatalf("the Go edit path does not import %q", want)
		}
	}
	if imports["regexp"] {
		t.Fatal("the Go edit path must not import regexp")
	}
}

// The developer's comments stay where they are, and the new call is passed the
// app that is there (#477). internal/goedit has the rest of the shapes.
func TestAddImportAndRegisterInAnEditedMain(t *testing.T) {
	t.Parallel()
	src := strings.Replace(fixtureMain, "	product.Register(app)\n", "	/* features */\n	product.Register(server) // products first\n", 1)
	src = strings.Replace(src, "app, err := framework.New", "server, err := framework.New", 1)
	src = strings.Replace(src, "framework.Run(app)", "framework.Run(server)", 1)
	src = strings.Replace(src, "internal/product\"", "internal/product\" // the example", 1)
	got, err := AddImportAndRegister([]byte(src), "github.com/example/demo/internal/book", "book")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(src, "// products first\n", "// products first\n	book.Register(server)\n", 1)
	want = strings.Replace(want, "	\"github.com/example/demo/internal/platform\"\n", "	\"github.com/example/demo/internal/book\"\n	\"github.com/example/demo/internal/platform\"\n", 1)
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestAddImportAndRegisterKeepsAnAliasedRegistration(t *testing.T) {
	t.Parallel()
	src := strings.Replace(fixtureMain, "	\"github.com/example/demo/internal/product\"\n", "	bk \"github.com/example/demo/internal/book\"\n	\"github.com/example/demo/internal/product\"\n", 1)
	src = strings.Replace(src, "	product.Register(app)\n", "	product.Register(app)\n	bk.Register(app)\n", 1)
	got, err := AddImportAndRegister([]byte(src), "github.com/example/demo/internal/book", "book")
	if err != nil || string(got) != src {
		t.Fatalf("AddImportAndRegister() error = %v, got:\n%s", err, got)
	}
}

func TestAddImportAndRegisterSaysWhatToAdd(t *testing.T) {
	t.Parallel()
	_, err := AddImportAndRegister([]byte("package main\n\nfunc main() { serve() }\n"), "github.com/example/demo/internal/book", "book")
	if err == nil || !strings.Contains(err.Error(), "could not find where to register book in cmd/server/main.go") ||
		!strings.Contains(err.Error(), `import "github.com/example/demo/internal/book", call book.Register with the app yourself`) {
		t.Fatalf("error = %v, want what to add", err)
	}
}

func TestAddAutoMigrateModelInAnEditedDatabase(t *testing.T) {
	t.Parallel()
	const call = "	return db.AutoMigrate(&product.Product{})\n"
	for _, tc := range []struct{ name, body, want string }{
		{"comments", "	return db.AutoMigrate(\n		&product.Product{}, // the example\n		// &old.Old{},\n	)\n",
			"	return db.AutoMigrate(\n		&product.Product{}, // the example\n		&book.Book{},\n		// &old.Old{},\n	)\n"},
		{"a slice beside a list", "	if err := db.AutoMigrate(models()...); err != nil {\n		return err\n	}\n" + call,
			"	if err := db.AutoMigrate(models()...); err != nil {\n		return err\n	}\n	return db.AutoMigrate(&product.Product{}, &book.Book{})\n"},
		{"a package's AutoMigrate", "	if err := product.AutoMigrate(db); err != nil {\n		return err\n	}\n" + call,
			"	if err := product.AutoMigrate(db); err != nil {\n		return err\n	}\n	return db.AutoMigrate(&product.Product{}, &book.Book{})\n"},
	} {
		src := strings.Replace(fixturePlatform, call, tc.body, 1)
		got, err := AddAutoMigrateModel([]byte(src), "github.com/example/demo/internal/book", "book", "Book")
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		_, body, _ := strings.Cut(string(got), "error {\n")
		if body != tc.want+"}\n" {
			t.Errorf("%s: got:\n%s\nwant:\n%s", tc.name, body, tc.want)
		}
	}
}

// The model goes where it is migrated whenever the app is, in the app's
// database. A line starting with + is what the call becomes; the one before it
// is what it was.
func TestAddAutoMigrateModelChoosesTheCall(t *testing.T) {
	t.Parallel()
	const imports = "package platform\n\nimport (\n\t\"github.com/gombit-dev/gombit/database\"\n\n\t\"github.com/example/demo/internal/db\"\n\t\"github.com/example/demo/internal/legacy\"\n\t\"github.com/example/demo/internal/product\"\n)\n\n"
	for _, tc := range []struct{ name, src string }{
		{"a conditional call first", `func AutoMigrate(conn *database.DB) error {
	if legacyEnabled {
		if err := conn.AutoMigrate(&legacy.Item{}); err != nil {
			return err
		}
	}
	return conn.AutoMigrate(&product.Product{})
+	return conn.AutoMigrate(&product.Product{}, &book.Book{})
}`},
		{"another function first", `func AutoMigrateAudit(audit *database.DB) error {
	return audit.AutoMigrate(&legacy.Item{})
}

func AutoMigrate(conn *database.DB) error {
	return conn.AutoMigrate(&product.Product{})
+	return conn.AutoMigrate(&product.Product{}, &book.Book{})
}`},
		{"a variable with the name of an import", `func AutoMigrate(db *database.DB) error {
	return db.AutoMigrate(&product.Product{})
+	return db.AutoMigrate(&product.Product{}, &book.Book{})
}`},
		{"two calls on one database", `func AutoMigrate(conn *database.DB) error {
	if err := conn.AutoMigrate(&product.Product{}); err != nil {
+	if err := conn.AutoMigrate(&product.Product{}, &book.Book{}); err != nil {
		return err
	}
	return conn.AutoMigrate(&product.Variant{})
}`},
		{"two databases in one function", `func AutoMigrate(audit, conn *database.DB) error {
	if err := audit.AutoMigrate(&legacy.Item{}); err != nil {
+	if err := audit.AutoMigrate(&legacy.Item{}, &book.Book{}); err != nil {
		return err
	}
	return conn.AutoMigrate(&product.Product{})
+	return conn.AutoMigrate(&product.Product{}, &book.Book{})
}`},
		{"a helper", `func migrateAudit(audit *database.DB) error {
	return audit.AutoMigrate(&legacy.Item{})
}

func migrateTables(conn *database.DB) error {
	return conn.AutoMigrate(&product.Product{})
+	return conn.AutoMigrate(&product.Product{}, &book.Book{})
}

func AutoMigrate(conn *database.DB) error {
	if legacyEnabled {
		if err := conn.AutoMigrate(&legacy.Item{}); err != nil {
			return err
		}
	}
	return migrateTables(conn)
}`},
		{"a transaction", `func AutoMigrate(conn *database.DB) error {
	if legacyEnabled {
		_ = conn.AutoMigrate(&legacy.Item{})
	}
	return conn.Transaction(func(tx *database.DB) error {
		return tx.AutoMigrate(&product.Product{})
+		return tx.AutoMigrate(&product.Product{}, &book.Book{})
	})
}`},
		{"only conditional calls", `func AutoMigrateAudit(audit *database.DB) error {
	return audit.AutoMigrate(&legacy.Item{})
}

func AutoMigrate(conn *database.DB) error {
	switch legacyEnabled {
	case true:
		return conn.AutoMigrate(&legacy.Item{})
+		return conn.AutoMigrate(&legacy.Item{}, &book.Book{})
	default:
		return conn.AutoMigrate(&product.Product{})
+		return conn.AutoMigrate(&product.Product{}, &book.Book{})
	}
}`},
		{"no func AutoMigrate", `func Migrate(conn *database.DB) error {
	for legacyEnabled {
		_ = conn.AutoMigrate(&legacy.Item{})
	}
	return conn.AutoMigrate(&product.Product{})
+	return conn.AutoMigrate(&product.Product{}, &book.Book{})
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var src, want []string
			for _, line := range strings.Split(tc.src, "\n") {
				if changed, ok := strings.CutPrefix(line, "+"); ok {
					want[len(want)-1] = changed
					continue
				}
				src, want = append(src, line), append(want, line)
			}
			got, err := AddAutoMigrateModel([]byte(imports+strings.Join(src, "\n")+"\n"), "github.com/example/demo/internal/book", "book", "Book")
			if err != nil {
				t.Fatal(err)
			}
			_, body, _ := strings.Cut(string(got), "\n)\n\n")
			if body != strings.Join(want, "\n")+"\n" {
				t.Fatalf("got:\n%s\nwant:\n%s", body, strings.Join(want, "\n"))
			}
			again, err := AddAutoMigrateModel(got, "github.com/example/demo/internal/book", "book", "Book")
			if err != nil || string(again) != string(got) {
				t.Fatalf("second run: error = %v, got:\n%s", err, again)
			}
		})
	}
}

// Another call that takes the model does not make up for the one that is
// passed a slice, when that is the one the app always runs.
func TestAddAutoMigrateModelRefusesASliceBesideAnotherDatabase(t *testing.T) {
	t.Parallel()
	src := strings.Replace(fixturePlatform, "	return db.AutoMigrate(&product.Product{})\n", "	if err := audit.AutoMigrate(&product.Product{}); err != nil {\n		return err\n	}\n	return db.AutoMigrate(models()...)\n", 1)
	if _, err := AddAutoMigrateModel([]byte(src), "github.com/example/demo/internal/book", "book", "Book"); err == nil || !strings.Contains(err.Error(), "passes a slice") {
		t.Fatalf("error = %v, want a refusal of the slice", err)
	}
}

func TestAddAutoMigrateModelRefusesASlice(t *testing.T) {
	t.Parallel()
	src := strings.Replace(fixturePlatform, "&product.Product{}", "models()...", 1)
	_, err := AddAutoMigrateModel([]byte(src), "github.com/example/demo/internal/book", "book", "Book")
	if err == nil || !strings.Contains(err.Error(), "cannot add &book.Book{} to AutoMigrate in internal/platform/database.go: the call passes a slice") {
		t.Fatalf("error = %v, want a refusal of the slice", err)
	}
}

func countMust(t *testing.T, src []byte, pkg string) int {
	t.Helper()
	count, err := CountRegisterCalls(src, pkg)
	if err != nil {
		t.Fatalf("CountRegisterCalls(%s): %v", pkg, err)
	}
	return count
}

// TestAutoMigrateModelsWithoutAutoMigrateCall: a platform database.go with
// no AutoMigrate call (the schema comes from migrations alone) is reported
// as not ok, like a missing file, so the AutoMigrate-based checks skip it.
// make resource still needs the call to register its model, so
// CollectAutoMigrateModels keeps refusing such a file.
func TestAutoMigrateModelsWithoutAutoMigrateCall(t *testing.T) {
	src := "package platform\n\nimport \"github.com/gombit-dev/gombit/database\"\n\nfunc Open() (*database.DB, error) { return nil, nil }\n"
	workDir := t.TempDir()
	path := filepath.Join(workDir, filepath.FromSlash(platformDBRel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	models, ok, err := AutoMigrateModels(workDir)
	if err != nil || ok || models != nil {
		t.Fatalf("AutoMigrateModels() = %v, %v, %v; want nil, false, nil", models, ok, err)
	}
	if _, err := CollectAutoMigrateModels([]byte(src)); err == nil || !strings.Contains(err.Error(), "no AutoMigrate call in internal/platform/database.go") {
		t.Fatalf("CollectAutoMigrateModels() error = %v, want no AutoMigrate call", err)
	}
}

// TestAutoMigrateModelsReportsAnUnreadableFile: only a file with no
// AutoMigrate call is skipped. One that does not parse, or names a model
// whose package it does not import, is an error, so db check reports it and
// makemigrations --forget-model refuses rather than dropping a table the app
// may still create.
func TestAutoMigrateModelsReportsAnUnreadableFile(t *testing.T) {
	for name, src := range map[string]string{
		"syntax error": "package platform\n\nfunc AutoMigrate(db *database.DB) error {\n<<<<<<< HEAD\n",
		"unresolved model": "package platform\n\nimport \"github.com/gombit-dev/gombit/database\"\n\n" +
			"func AutoMigrate(db *database.DB) error { return db.AutoMigrate(&missing.Widget{}) }\n",
	} {
		t.Run(name, func(t *testing.T) {
			workDir := t.TempDir()
			path := filepath.Join(workDir, filepath.FromSlash(platformDBRel))
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := AutoMigrateModels(workDir); err == nil || ok {
				t.Fatalf("AutoMigrateModels() = ok %v, err %v; want an error", ok, err)
			}
		})
	}
}
