package resourcegen

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	// The read-only Program Mode loader uses the generated app's go.sum.
	// Gin already brings in this parser, so the loader needs no new checksum.
	"github.com/goccy/go-yaml"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/internal/goimport"
	"github.com/gombit-dev/gombit/internal/uipreset"
	"github.com/gombit-dev/gombit/migrations"
)

// Generate scaffolds a feature-package resource (phase 1 only): the human-owned
// model, the .gombit-resource marker, the AST-wired registration/AutoMigrate, and
// the frontend pages. It does NOT produce the generator-owned *.gen.go — gombit
// generate does, from the committed model. It is the primitive the golden tests
// and app fixtures use; the user-facing `gombit make resource` (cli/make.go)
// composes this phase with the Program-Mode phase 2 atomically, via Plan.
func Generate(ctx context.Context, opts Options) error {
	plan, err := Plan(ctx, opts)
	if err != nil {
		return err
	}
	if plan.opts.DryRun {
		// Phase-1-only preview: append the files gombit generate would produce, from
		// the generator's own path contract (not a hand-maintained duplicate).
		return plan.PrintPlan(nil)
	}
	if err := plan.Apply(nil); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(plan.opts.Stdout, "GORM model is Atlas-loader ready: %s\n", plan.spec.ModelSpec); err != nil {
		return err
	}
	return plan.Migrate(ctx)
}

// Pending describes the resource a make resource run is about to scaffold, so the
// Program-Mode phase-2 preflight can compile the model through a Go build overlay
// without the model — or its .gombit-resource marker — existing on disk yet.
type Pending struct {
	ImportPath string // module/internal/<pkg>
	TypeName   string // Book
	Pkg        string // book
	// Overlay maps real absolute paths to the source Program Mode compiles instead
	// of what is on disk, so the phase-2 preflight sees the resource exactly as this
	// run will commit it while the real tree stays untouched (nil when the committed
	// package already matches disk). It stages the model when make resource will
	// (re)write it, and — for a --force re-scaffold that changes the model — stubs
	// the package's other .go files so the changed model compiles without the stale
	// generated files this run is about to replace.
	Overlay map[string][]byte
}

// ResourcePlan is a fully computed, not-yet-applied resource scaffold: the phase-1
// files, the Pending model the phase-2 overlay preflight compiles, and the
// AutoMigrate model set the post-commit migration needs. Planning writes nothing; a
// caller applies the plan (optionally merged with the phase-2 artifacts) as one
// transaction only after the whole operation has validated.
type ResourcePlan struct {
	Pending Pending
	Models  []migrations.Model

	files []fileSpec
	spec  renderContext
	opts  Options
}

// ModelSpec is the Atlas loader spec (import path + type) for the scaffolded model.
func (p *ResourcePlan) ModelSpec() string { return p.spec.ModelSpec }

// Plan computes a resource scaffold without writing anything. It runs every static
// check make resource can before touching the tree — app layout, name, HTTP path
// collision, framework operation IDs and tables, a package name the wired files
// cannot import, and the legacy-layout guard — so a caller can preflight the
// whole operation (including the Program-Mode phase 2) and apply the result
// atomically.
func Plan(ctx context.Context, opts Options) (*ResourcePlan, error) {
	if ctx == nil {
		return nil, errors.New("resourcegen: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := opts.normalize(); err != nil {
		return nil, err
	}
	if err := opts.validateAppLayout(); err != nil {
		return nil, err
	}

	name, err := parseResourceName(opts.Name)
	if err != nil {
		return nil, err
	}
	// Refuse to scaffold over a resource still on the legacy human-owned handler
	// layout: re-scaffolding would overwrite the human-edited model and drop a
	// resource marker beside a handler.go that gombit generate then refuses to
	// regenerate — a half-migration. Migrate by hand (see the migration guide), so
	// this fires even with --force.
	if err := ensureNotLegacyResource(opts.WorkDir, name.Package); err != nil {
		return nil, err
	}
	if err := checkHTTPPathConflict(opts.WorkDir, name); err != nil {
		return nil, err
	}
	id, err := parseIDStrategy(opts.ID)
	if err != nil {
		return nil, err
	}
	fields, err := parseFieldsWithID(opts.Fields, name.Package, func(pkg, typeName string) (string, error) {
		// The model being scaffolded is not on disk yet. A self relation uses
		// this command's --id, which is the key that model will have.
		if pkg == name.Package {
			if id == idUUID {
				return "uuid.UUID", nil
			}
			return "uint", nil
		}
		return lookupTargetPK(opts.WorkDir, pkg, typeName)
	})
	if err != nil {
		return nil, err
	}
	// Refuse a name whose generated operation IDs the framework already
	// registers (#579): Huma keys operations by ID and panics at boot on a
	// duplicate, so the app would build and then die on start. Checked here,
	// with the name and fields resolved and before anything is written, so the
	// failure is atomic like every other planning check.
	if err := checkReservedOperationIDs(name, fields); err != nil {
		return nil, err
	}
	// Likewise a table the framework owns (#468): the app would build, and the
	// resource's columns would replace the framework's.
	if err := checkReservedTables(name, fields); err != nil {
		return nil, err
	}
	appDriver, err := configuredDriver(opts.WorkDir)
	if err != nil {
		return nil, err
	}
	if err := checkMySQLIndexes(appDriver, fields); err != nil {
		return nil, err
	}
	module, err := readModulePath(opts.WorkDir)
	if err != nil {
		return nil, err
	}
	ui, err := readUI(opts.WorkDir)
	if err != nil {
		return nil, err
	}
	// OpenAPI path keys stay /api/v1 (placeholder client / D8). The generated
	// SPA rewrites that prefix to the live GOMBIT_API_PREFIX at request time,
	// so make-resource pages must not bake gombit.yaml api_prefix.
	ctxData := newRenderContext(module, name, fields, defaultAPIPrefix, ui, opts.Service, opts.Repo)
	ctxData.IDStrategy = id

	files, err := renderFeatureFiles(ctxData)
	if err != nil {
		return nil, err
	}
	for i := range files {
		if strings.HasSuffix(files[i].relPath, ".go") {
			formatted, fmtErr := format.Source(files[i].content)
			if fmtErr != nil {
				return nil, fmt.Errorf("resourcegen: format %s: %w", files[i].relPath, fmtErr)
			}
			files[i].content = formatted
		}
	}

	resources := collectFrontendResources(opts.WorkDir, name)
	files = append(files, fileSpec{
		relPath: resourcesTSRel,
		content: renderResourcesTS(resources),
	})

	mainPath := filepath.Join(opts.WorkDir, filepath.FromSlash(serverMainRel))
	platformPath := filepath.Join(opts.WorkDir, filepath.FromSlash(platformDBRel))
	// #nosec G304 -- application files under the user work dir
	mainSrc, err := os.ReadFile(mainPath)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: read %s: %w", serverMainRel, err)
	}
	// #nosec G304 -- application files under the user work dir
	platformSrc, err := os.ReadFile(platformPath)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: read %s: %w", platformDBRel, err)
	}
	newMain, err := AddImportAndRegister(mainSrc, ctxData.ImportPath, name.Package)
	if err != nil {
		return nil, explainNameError(name, err)
	}
	if err := goimport.Check(filepath.Dir(mainPath), serverMainRel, newMain, ctxData.ImportPath, name.Package, "Register"); err != nil {
		return nil, explainNameError(name, fmt.Errorf("resourcegen: %w", err))
	}
	newPlatform, err := AddAutoMigrateModel(platformSrc, ctxData.ImportPath, name.Package, name.TypeName)
	if err != nil {
		return nil, explainNameError(name, err)
	}
	if err := goimport.Check(filepath.Dir(platformPath), platformDBRel, newPlatform, ctxData.ImportPath, name.Package, name.TypeName); err != nil {
		return nil, explainNameError(name, fmt.Errorf("resourcegen: %w", err))
	}
	models, err := CollectAutoMigrateModels(newPlatform)
	if err != nil {
		return nil, err
	}
	self := migrations.Model{ImportPath: ctxData.ImportPath, TypeName: name.TypeName}
	models = ensureModel(models, self)
	if err := checkJoinTables(opts.WorkDir, module, name, fields, self, models); err != nil {
		return nil, err
	}
	// Fail closed on a missing Atlas here, in the library, not in a caller: whether
	// Atlas happens to be on PATH must never change what make resource commits
	// (#300). It runs after the input checks above, so a bad name or field is
	// reported as such rather than masked by an environment error, and before
	// anything is written — Plan writes nothing — so the failure stays atomic.
	if err := opts.ensureAtlas(); err != nil {
		return nil, err
	}
	// Likewise the database the SQL is for: SQL in another one's dialect stops
	// every later migration command (#476).
	if opts.writesSQL() {
		if opts.driver, err = databaseDriver(opts.WorkDir); err != nil {
			return nil, err
		}
	}
	files = append(files,
		fileSpec{relPath: serverMainRel, content: newMain, owned: true},
		fileSpec{relPath: platformDBRel, content: newPlatform, owned: true},
	)

	sort.Slice(files, func(i, j int) bool {
		return files[i].relPath < files[j].relPath
	})

	modelRel := fmt.Sprintf("internal/%s/%s.go", name.Package, name.FileBase)
	modelAbsPath := filepath.Join(opts.WorkDir, filepath.FromSlash(modelRel))
	var modelContent []byte
	for _, f := range files {
		if f.relPath == modelRel {
			modelContent = f.content
			break
		}
	}
	overlay, err := stageOverlay(opts, name.Package, modelAbsPath, modelContent)
	if err != nil {
		return nil, err
	}

	return &ResourcePlan{
		Pending: Pending{
			ImportPath: ctxData.ImportPath,
			TypeName:   name.TypeName,
			Pkg:        name.Package,
			Overlay:    overlay,
		},
		Models: models,
		files:  files,
		spec:   ctxData,
		opts:   opts,
	}, nil
}

// stageOverlay decides how the phase-2 preflight should see the resource package,
// as a Go build overlay (real absolute path -> staged source). It matches what this
// run will actually commit so generation renders from the right model:
//
//   - model absent (a fresh resource): stage the new model; nothing else exists.
//   - model present and unchanged: no overlay — compile the package as it is on
//     disk (already consistent).
//   - model present, differs, no --force: no overlay — the human-owned model is
//     kept (seed-once), so the on-disk model is the source of truth to render from.
//   - model present, differs, --force: stage the new model and stub the package's
//     other .go files, so the changed model compiles without the stale generated
//     files this run is about to replace.
func stageOverlay(opts Options, pkg, modelAbsPath string, modelContent []byte) (map[string][]byte, error) {
	onDisk, err := os.ReadFile(modelAbsPath) // #nosec G304 -- model path under the app work dir
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]byte{modelAbsPath: modelContent}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resourcegen: read %s: %w", filepath.Base(modelAbsPath), err)
	}
	if bytes.Equal(onDisk, modelContent) || !opts.Force {
		return nil, nil
	}
	overlay, err := StubPackage(filepath.Dir(modelAbsPath), pkg, func(path string) bool { return path == modelAbsPath })
	if err != nil {
		return nil, err
	}
	overlay[modelAbsPath] = modelContent
	return overlay, nil
}

// StubPackage is a Go build overlay that sets aside every .go file of the
// package in dir that keep does not keep, as its package clause alone (an
// empty file of package pkg): what the resource loader compiles to reflect a
// model without the files built on it (the generated ones, the hooks using
// them). keep gets each file's absolute path. make resource --force and
// gombit generate's retry both isolate a model this way.
func StubPackage(dir, pkg string, keep func(path string) bool) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("resourcegen: read internal/%s: %w", pkg, err)
	}
	stub := []byte("package " + pkg + "\n")
	overlay := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if !keep(p) {
			overlay[p] = stub
		}
	}
	return overlay, nil
}

// PrintPlan writes the human-readable plan to stdout, changing nothing. With
// artifacts nil (the phase-1-only Generate path) it appends the files gombit
// generate would produce, from the generator's own path contract; with the real
// phase-2 artifacts (the composed make resource path) it prints the exact merged
// plan the command would apply.
func (p *ResourcePlan) PrintPlan(artifacts []GeneratedArtifact) error {
	planned, err := p.resolve(artifacts)
	if err != nil {
		return err
	}
	if err := p.printRenames(); err != nil {
		return err
	}
	for _, item := range planned {
		if _, err := fmt.Fprintf(p.opts.Stdout, "%s %s\n", item.action, item.display); err != nil {
			return err
		}
	}
	if artifacts == nil {
		for _, a := range GeneratedArtifactPlan(p.Pending.Pkg) {
			verb := "would write"
			if a.Ownership == SeedOnce {
				verb = "would seed"
			}
			if _, err := fmt.Fprintf(p.opts.Stdout, "%s %s (gombit generate)\n", verb, a.Path); err != nil {
				return err
			}
		}
	}
	return nil
}

// Apply writes the plan (phase-1 files plus the phase-2 artifacts) to the tree as a
// single transaction: on any filesystem write error it rolls back every file it
// already wrote, so a failed apply leaves the tree as it found it. It prints each
// action as it goes.
func (p *ResourcePlan) Apply(artifacts []GeneratedArtifact) error {
	planned, err := p.resolve(artifacts)
	if err != nil {
		return err
	}
	if err := p.printRenames(); err != nil {
		return err
	}
	return applyWrites(p.opts, planned)
}

// printRenames says which fields are not named as they were typed (fieldname.go),
// before any file is written.
func (p *ResourcePlan) printRenames() error {
	for _, note := range renameNotes(p.spec.Fields) {
		if _, err := fmt.Fprintf(p.opts.Stdout, "note: %s\n", note); err != nil {
			return err
		}
	}
	return nil
}

// Migrate generates the Atlas migration for the scaffolded model. It is a
// post-commit step, deliberately not part of the atomic apply: a migration is a
// separate artifact, and the make resource transaction is about the source tree.
func (p *ResourcePlan) Migrate(ctx context.Context) error {
	return maybeMakeMigrations(ctx, p.opts, p.spec, p.Models)
}

// FinalOverlay returns a Go build overlay describing the resource package exactly
// as this run will commit it: every .go file in internal/<pkg> the plan actually
// writes (the model when re-scaffolded, the freshly rendered *.gen.go, a seeded
// hooks.go), staged at its real path. Files the plan keeps (a human-owned hooks.go)
// and any hand-written files not in the plan are intentionally absent, so a
// compile over this overlay reads them from disk — the true committed package.
// generate.ValidateResource compiles that package as the phase-2 preflight's second
// step, catching preserved customization that no longer matches the regenerated
// model.
func (p *ResourcePlan) FinalOverlay(artifacts []GeneratedArtifact) (map[string][]byte, error) {
	planned, err := p.resolve(artifacts)
	if err != nil {
		return nil, err
	}
	prefix := "internal/" + p.Pending.Pkg + "/"
	overlay := map[string][]byte{}
	for _, item := range planned {
		if !item.write || !strings.HasPrefix(item.relPath, prefix) || !strings.HasSuffix(item.relPath, ".go") {
			continue
		}
		overlay[filepath.Join(p.opts.WorkDir, filepath.FromSlash(item.relPath))] = item.content
	}
	return overlay, nil
}

// resolve turns the phase-1 file specs (and any phase-2 artifacts) into concrete
// write actions against the current tree, applying the seed-once and
// banner/overwrite rules. It reads the filesystem but never mutates it.
func (p *ResourcePlan) resolve(artifacts []GeneratedArtifact) ([]plannedFile, error) {
	planned, err := planWrites(p.opts, p.files)
	if err != nil {
		return nil, err
	}
	for _, art := range artifacts {
		item, err := resolveArtifact(p.opts, art)
		if err != nil {
			return nil, err
		}
		planned = append(planned, item)
	}
	sort.Slice(planned, func(i, j int) bool { return planned[i].relPath < planned[j].relPath })
	return planned, nil
}

// resolveArtifact resolves one phase-2 artifact into a write action: a
// generator-owned file is (re)written unless byte-identical; a seed-once file is
// written only when absent.
func resolveArtifact(opts Options, art GeneratedArtifact) (plannedFile, error) {
	full := filepath.Join(opts.WorkDir, filepath.FromSlash(art.Path))
	existing, err := os.ReadFile(full) // #nosec G304 -- generator output path
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return plannedFile{}, fmt.Errorf("resourcegen: read %s: %w", art.Path, err)
	}
	exists := err == nil
	if art.Ownership == SeedOnce {
		if exists {
			return plannedFile{relPath: art.Path, display: art.Path, action: "keep", write: false}, nil
		}
		return plannedFile{relPath: art.Path, display: art.Path, content: art.Content, action: "seed", write: true}, nil
	}
	if exists && bytes.Equal(existing, art.Content) {
		return plannedFile{relPath: art.Path, display: art.Path, action: "keep", write: false}, nil
	}
	action := "create"
	if exists {
		action = "modify"
	}
	return plannedFile{relPath: art.Path, display: art.Path, content: art.Content, action: action, write: true}, nil
}

type plannedFile struct {
	relPath string
	display string
	content []byte
	action  string
	write   bool
}

func planWrites(opts Options, files []fileSpec) ([]plannedFile, error) {
	var planned []plannedFile
	for _, file := range files {
		full := filepath.Join(opts.WorkDir, filepath.FromSlash(file.relPath))
		display, err := displayPath(opts.WorkDir, full)
		if err != nil {
			return nil, err
		}
		existing, err := os.ReadFile(full) // #nosec G304 -- generator output path
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("resourcegen: read %s: %w", display, err)
		}
		exists := err == nil
		if exists && bytes.Equal(existing, file.content) {
			continue
		}
		// A seed-once file is the developer's once scaffolded: never overwrite it
		// on a re-run (that would clobber their edits to the authoritative model),
		// unless --force explicitly re-scaffolds from the CLI spec. Report it as
		// kept so the run is transparent about preserving human-owned files.
		if exists && file.seedOnce && !opts.Force {
			planned = append(planned, plannedFile{
				relPath: file.relPath,
				display: display,
				action:  "keep",
				write:   false,
			})
			continue
		}
		if exists {
			if err := checkOverwrite(display, existing, file, opts.Force); err != nil {
				return nil, err
			}
		}
		action := "create"
		if exists {
			action = "modify"
		}
		planned = append(planned, plannedFile{
			relPath: file.relPath,
			display: display,
			content: file.content,
			action:  action,
			write:   true,
		})
	}
	return planned, nil
}

// explainNameError says which resource name a package name the app cannot
// import comes from. Any other error is returned as it is.
func explainNameError(name ResourceName, err error) error {
	var taken *goimport.NameError
	if !errors.As(err, &taken) {
		return err
	}
	return fmt.Errorf("resourcegen: resource name %q: %w; choose another name", name.Input, taken)
}

// ensureNotLegacyResource refuses to scaffold over a resource still on the legacy
// human-owned handler layout (internal/<pkg>/handler.go or routes.go). See Plan.
func ensureNotLegacyResource(workDir, pkg string) error {
	for _, base := range []string{"handler.go", "routes.go"} {
		p := filepath.Join(workDir, "internal", pkg, base)
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("resourcegen: internal/%s is a legacy (handler-owned) resource (%s present); migrate it to the model-first layout before running make resource — see docs/migration-model-first-resources.md — rather than re-scaffolding over it", pkg, base)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("resourcegen: stat internal/%s/%s: %w", pkg, base, err)
		}
	}
	return nil
}

// applyWrites writes a resolved plan as one transaction: it prints each action, and
// on the first filesystem write failure rolls back every file it already wrote so
// the tree is left as it was found.
func applyWrites(opts Options, planned []plannedFile) error {
	var tx fsTx
	for _, item := range planned {
		if _, err := fmt.Fprintf(opts.Stdout, "%s %s\n", item.action, item.display); err != nil {
			return rollbackNote(err, &tx)
		}
		if !item.write {
			continue
		}
		full := filepath.Join(opts.WorkDir, filepath.FromSlash(item.relPath))
		if err := tx.write(full, item.content); err != nil {
			return rollbackNote(fmt.Errorf("resourcegen: write %s: %w", item.display, err), &tx)
		}
	}
	return nil
}

func checkOverwrite(display string, existing []byte, file fileSpec, force bool) error {
	if force {
		return nil
	}
	if file.owned {
		// Additive AST edits of known registration points.
		return nil
	}
	if file.relPath == resourcesTSRel && bytes.Contains(existing, []byte(GeneratedBanner)) {
		return nil
	}
	if bytes.Contains(existing, []byte(GeneratedBanner)) {
		return fmt.Errorf("resourcegen: refuse to overwrite %s without --force (generated file differs from this run)", display)
	}
	return fmt.Errorf("resourcegen: refuse to overwrite %s without --force (not generated by gombit)", display)
}

func readModulePath(workDir string) (string, error) {
	path := filepath.Join(workDir, "go.mod")
	// #nosec G304 -- go.mod inside the application work dir
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("resourcegen: read go.mod: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			module := modulePathFromGoModLine(line)
			if module == "" {
				break
			}
			return module, nil
		}
	}
	return "", errors.New("resourcegen: go.mod is missing a module path")
}

// modulePathFromGoModLine returns the module path from a `module …` line,
// stripping a trailing // comment and optional quotes the way go list -m does.
func modulePathFromGoModLine(line string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "module "))
	inQuote := false
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '"':
			inQuote = !inQuote
		case '/':
			if !inQuote && i+1 < len(rest) && rest[i+1] == '/' {
				return strings.Trim(strings.TrimSpace(rest[:i]), `"`)
			}
		}
	}
	return strings.Trim(strings.TrimSpace(rest), `"`)
}

func readUI(workDir string) (string, error) {
	path := filepath.Join(workDir, "gombit.yaml")
	// #nosec G304 -- optional project file
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultUI, nil
	}
	if err != nil {
		return "", fmt.Errorf("resourcegen: read gombit.yaml: %w", err)
	}
	var settings struct {
		UI string `yaml:"ui"`
	}
	if err := yaml.Unmarshal(data, &settings); err != nil {
		return "", fmt.Errorf("resourcegen: parse gombit.yaml: %w", err)
	}
	if settings.UI == "" {
		return defaultUI, nil
	}
	choices := uipreset.Choices()
	if !slices.Contains(choices, settings.UI) {
		return "", fmt.Errorf("resourcegen: unknown ui preset %q in gombit.yaml (expected one of %s)", settings.UI, strings.Join(choices, ", "))
	}
	return settings.UI, nil
}

// checkHTTPPathConflict refuses a resource whose HTTP path another one has: the
// app would build, and then panic at startup on the second registration. The
// other one is a package under internal with routes, or a generated frontend
// page (a resource of which only the pages are left still has its route there).
func checkHTTPPathConflict(workDir string, name ResourceName) error {
	dirs := []struct {
		root   string
		accept func(root, pkg string) bool
	}{
		{
			root: filepath.Join(workDir, "internal"),
			accept: func(root, pkg string) bool {
				routes, err := os.ReadFile(filepath.Join(root, pkg, "routes.go")) // #nosec G304 -- the app's own source
				if _, reserved := reservedPackages[pkg]; reserved {
					// Not a resource's directory, but it may still serve the
					// path, as the product package of every new app does.
					return err == nil && strings.Contains(string(routes), strconv.Quote(httpPathOfDir(pkg)))
				}
				if err == nil {
					return true
				}
				// A model-first resource has no routes.go: handler.gen.go
				// registers its routes.
				_, err = os.Stat(filepath.Join(root, pkg, ResourceMarkerFile))
				return err == nil
			},
		},
		{
			root: filepath.Join(workDir, "frontend", "src"),
			accept: func(root, pkg string) bool {
				_, ok := generatedListPage(root, pkg)
				return ok
			},
		},
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir.root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("resourcegen: read %s: %w", dir.root, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if !dir.accept(dir.root, entry.Name()) {
				continue
			}
			if entry.Name() != name.Package && httpPathOfDir(entry.Name()) == name.HTTPPath {
				return fmt.Errorf("resourcegen: resource name %q maps to HTTP path %q already used by %q", name.Input, name.HTTPPath, entry.Name())
			}
		}
	}
	return nil
}

// collectFrontendResources lists the resources the frontend registry imports:
// current, and every feature directory with a generated list page. A resource
// on disk is imported under the name its page exports. The directory name
// cannot give that name back: api_key is the directory of APIKey and of ApiKey
// (#473).
func collectFrontendResources(workDir string, current ResourceName) []ResourceName {
	result := []ResourceName{current}
	seen := map[string]struct{}{current.Package: {}}
	dir := filepath.Join(workDir, "frontend", "src")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return result
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, ok := seen[entry.Name()]; ok {
			continue
		}
		page, ok := generatedListPage(dir, entry.Name())
		if !ok {
			continue
		}
		res, err := resourceNameFromDir(entry.Name())
		if err != nil {
			continue
		}
		if typeName, ok := listPageTypeName(page); ok {
			res.TypeName = typeName
		}
		result = append(result, res)
		seen[entry.Name()] = struct{}{}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Package < result[j].Package
	})
	return result
}

// listPageTypeName is the resource type name in a list page's component, X in
// "export function XListPage(". It reports false for a page that declares no
// such component, which only an edited page does.
func listPageTypeName(path string) (string, bool) {
	// #nosec G304 -- list pages are under the application's frontend/src
	src, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(src), "\n") {
		decl, ok := strings.CutPrefix(line, "export function ")
		if !ok {
			continue
		}
		component, _, ok := strings.Cut(decl, "(")
		if !ok {
			continue
		}
		typeName, ok := strings.CutSuffix(strings.TrimSpace(component), "ListPage")
		if ok && isExportedIdent(typeName) {
			return typeName, true
		}
	}
	return "", false
}

// generatedListPage is the path of a feature directory's list page, and whether
// it has one that this generator wrote.
func generatedListPage(srcDir, pkg string) (string, bool) {
	// A hand-written page can have the same filename; use the generator's
	// header to decide whether it belongs in the generated resource registry.
	banner := []byte(tsBanner())
	crlfBanner := []byte(strings.ReplaceAll(string(banner), "\n", "\r\n"))
	header := make([]byte, len(crlfBanner))
	for _, name := range []string{"list.tsx", "list.ts"} {
		path := filepath.Join(srcDir, pkg, name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		// #nosec G304 -- list pages are under the application's frontend/src
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		n, _ := io.ReadFull(file, header)
		_ = file.Close()
		if bytes.HasPrefix(header[:n], banner) || bytes.HasPrefix(header[:n], crlfBanner) {
			return path, true
		}
	}
	return "", false
}

func renderResourcesTS(resources []ResourceName) []byte {
	var b strings.Builder
	b.WriteString(tsBanner())
	b.WriteString("\n")
	b.WriteString("// React list + create-form pages. Types come from ./api/generated\n")
	b.WriteString("// (gombit client generate / gombit dev). OpenAPI path keys use /api/v1;\n")
	b.WriteString("// createAppClient rewrites them to the live GOMBIT_API_PREFIX.\n")
	b.WriteString("// Access tokens stay in memory; this file does not use web storage.\n\n")
	b.WriteString("import type { RouteObject } from \"react-router\";\n\n")
	for _, res := range resources {
		b.WriteString("import { ")
		b.WriteString(res.TypeName)
		b.WriteString("ListPage } from \"./")
		b.WriteString(res.Package)
		b.WriteString("/list\";\n")
		b.WriteString("import { ")
		b.WriteString(res.TypeName)
		b.WriteString("FormPage } from \"./")
		b.WriteString(res.Package)
		b.WriteString("/form\";\n")
	}
	b.WriteString("\nexport type GeneratedResource = {\n")
	b.WriteString("  slug: string;\n  title: string;\n")
	b.WriteString("  listPath: string;\n  createPath: string;\n")
	b.WriteString("};\n\n")
	b.WriteString("export const generatedResources: GeneratedResource[] = [\n")
	for _, res := range resources {
		b.WriteString("  {\n")
		b.WriteString("    slug: \"" + res.Package + "\",\n")
		b.WriteString("    title: \"" + res.TypeName + "\",\n")
		b.WriteString("    listPath: \"/" + res.Kebab + "\",\n")
		b.WriteString("    createPath: \"/" + res.Kebab + "/new\",\n")
		b.WriteString("  },\n")
	}
	b.WriteString("];\n\n")
	b.WriteString("export const generatedResourceRoutes: RouteObject[] = [\n")
	for _, res := range resources {
		b.WriteString("  { path: \"" + res.Kebab + "\", element: <" + res.TypeName + "ListPage /> },\n")
		b.WriteString("  { path: \"" + res.Kebab + "/new\", element: <" + res.TypeName + "FormPage /> },\n")
	}
	b.WriteString("];\n")
	return []byte(b.String())
}

func maybeMakeMigrations(ctx context.Context, opts Options, spec renderContext, models []migrations.Model) error {
	if opts.SkipMigrations {
		return skipMigrations(opts, spec, models, "--skip-migrations set")
	}
	if opts.skipAtlas {
		return printMakemigrationsHint(opts, spec, models, "skipped in tests")
	}
	// No "Atlas not on PATH" fallback: Plan already failed closed if Atlas was
	// missing, and a silent skip here is what made the committed tree depend on
	// PATH (#300). If Atlas vanished since Plan, makeMigrations errors loudly.
	err := makeMigrations(ctx, migrations.Options{
		WorkDir:      opts.WorkDir,
		Name:         "create_" + spec.Resource.PluralSnake,
		Driver:       opts.driver,
		MigrationDir: "database/migrations",
		AtlasBinary:  opts.AtlasBin,
		Models:       models,
		Gate:         opts.MigrationGate,
		Stdout:       opts.Stdout,
		Stderr:       opts.Stderr,
	})
	if err != nil {
		return fmt.Errorf("resourcegen: makemigrations: %w", err)
	}
	return nil
}

// skipMigrations persists the loader/registry state (models.json) without running
// the Atlas SQL diff, so the tree make resource commits is identical whether or
// not Atlas is installed — the deterministic half of #300. It is reached only via
// the explicit SkipMigrations opt-in; Plan otherwise fails closed when Atlas is
// absent.
func skipMigrations(opts Options, spec renderContext, models []migrations.Model, reason string) error {
	migrationDir := filepath.Join(opts.WorkDir, "database", "migrations")
	if err := os.MkdirAll(migrationDir, 0o750); err != nil {
		return fmt.Errorf("resourcegen: create migration dir: %w", err)
	}
	registered, err := migrations.LoadRegistry(migrationDir)
	if err != nil {
		return err
	}
	if err := migrations.SaveRegistry(migrationDir, migrations.MergeModels(registered, models)); err != nil {
		return err
	}
	return printMakemigrationsHint(opts, spec, models, reason)
}

func printMakemigrationsHint(opts Options, spec renderContext, models []migrations.Model, reason string) error {
	_, err := fmt.Fprintf(
		opts.Stdout,
		"note: %s; run: gombit db makemigrations create_%s%s\n",
		reason,
		spec.Resource.PluralSnake,
		modelFlagArgs(models),
	)
	return err
}

func modelFlagArgs(models []migrations.Model) string {
	var b strings.Builder
	for _, model := range models {
		b.WriteString(" --model ")
		b.WriteString(model.ImportPath)
		b.WriteString(".")
		b.WriteString(model.TypeName)
	}
	return b.String()
}

func ensureModel(models []migrations.Model, extra migrations.Model) []migrations.Model {
	for _, model := range models {
		if model.ImportPath == extra.ImportPath && model.TypeName == extra.TypeName {
			return models
		}
	}
	return append(models, extra)
}

const envDatabaseDriver = "GOMBIT_DATABASE_DRIVER"

// databaseDriver is the driver make resource writes migration SQL for: the
// application's own, from the environment and .env, as gombit db makemigrations
// and the running app read it. gombit.yaml records what gombit new was given,
// which an app outgrows (#476).
//
// It does decide one case. With no driver set the configuration defaults to
// sqlite, as in a fresh clone that has no .env yet. When gombit.yaml says the
// app was made for another database, that default is a wrong guess, and the
// migration directory would get SQL its database cannot run.
func databaseDriver(workDir string) (config.DatabaseDriver, error) {
	lookup, err := config.LookupFromDir(workDir)
	if err != nil {
		return "", fmt.Errorf("resourcegen: read the database driver: %w", err)
	}
	cfg, err := config.LoadFromEnv(lookup)
	if err != nil {
		return "", fmt.Errorf("resourcegen: read the database driver: %w", err)
	}
	driver := cfg.Database.Driver
	if _, set := lookup(envDatabaseDriver); set {
		return driver, nil
	}
	recorded, err := recordedDatabase(workDir)
	if err != nil {
		return "", err
	}
	if recorded != "" && recorded != string(driver) {
		return "", fmt.Errorf(
			"resourcegen: %s is not set, and gombit.yaml says database: %s, so the migration would be written for the default, %s.\n\n"+
				"Set it in .env or in the environment and retry, or pass --skip-migrations to write no migration SQL",
			envDatabaseDriver, recorded, driver)
	}
	return driver, nil
}

// configuredDriver is the driver the app names, in the environment or .env, or
// else in gombit.yaml, and "" when it names none. Unlike databaseDriver it does
// not need the rest of the configuration to be valid, so it also serves a run
// that writes no SQL.
func configuredDriver(workDir string) (config.DatabaseDriver, error) {
	lookup, err := config.LookupFromDir(workDir)
	if err != nil {
		return "", fmt.Errorf("resourcegen: read the database driver: %w", err)
	}
	if driver, set := lookup(envDatabaseDriver); set {
		return config.DatabaseDriver(strings.TrimSpace(driver)), nil
	}
	recorded, err := recordedDatabase(workDir)
	return config.DatabaseDriver(recorded), err
}

// recordedDatabase is the database: line of gombit.yaml, or "" without one.
func recordedDatabase(workDir string) (string, error) {
	// #nosec G304 -- optional project file
	data, err := os.ReadFile(filepath.Join(workDir, "gombit.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("resourcegen: read gombit.yaml: %w", err)
	}
	var settings struct {
		Database string `yaml:"database"`
	}
	if err := yaml.Unmarshal(data, &settings); err != nil {
		return "", fmt.Errorf("resourcegen: parse gombit.yaml: %w", err)
	}
	return settings.Database, nil
}

func displayPath(workDir, full string) (string, error) {
	rel, err := filepath.Rel(workDir, full)
	if err != nil {
		return "", fmt.Errorf("resourcegen: relative path: %w", err)
	}
	return filepath.ToSlash(rel), nil
}

var lookPath = func(name string) (string, error) {
	return execLookPath(name)
}

var makeMigrations = migrations.MakeMigrations
