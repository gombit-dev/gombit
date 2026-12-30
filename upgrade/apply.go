package upgrade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gombit-dev/gombit/internal/atomicfile"
	"github.com/gombit-dev/gombit/internal/procgroup"
)

// Applied is what ApplyDependencies did: the plan it carried out, the go
// commands it ran for it, and the lines of go.mod and go.sum they changed.
type Applied struct {
	// Plan is the plan the dependency changes came from. Its automatic and
	// manual changes are not applied: they are still to do.
	Plan Plan `json:"plan"`
	// Commands are the go commands run, in order, with their output.
	Commands []GoCommand `json:"commands"`
	// GoMod and GoSum are the lines the commands removed and added.
	GoMod FileChange `json:"go_mod"`
	GoSum FileChange `json:"go_sum"`
	// FollowUp are steps the dependency change leaves to the developer
	// before the app builds again, such as refreshing a vendor directory.
	FollowUp []string `json:"follow_up"`
	// MigrationRequired is whether the upgrade is not complete until the
	// application migrates its database for the framework-schema changes
	// (Plan.Schema.Steps). ApplyDependencies never runs a migration.
	MigrationRequired bool `json:"migration_required"`
}

// GoCommand is one go command run for an upgrade.
type GoCommand struct {
	// Args are its arguments, after "go".
	Args []string `json:"args"`
	// Output is what it printed (stdout and stderr).
	Output string `json:"output,omitempty"`
}

// FileChange is the lines a file lost and gained, each in file order.
type FileChange struct {
	Removed []string `json:"removed"`
	Added   []string `json:"added"`
}

// GoCommandError is a go command that failed while applying an upgrade:
// its arguments, its error, and everything it printed, unedited. The
// upgrade restores go.mod and go.sum before returning it.
type GoCommandError struct {
	Args   []string
	Output string
	Err    error
}

func (e *GoCommandError) Error() string {
	msg := fmt.Sprintf("go %s: %v", strings.Join(e.Args, " "), e.Err)
	if out := strings.TrimSpace(e.Output); out != "" {
		msg += "\n" + out
	}
	return msg
}

func (e *GoCommandError) Unwrap() error { return e.Err }

// ErrNoTarget: applying an upgrade needs its target named, never a
// default.
var ErrNoTarget = errors.New("upgrade: name the target release to apply an upgrade to (--to)")

// runGo runs the go command in dir. Indirected for tests.
var runGo = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...) // #nosec G204 -- the go command, with arguments built from the plan (module paths and versions the manifest validated)
	cmd.Dir = dir
	return procgroup.CombinedOutput(ctx, cmd)
}

// ApplyDependencies upgrades the framework dependency of the application in
// workDir to the release to, as PlanUpgrade plans it: it changes go.mod and
// go.sum with the go command, and nothing else. Each replace the plan names
// is edited first (go mod edit -dropreplace, or -replace), so that the
// require then resolves to the target (go get MODULE@to), and last the
// packages that the app imports are resolved against it, with their tests (go
// get -t MODULE@to ./...): go get MODULE@to alone does not record the modules
// and sums those packages need. The go command does the resolution, so the
// result is Go's own, deterministic for the same module sources; Applied
// reports every command and changed line.
//
// It refuses what PlanUpgrade refuses, and to must be given. A go command
// that fails is reported with its full output (GoCommandError), never
// summarized, and so is a result whose build is not the target release;
// either way go.mod and go.sum are restored to the bytes they had. An app that
// imports a package no module has with the target (a release can remove one)
// is upgraded all the same, since its code can only change after that:
// FollowUp names the packages. The plan's automatic and manual changes are
// left to do.
func ApplyDependencies(ctx context.Context, workDir string, m *Manifest, to string) (Applied, error) {
	return ApplyDependenciesWith(ctx, workDir, m, to, PlanOptions{})
}

// ApplyDependenciesWith is ApplyDependencies with the plan's options: the
// plan, the framework-schema analysis included, is made before anything
// is changed.
func ApplyDependenciesWith(ctx context.Context, workDir string, m *Manifest, to string, opts PlanOptions) (Applied, error) {
	if to == "" {
		return Applied{}, ErrNoTarget
	}
	plan, err := PlanUpgradeWith(workDir, m, to, opts)
	if err != nil {
		return Applied{}, err
	}
	applied := Applied{Plan: plan, Commands: []GoCommand{}, FollowUp: []string{}, MigrationRequired: plan.Schema.MigrationRequired()}
	if plan.Current == plan.Target {
		return applied, nil
	}
	goMod := filepath.Join(workDir, "go.mod")
	goSum := filepath.Join(workDir, "go.sum")
	before, err := snapshotFiles(goMod, goSum)
	if err != nil {
		return Applied{}, err
	}
	fail := func(cause error) (Applied, error) {
		if restoreErr := before.restore(); restoreErr != nil {
			return applied, fmt.Errorf("%w\n(restoring go.mod and go.sum failed too: %v)", cause, restoreErr)
		}
		return applied, fmt.Errorf("%w\n(go.mod and go.sum are restored)", cause)
	}
	for _, args := range dependencyCommands(plan) {
		out, err := runGo(ctx, workDir, args...)
		applied.Commands = append(applied.Commands, GoCommand{Args: args, Output: string(out)})
		if err != nil {
			return fail(&GoCommandError{Args: args, Output: string(out), Err: err})
		}
	}
	args := resolveCommand(plan)
	out, err := runGo(ctx, workDir, args...)
	applied.Commands = append(applied.Commands, GoCommand{Args: args, Output: string(out)})
	if err != nil {
		cause := &GoCommandError{Args: args, Output: string(out), Err: err}
		missing := missingPackages(ctx, workDir)
		if len(missing) == 0 {
			return fail(cause)
		}
		// go get changes nothing when it fails, so go.mod has the target.
		applied.FollowUp = append(applied.FollowUp, fmt.Sprintf("the app does not build yet: with %s no module it requires has %s; change the imports (or generate the package, if it is the app's own), then run `go mod tidy`", plan.Target, strings.Join(missing, ", ")))
	}
	after, err := Detect(workDir)
	if err != nil {
		return fail(fmt.Errorf("upgrade: after the go commands: %w", err))
	}
	if after.Framework.Version != plan.Target {
		return fail(fmt.Errorf("upgrade: after the go commands the app builds against %q, not %s; go.mod has another directive deciding it", after.Framework.Version, plan.Target))
	}
	now, err := snapshotFiles(goMod, goSum)
	if err != nil {
		// The upgrade is done, but cannot be reported: not done, then.
		return fail(err)
	}
	applied.GoMod = lineChange(before.data[0], now.data[0])
	applied.GoSum = lineChange(before.data[1], now.data[1])
	// go get does not touch a vendor directory, and the go command builds
	// from it (-mod=vendor is the default when a top-level vendor/ is there,
	// with modules.txt or not: a missing one is just as stale), so it must be
	// refreshed before the app builds again. That rewrites the whole tree,
	// which is the developer's call, not this command's.
	if info, err := os.Stat(filepath.Join(workDir, "vendor")); err == nil && info.IsDir() {
		applied.FollowUp = append(applied.FollowUp, "vendor/ still holds the old modules: run `go mod vendor` before building")
	}
	return applied, nil
}

// dependencyCommands are the go commands carrying out plan's dependency
// changes: the replace edits, then go get of the target, which moves the
// require. Each, like resolveCommand, is pinned to the module's own
// go.mod (and so go.sum): an inherited -modfile (GOFLAGS, or go env -w)
// would make it write an alternate .mod and .sum that the snapshot, the
// verification and the rollback never see. go mod edit takes the file as
// its argument; go get takes -modfile, which the command line sets over
// GOFLAGS.
func dependencyCommands(plan Plan) [][]string {
	var cmds [][]string
	for _, d := range plan.Dependencies {
		if d.Directive != "replace" {
			continue
		}
		old := d.Module
		if d.ForVersion != "" {
			old += "@" + d.ForVersion
		}
		if d.To == "" {
			cmds = append(cmds, []string{"mod", "edit", "-dropreplace=" + old, "go.mod"})
		} else {
			cmds = append(cmds, []string{"mod", "edit", "-replace=" + old + "=" + d.Module + "@" + d.To, "go.mod"})
		}
	}
	return append(cmds, []string{"get", "-modfile=go.mod", FrameworkModulePath + "@" + plan.Target})
}

// resolveCommand is the go command recording what the app's own packages and
// tests need with the target. It names the target again, so that Go cannot
// move the framework to a newer release to find a package.
func resolveCommand(plan Plan) []string {
	return []string{"get", "-modfile=go.mod", "-t", FrameworkModulePath + "@" + plan.Target, "./..."}
}

// missingPackages are the packages the app in dir imports, tests included,
// that no module it requires has; none when that cannot be told. It asks go
// list, which with -mod=readonly changes nothing and looks no package up: go
// get's own error depends on what it finds in newer releases, so it can be
// about their Go version, say, and not name the package.
func missingPackages(ctx context.Context, dir string) []string {
	out, err := runGo(ctx, dir, "list", "-modfile=go.mod", "-mod=readonly", "-e", "-test", "-deps",
		"-f", `{{with .Error}}{{printf "%s\t%q" $.ImportPath .Err}}{{end}}`, "./...")
	if err != nil {
		return nil
	}
	var missing []string
	for _, line := range splitLines(out) {
		path, msg, ok := strings.Cut(line, "\t")
		if ok && (strings.Contains(msg, "cannot find module providing package") ||
			strings.Contains(msg, "no required module provides package") ||
			strings.Contains(msg, "is not in std")) {
			missing = append(missing, path)
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}

// fileSnapshot is the bytes of some files (nil for one that does not exist).
type fileSnapshot struct {
	paths []string
	data  [][]byte
	modes []os.FileMode
}

func snapshotFiles(paths ...string) (fileSnapshot, error) {
	f := fileSnapshot{paths: paths}
	for _, p := range paths {
		data, err := os.ReadFile(p) // #nosec G304 -- the app's go.mod and go.sum
		mode := os.FileMode(0o644)
		switch {
		case errors.Is(err, os.ErrNotExist):
			data = nil
		case err != nil:
			return fileSnapshot{}, fmt.Errorf("upgrade: read %s: %w", p, err)
		default:
			if info, err := os.Stat(p); err == nil {
				mode = info.Mode().Perm()
			}
		}
		f.data = append(f.data, data)
		f.modes = append(f.modes, mode)
	}
	return f, nil
}

// restore puts every file back as it was, removing one that did not exist.
func (f fileSnapshot) restore() error {
	var errs []error
	for i, path := range f.paths {
		p, err := linkTarget(path)
		if err != nil {
			if f.data[i] != nil || !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if f.data[i] == nil {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if err := atomicfile.Write(p, f.data[i], f.modes[i], atomicfile.AllowNonAtomic()); !atomicfile.Committed(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// linkTarget is the file to replace so that writing path goes through it when it
// is a symlink, and the link stays: atomicfile renames a new file over the path
// it gets. A path that is no symlink, or does not exist, is itself.
func linkTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && info.Mode()&os.ModeSymlink == 0) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

// lineChange is the lines of before that after lost and the lines it
// gained, counting repeats, each in file order.
func lineChange(before, after []byte) FileChange {
	count := func(data []byte) map[string]int {
		n := map[string]int{}
		for _, l := range splitLines(data) {
			n[l]++
		}
		return n
	}
	inBefore, inAfter := count(before), count(after)
	c := FileChange{Removed: []string{}, Added: []string{}}
	for _, l := range splitLines(before) {
		if inAfter[l] > 0 {
			inAfter[l]--
			continue
		}
		c.Removed = append(c.Removed, l)
	}
	for _, l := range splitLines(after) {
		if inBefore[l] > 0 {
			inBefore[l]--
			continue
		}
		c.Added = append(c.Added, l)
	}
	return c
}

func splitLines(data []byte) []string {
	var lines []string
	for _, l := range bytes.Split(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("\n")) {
		if s := strings.TrimSpace(string(l)); s != "" {
			lines = append(lines, string(l))
		}
	}
	return lines
}

// Render writes what the upgrade did, and what is still to do.
func (a Applied) Render(w io.Writer) error {
	var b strings.Builder
	p := a.Plan
	if p.Current == p.Target {
		fmt.Fprintf(&b, "Already at %s: nothing to upgrade.\n", p.Target)
		_, err := io.WriteString(w, b.String())
		return err
	}
	fmt.Fprintf(&b, "Gombit upgrade %s -> %s\n\nDependency changes:\n", p.Current, p.Target)
	p.renderDependencies(&b)
	b.WriteString("\nGo commands run:\n")
	for _, c := range a.Commands {
		fmt.Fprintf(&b, "  go %s\n", strings.Join(c.Args, " "))
	}
	b.WriteString("\ngo.mod:\n")
	for _, l := range a.GoMod.Removed {
		fmt.Fprintf(&b, "  - %s\n", strings.TrimSpace(l))
	}
	for _, l := range a.GoMod.Added {
		fmt.Fprintf(&b, "  + %s\n", strings.TrimSpace(l))
	}
	fmt.Fprintf(&b, "go.sum: %d line(s) added, %d removed\n", len(a.GoSum.Added), len(a.GoSum.Removed))
	for _, f := range a.FollowUp {
		fmt.Fprintf(&b, "\nNext: %s.\n", f)
	}
	if p.Schema.MigrationRequired() {
		b.WriteString("\nNot complete yet: the framework schema changed, so the database needs a migration the application generates, reviews and applies (the steps are below). No migration was run.\n")
	}
	b.WriteString("\nReview them with `git diff go.mod go.sum`. Still to do (not applied):\n")
	p.renderToDo(&b)
	_, err := io.WriteString(w, b.String())
	return err
}
