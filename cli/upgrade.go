package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gombit-dev/gombit/client"
	"github.com/gombit-dev/gombit/upgrade"
	"github.com/gombit-dev/gombit/upgrade/contractcheck"
)

func newUpgradeCommand(stdout io.Writer, stderr io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade the framework dependency (--to), plan it (--dry-run), and upgrade tooling",
		Long: `Plan upgrading the application to a framework release, from the
compatibility manifest built into this gombit, without changing anything:

  gombit upgrade --dry-run [--to vX.Y.Z] [--dir .] [--json]

The plan reports the current and target versions, the dependency change,
the automatic changes the app needs, every manual action with what to do,
the breaking changes, and the framework schema changes (auth tables,
storage claims) with the migration steps they need for this app. --to selects the target (default: the newest
release this gombit knows). A version the manifest does not list, or an app
whose baseline names no framework release (a go.work, a local checkout, a
fork), fails with the reason. It never prompts, so it runs in CI as is.

Apply the plan's dependency changes:

  gombit upgrade --to vX.Y.Z [--dir .] [--json]

It edits the replaces of the framework the plan names (go mod edit), then
runs go get github.com/gombit-dev/gombit@vX.Y.Z, and the same with -t and
./... for what the app's packages and tests need, prints every go command and
the go.mod and go.sum lines they changed, and leaves them for review. An
import that the target no longer has is reported as the next step. A go
command that fails is shown with its full output, and go.mod and go.sum are
restored. The plan's automatic and manual changes are printed as still to
do: they are not applied. No migration is run: when the framework's tables
change, it says the upgrade is not complete until the listed migration
steps are done. --to is required here: nothing is applied to a
default target.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				upgradeUsage(stderr)
				return fmt.Errorf("gombit upgrade: unknown subcommand %q", args[0])
			}
			flags := cmd.Flags()
			dryRun, _ := flags.GetBool("dry-run")
			to, _ := flags.GetString("to")
			dir, _ := flags.GetString("dir")
			asJSON, _ := flags.GetBool("json")
			migrationDir, _ := flags.GetString("migrations")
			switch {
			case dryRun:
				return runUpgradePlan(stdout, dir, migrationDir, to, asJSON)
			case to != "":
				return runUpgradeApply(cmd.Context(), stdout, dir, migrationDir, to, asJSON)
			default:
				upgradeUsage(stderr)
				return errors.New("gombit upgrade: --to (apply) or --dry-run (plan) or a subcommand is required")
			}
		},
	})
	cmd.Flags().Bool("dry-run", false, "plan the upgrade and print it; change nothing")
	cmd.Flags().String("to", "", "target framework release: applied without --dry-run; with it, planned (default: the newest release this gombit knows)")
	cmd.Flags().String("dir", ".", "application directory (go.mod and gombit.yaml)")
	cmd.Flags().Bool("json", false, "print the plan as JSON")
	cmd.Flags().String("migrations", "database/migrations", "the app's migration directory (its model registry), relative to --dir, as gombit db --dir")
	cmd.AddCommand(newUpgradeBaselineCommand(stdout))
	cmd.AddCommand(newUpgradeCheckCommand(stdout))
	cmd.AddCommand(newUpgradeConfigCommand(stdout))
	cmd.AddCommand(newUpgradeContractCommand(stdout, stderr))
	cmd.AddCommand(newUpgradeFixCommand(stdout, stderr))
	cmd.AddCommand(newUpgradeNotesCommand(stdout))
	return cmd
}

func newUpgradeBaselineCommand(stdout io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "baseline",
		Short: "Show the app's upgrade baseline (framework and scaffold versions)",
		Long: `Show the application's upgrade baseline: the framework version it builds
against (read from go.mod) and the scaffold conventions it was generated
with (recorded in gombit.yaml by gombit new).

An app generated before upgrade metadata existed records none; its scaffold
version is detected as 0. --write records that in gombit.yaml (appending the
metadata block, and changing nothing else), so later upgrades start from an
explicit baseline. Nothing is written without --write.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := cmd.Flags().GetString("dir")
			if err != nil {
				return err
			}
			asJSON, err := cmd.Flags().GetBool("json")
			if err != nil {
				return err
			}
			write, err := cmd.Flags().GetBool("write")
			if err != nil {
				return err
			}
			return runUpgradeBaseline(stdout, dir, asJSON, write)
		},
	})
	cmd.Flags().String("dir", ".", "application directory (go.mod and gombit.yaml)")
	cmd.Flags().Bool("json", false, "print the baseline as JSON")
	cmd.Flags().Bool("write", false, "record a detected baseline in gombit.yaml (apps without upgrade metadata)")
	return cmd
}

func runUpgradeBaseline(stdout io.Writer, dir string, asJSON, write bool) error {
	var (
		b     upgrade.Baseline
		wrote bool
		err   error
	)
	if write {
		b, wrote, err = upgrade.RecordBaseline(dir)
	} else {
		b, err = upgrade.Detect(dir)
	}
	if err != nil && !wrote {
		return fmt.Errorf("gombit upgrade baseline: %w", err)
	}
	// An error after gombit.yaml changed (not synced to disk): report what is
	// now in the file, then fail with it.
	if err := printBaseline(stdout, b, asJSON, write, wrote); err != nil {
		return err
	}
	if err != nil {
		return fmt.Errorf("gombit upgrade baseline: %w", err)
	}
	return nil
}

// printBaseline writes the baseline, as text or JSON.
func printBaseline(stdout io.Writer, b upgrade.Baseline, asJSON, write, wrote bool) error {
	var err error
	if asJSON {
		out := struct {
			upgrade.Baseline
			// Written is whether --write recorded the baseline (only with --write).
			Written *bool `json:"written,omitempty"`
		}{Baseline: b}
		if write {
			out.Written = &wrote
		}
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fmt.Errorf("gombit upgrade baseline: %w", err)
		}
		_, err = fmt.Fprintf(stdout, "%s\n", data)
		return err
	}
	if err := printFramework(stdout, b.Framework); err != nil {
		return err
	}
	switch {
	case wrote:
		_, err = fmt.Fprintf(stdout, "Scaffold:  %d (recorded in %s now, metadata format %d)\n", b.Scaffold, upgrade.ProjectFile, b.Metadata)
	case b.Recorded:
		_, err = fmt.Fprintf(stdout, "Scaffold:  %d (recorded in %s, metadata format %d)\n", b.Scaffold, upgrade.ProjectFile, b.Metadata)
	default:
		_, err = fmt.Fprintf(stdout, "Scaffold:  0 (no upgrade metadata in %s: generated before it existed)\n"+
			"           Run gombit upgrade baseline --write to record it.\n", upgrade.ProjectFile)
	}
	return err
}

func newUpgradeNotesCommand(stdout io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "notes",
		Short: "Print upgrade notes from the compatibility manifest",
		Long: `Print the upgrade notes of framework releases, from the compatibility
manifest built into this gombit: each release's upgrade-relevant changes,
classified as manual, automatic, or informational, breaking ones marked.
The release notes and docs/upgrade-notes.md are rendered from the same
manifest.

With no flags, every release the manifest covers, newest first. --release
prints one release (or "unreleased"). --from (and --to, by default the
newest release this gombit knows) prints the releases an upgrade moves
across; a version the manifest does not list fails, rather than guessing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			release, _ := flags.GetString("release")
			from, _ := flags.GetString("from")
			to, _ := flags.GetString("to")
			asJSON, _ := flags.GetBool("json")
			gate, _ := flags.GetBool("release-gate")
			if gate {
				if release == "" {
					return errors.New("gombit upgrade notes: --release-gate needs --release")
				}
				m, err := upgrade.LoadManifest()
				if err != nil {
					return fmt.Errorf("gombit upgrade notes: %w", err)
				}
				if err := m.CheckRelease(release); err != nil {
					return fmt.Errorf("gombit upgrade notes: %w", err)
				}
			}
			return runUpgradeNotes(stdout, release, from, to, asJSON)
		},
	})
	cmd.Flags().String("release", "", `one release's notes (a version, or "unreleased")`)
	cmd.Flags().String("from", "", "the notes of an upgrade from this version")
	cmd.Flags().String("to", "", "with --from: the target version (default: the newest release this gombit knows)")
	cmd.Flags().Bool("json", false, "print the releases and their classified changes as JSON")
	// The release workflow's gate for a stable tag (docs/releasing.md): the
	// manifest must be closed at --release (Manifest.CheckRelease).
	cmd.Flags().Bool("release-gate", false, "fail unless the manifest is ready to ship as the --release stable tag")
	_ = cmd.Flags().MarkHidden("release-gate")
	return cmd
}

func runUpgradeNotes(stdout io.Writer, release, from, to string, asJSON bool) error {
	m, err := upgrade.LoadManifest()
	if err != nil {
		return fmt.Errorf("gombit upgrade notes: %w", err)
	}
	var releases []upgrade.Release
	switch {
	case release != "" && (from != "" || to != ""):
		return errors.New("gombit upgrade notes: --release cannot be combined with --from/--to")
	case to != "" && from == "":
		return errors.New("gombit upgrade notes: --to needs --from")
	case release != "":
		r, err := m.Release(release)
		if err != nil {
			return fmt.Errorf("gombit upgrade notes: %w", err)
		}
		releases = []upgrade.Release{r}
	case from != "":
		if to == "" {
			to = m.Latest()
		}
		if releases, err = m.Path(from, to); err != nil {
			return fmt.Errorf("gombit upgrade notes: %w", err)
		}
	default:
		releases = slices.Clone(m.Releases)
		slices.Reverse(releases)
	}
	if asJSON {
		data, err := json.MarshalIndent(struct {
			Releases       []upgrade.Release      `json:"releases"`
			Classification upgrade.Classification `json:"classification"`
		}{releases, upgrade.Classify(releases)}, "", "  ")
		if err != nil {
			return fmt.Errorf("gombit upgrade notes: %w", err)
		}
		_, err = fmt.Fprintf(stdout, "%s\n", data)
		return err
	}
	if len(releases) == 0 {
		_, err = fmt.Fprintf(stdout, "%s is already %s: no releases to move across.\n", from, to)
		return err
	}
	return m.RenderNotes(stdout, releases)
}

// printFramework writes the Framework line of the baseline.
func printFramework(stdout io.Writer, fw upgrade.Framework) error {
	var replaced string
	if r := fw.Replace; r != nil {
		replaced = r.Path
		if r.Version != "" {
			replaced += " " + r.Version
		}
	}
	var err error
	switch {
	case fw.Workspace != "":
		_, err = fmt.Fprintf(stdout, "Framework: %s, decided by the workspace %s (go.mod requires %s; with GOWORK=off the app builds from go.mod alone)\n", fw.Module, fw.Workspace, fw.Required)
	case fw.Local:
		_, err = fmt.Fprintf(stdout, "Framework: %s, replaced by the local directory %s (no published version)\n", fw.Module, replaced)
	case fw.Version == "":
		_, err = fmt.Fprintf(stdout, "Framework: %s, replaced by another module, %s (not a framework release)\n", fw.Module, replaced)
	case fw.Replace != nil:
		_, err = fmt.Fprintf(stdout, "Framework: %s %s (go.mod; replaced by %s)\n", fw.Module, fw.Version, replaced)
	default:
		_, err = fmt.Fprintf(stdout, "Framework: %s %s (go.mod)\n", fw.Module, fw.Version)
	}
	return err
}

// runUpgradePlan prints the plan for upgrading the app in dir to to.
func runUpgradePlan(stdout io.Writer, dir, migrationDir, to string, asJSON bool) error {
	m, err := upgrade.LoadManifest()
	if err != nil {
		return fmt.Errorf("gombit upgrade: %w", err)
	}
	plan, err := upgrade.PlanUpgradeWith(dir, m, to, upgrade.PlanOptions{MigrationDir: migrationDir})
	if err != nil {
		return fmt.Errorf("gombit upgrade: %w", err)
	}
	if asJSON {
		data, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return fmt.Errorf("gombit upgrade: %w", err)
		}
		_, err = fmt.Fprintf(stdout, "%s\n", data)
		return err
	}
	return plan.Render(stdout)
}

// runUpgradeApply applies the dependency changes of upgrading the app in
// dir to to, and prints what it did and what is still to do.
func runUpgradeApply(ctx context.Context, stdout io.Writer, dir, migrationDir, to string, asJSON bool) error {
	m, err := upgrade.LoadManifest()
	if err != nil {
		return fmt.Errorf("gombit upgrade: %w", err)
	}
	// The plan, the registry read included, is made before go.mod changes.
	applied, err := upgrade.ApplyDependenciesWith(ctx, dir, m, to, upgrade.PlanOptions{MigrationDir: migrationDir})
	if err != nil {
		return fmt.Errorf("gombit upgrade: %w", err)
	}
	if asJSON {
		data, err := json.MarshalIndent(applied, "", "  ")
		if err != nil {
			return fmt.Errorf("gombit upgrade: %w", err)
		}
		_, err = fmt.Fprintf(stdout, "%s\n", data)
		return err
	}
	return applied.Render(stdout)
}

func newUpgradeCheckCommand(stdout io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "check",
		Short: "Report uses of deprecated framework APIs",
		Long: `Report every use, in the application, of a framework API marked deprecated
(a "Deprecated:" paragraph in its doc comment, the Go convention): file,
line and column, the symbol, and what to use instead. Uses are found from
type information (go/packages, go/types), not by matching text, in every
package of the app, tests included. The app must type-check.

Files the current build excludes (build constraints) cannot be checked.
Those that name a deprecated API are listed: rerun with their GOOS, GOARCH
or tags, for example GOFLAGS=-tags=integration. For a file with
//go:build ignore that does not work: replace the names listed.

It exits 1 when it finds a use or lists such a file, so a CI job can gate on
it. --json prints only the uses; the files are then in the error.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, _ := cmd.Flags().GetString("dir")
			asJSON, _ := cmd.Flags().GetBool("json")
			return runUpgradeCheck(cmd.Context(), stdout, dir, asJSON)
		},
	})
	cmd.Flags().String("dir", ".", "application directory")
	cmd.Flags().Bool("json", false, "print the uses as JSON")
	return cmd
}

// runUpgradeCheck reports the app's uses of deprecated framework APIs, and
// fails when there are any, or may be in a file the build excludes.
func runUpgradeCheck(ctx context.Context, stdout io.Writer, dir string, asJSON bool) error {
	report, err := upgrade.CheckDeprecated(ctx, dir)
	if err != nil {
		return fmt.Errorf("gombit upgrade check: %w", err)
	}
	if asJSON {
		uses := report.Uses
		if uses == nil {
			uses = []upgrade.DeprecatedUse{}
		}
		data, err := json.MarshalIndent(uses, "", "  ")
		if err != nil {
			return fmt.Errorf("gombit upgrade check: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
			return err
		}
	} else if err := report.Render(stdout); err != nil {
		return err
	}
	var found []string
	if n := len(report.Uses); n > 0 {
		found = append(found, fmt.Sprintf("%d use(s) of deprecated framework APIs", n))
	}
	if n := len(report.Unchecked); n > 0 {
		names := make([]string, n)
		for i, f := range report.Unchecked {
			names[i] = f.File
		}
		found = append(found, fmt.Sprintf("%d file(s) not checked, excluded by build constraints: %s", n, strings.Join(names, ", ")))
	}
	if len(found) > 0 {
		return errors.New("gombit upgrade check: " + strings.Join(found, "; "))
	}
	return nil
}

func newUpgradeConfigCommand(stdout io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "config",
		Short: "Report the upgrade's configuration changes; --write upgrades .env templates",
		Long: `Report what an upgrade's configuration changes mean for the application:
each variable the releases between the app's framework version (or --from)
and the target (--to, default the newest release this gombit knows) rename,
remove, re-default, newly require or newly refuse values of, by category
(renamed, default changed, action required, security review), with the
environment files that set it and what to do.

It reads the app's .env and .env.* files and never prints a value from
them: from a file that is not a template (.env, .env.production), only the
names it sets are read. Every rename and removal is reported even when no
file sets the variable (a deployment's environment is set elsewhere), and
every change marked security-sensitive is a security review.

--write upgrades the templates (.env.example, .env.*.example, .sample,
.template, .dist): a renamed variable is renamed where a template sets or
documents it, a removed one commented out, each with a note; nothing else
in the file changes, and a file that is not a template is never written.
Running it again changes nothing.

It exits 1 while any change needs action or review, so a CI job sees it.
--from analyzes from a release other than the app's (after gombit upgrade
--to has already moved go.mod).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			dir, _ := flags.GetString("dir")
			from, _ := flags.GetString("from")
			to, _ := flags.GetString("to")
			write, _ := flags.GetBool("write")
			asJSON, _ := flags.GetBool("json")
			return runUpgradeConfig(stdout, dir, from, to, write, asJSON)
		},
	})
	cmd.Flags().String("dir", ".", "application directory")
	cmd.Flags().String("from", "", "release to analyze from (default: the framework version the app builds against)")
	cmd.Flags().String("to", "", "target release (default: the newest release this gombit knows)")
	cmd.Flags().Bool("write", false, "upgrade the environment templates (.env.example and the like); never .env")
	cmd.Flags().Bool("json", false, "print the report as JSON")
	return cmd
}

// upgradeConfigResult is gombit upgrade config --json.
type upgradeConfigResult struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Written []string `json:"written"`
	upgrade.ConfigReport
}

// upgradeConfigManifest is the manifest gombit upgrade config reads (a
// test replaces it).
var upgradeConfigManifest = upgrade.LoadManifest

func runUpgradeConfig(stdout io.Writer, dir, from, to string, write, asJSON bool) error {
	m, err := upgradeConfigManifest()
	if err != nil {
		return fmt.Errorf("gombit upgrade config: %w", err)
	}
	if to == "" {
		to = m.Latest()
	}
	var releases []upgrade.Release
	if from != "" {
		releases, err = m.Path(from, to)
	} else {
		var b upgrade.Baseline
		if b, err = upgrade.Detect(dir); err == nil {
			from = b.Framework.Version
			releases, err = m.PathFrom(b.Framework, to)
		}
	}
	if err != nil {
		return fmt.Errorf("gombit upgrade config: %w", err)
	}
	res := upgradeConfigResult{From: from, To: to, Written: []string{}}
	if write {
		written, err := upgrade.WriteConfigTemplates(dir, releases)
		res.Written = append(res.Written, written...)
		if err != nil {
			if len(written) > 0 { // say what did change before the failure
				_, _ = fmt.Fprintf(stdout, "Upgraded templates before the failure: %s\n", strings.Join(written, ", "))
			}
			return fmt.Errorf("gombit upgrade config: %w", err)
		}
	}
	if res.ConfigReport, err = upgrade.AnalyzeConfig(dir, releases); err != nil {
		return fmt.Errorf("gombit upgrade config: %w", err)
	}
	if asJSON {
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return fmt.Errorf("gombit upgrade config: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
			return err
		}
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "Upgrade %s -> %s\n", from, to)
		if write {
			if len(res.Written) == 0 {
				b.WriteString("No template needed upgrading.\n")
			} else {
				fmt.Fprintf(&b, "Upgraded templates: %s\n", strings.Join(res.Written, ", "))
			}
		}
		if _, err := io.WriteString(stdout, b.String()); err != nil {
			return err
		}
		if err := res.Render(stdout); err != nil {
			return err
		}
	}
	if res.NeedsAction() {
		return errors.New("gombit upgrade config: configuration changes need action or review")
	}
	return nil
}

func newUpgradeContractCommand(stdout, stderr io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "contract",
		Short: "Report stale generated contract artifacts; --write regenerates them",
		Long: `Report whether the application's generated contract artifacts are what
generation produces now, as an upgrade can change it: run it after
gombit upgrade --to. Each check is the one the existing drift gates make,
so it agrees with them:

  resources  the generator-owned *.gen.go files, rendered as gombit
             generate --check renders them, inside the app's module (so
             with the framework version its go.mod requires)
  openapi    the committed OpenAPI document, against the running app's
             (--url); unchecked without it, since the app derives it
  client     the generated TypeScript client (frontend/src/api/generated),
             regenerated as gombit client generate does from the --url
             document or the committed one, through npx openapi-typescript

--write regenerates what is stale with that same generation: gombit
generate, the live document, gombit client generate. It writes only
generator-owned files: never a resource's hooks file, nor a file of the
client directory gombit did not generate (that is reported, not
overwritten).

While the resource files are not current, the checks against --url are
unchecked: the running app was built from them, so rebuild and restart it,
then rerun. --write never writes the document or the client from it then.

It exits 1 while anything is left stale. An artifact it could not check is
reported with the reason and does not fail it (without --url the document
is always unchecked); --strict fails on it too. A CI gate runs it with
--strict and --url, against an app built from the committed resources.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			dir, _ := flags.GetString("dir")
			rawURL, _ := flags.GetString("url")
			spec, _ := flags.GetString("spec")
			out, _ := flags.GetString("out")
			write, _ := flags.GetBool("write")
			npx, _ := flags.GetString("npx")
			asJSON, _ := flags.GetBool("json")
			strict, _ := flags.GetBool("strict")
			apiPrefix, err := clientAPIPrefix(dir)
			if err != nil {
				return fmt.Errorf("gombit upgrade contract: %w", err)
			}
			opts := contractcheck.Options{SpecPath: spec, OutDir: out, APIPrefix: apiPrefix, Write: write, NPXBinary: npx, Stderr: stderr}
			if rawURL != "" {
				live, err := fetchOpenAPI(cmd.Context(), rawURL)
				if err != nil {
					return fmt.Errorf("gombit upgrade contract: %w", err)
				}
				opts.LiveSpec = live
			}
			report, err := contractcheck.Check(cmd.Context(), dir, opts)
			if err != nil {
				return fmt.Errorf("gombit upgrade contract: %w", err)
			}
			if asJSON {
				data, err := json.MarshalIndent(report, "", "  ")
				if err != nil {
					return fmt.Errorf("gombit upgrade contract: %w", err)
				}
				if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
					return err
				}
			} else if err := report.Render(stdout); err != nil {
				return err
			}
			switch {
			case report.Stale():
				return errors.New("gombit upgrade contract: generated contract artifacts are stale")
			case strict && report.Unchecked():
				return errors.New("gombit upgrade contract: some generated contract artifacts could not be checked (--strict)")
			}
			return nil
		},
	})
	cmd.Flags().String("dir", ".", "application directory")
	cmd.Flags().String("url", "", "the running app's OpenAPI document (e.g. http://127.0.0.1:8080/openapi.json), to check the committed one and generate the client from")
	cmd.Flags().String("spec", client.DefaultSpecPath, "committed OpenAPI document, relative to --dir")
	cmd.Flags().String("out", client.DefaultOutDir, "generated TypeScript client directory, relative to --dir")
	cmd.Flags().Bool("write", false, "regenerate stale artifacts (generator-owned files only)")
	cmd.Flags().String("npx", "npx", "npx binary used to run openapi-typescript")
	cmd.Flags().Bool("json", false, "print the report as JSON")
	cmd.Flags().Bool("strict", false, "also exit 1 when an artifact could not be checked (for a CI gate)")
	return cmd
}

// upgradeCodemods are the codemods gombit upgrade fix runs (a test
// replaces them).
var upgradeCodemods = upgrade.Codemods

func newUpgradeFixCommand(stdout, stderr io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "fix",
		Short: "Rewrite uses of changed framework APIs (codemods): print the patch, or --write it",
		Long: `Run the framework's codemods on the application: mechanical rewrites of
its uses of framework APIs a release renamed, moved or reshaped. Uses are
found from type information (go/packages, go/types) in every package of
the app, tests included, and rewritten in the syntax tree, never as text;
changed files are printed gofmt-formatted. The app must type-check, and so
must the rewrite: the codemods run in passes on their own output (one may
rewrite another's) until a pass changes nothing, and that pass type-checks
the rewritten app before anything is proposed.

By default it writes nothing: it prints the rewrite as a unified diff on
stdout, for review (gombit upgrade fix > upgrade.patch, then git apply
upgrade.patch), and the summary on stderr.

  gombit upgrade fix [--dir .] [--only id,...]          print the patch
  gombit upgrade fix --patch upgrade.patch              write it to a file
  gombit upgrade fix --write                            rewrite the files

--patch always writes the file, empty when there is nothing to rewrite.
--write rewrites the files in place, each atomically, and writes nothing
when a file no longer holds exactly the bytes the codemods parsed (it is
a check, not a lock). Running it again changes nothing.
A use a codemod cannot rewrite safely (the new name would not resolve to
the new API there, a generated file, an embedded field) is left unchanged
and listed, and the command exits 1 so a CI job sees it. Files excluded by
build constraints are not type-checked, so not rewritten: those that
mention a codemod's API are listed (rerun with their GOOS, GOARCH or tags),
found by walking the tree as ./... does, so a directory whose every file
is excluded is covered too.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			dir, _ := flags.GetString("dir")
			only, _ := flags.GetStringSlice("only")
			write, _ := flags.GetBool("write")
			patchFile, _ := flags.GetString("patch")
			asJSON, _ := flags.GetBool("json")
			return runUpgradeFix(cmd.Context(), stdout, stderr, upgradeFixOptions{dir: dir, only: only, write: write, patchFile: patchFile, asJSON: asJSON})
		},
	})
	cmd.Flags().String("dir", ".", "application directory")
	cmd.Flags().StringSlice("only", nil, "run only these codemods (by ID)")
	cmd.Flags().Bool("write", false, "rewrite the files in place instead of printing the patch")
	cmd.Flags().String("patch", "", "write the patch to this file instead of stdout")
	cmd.Flags().Bool("json", false, "print the result (patch included) as JSON")
	return cmd
}

type upgradeFixOptions struct {
	dir       string
	only      []string
	write     bool
	patchFile string
	asJSON    bool
}

// upgradeFixResult is gombit upgrade fix --json.
type upgradeFixResult struct {
	Codemods  []string          `json:"codemods"`
	Files     []string          `json:"files"`
	Patch     string            `json:"patch"`
	Written   []string          `json:"written"`
	Left      []upgrade.LeftUse `json:"left"`
	Unchecked []string          `json:"unchecked"`
}

func runUpgradeFix(ctx context.Context, stdout, stderr io.Writer, o upgradeFixOptions) error {
	if o.write && o.patchFile != "" {
		return errors.New("gombit upgrade fix: --write or --patch, not both")
	}
	all := upgradeCodemods()
	mods := all
	if len(o.only) > 0 {
		mods = nil
		for _, id := range o.only {
			i := slices.IndexFunc(all, func(c upgrade.Codemod) bool { return c.ID == id })
			if i < 0 {
				return fmt.Errorf("gombit upgrade fix: no codemod %q in this gombit", id)
			}
			mods = append(mods, all[i])
		}
	}
	res := upgradeFixResult{Codemods: []string{}, Files: []string{}, Written: []string{}, Left: []upgrade.LeftUse{}, Unchecked: []string{}}
	for _, c := range mods {
		res.Codemods = append(res.Codemods, c.ID)
	}
	summary := stderr
	if o.asJSON || o.write || o.patchFile != "" {
		summary = stdout
	}
	// No codemods is an empty fix, through the same output: --patch still
	// empties its file.
	fix := &upgrade.Fix{}
	if len(mods) > 0 {
		var err error
		if fix, err = upgrade.RunCodemods(ctx, o.dir, mods); err != nil {
			return fmt.Errorf("gombit upgrade fix: %w", err)
		}
	}
	for _, f := range fix.Files {
		res.Files = append(res.Files, f.Path)
	}
	res.Patch = fix.Patch()
	res.Left = append(res.Left, fix.Left...)
	res.Unchecked = append(res.Unchecked, fix.Unchecked...)
	var writeErr error
	switch {
	case o.write:
		res.Written, writeErr = fix.Write()
		if res.Written == nil {
			res.Written = []string{}
		}
	case o.patchFile != "":
		// Always written, empty when there is nothing to rewrite: the file
		// never holds an earlier run's patch.
		// #nosec G306 -- a patch for the developer to review, not a secret
		if err := os.WriteFile(o.patchFile, []byte(res.Patch), 0o644); err != nil {
			return fmt.Errorf("gombit upgrade fix: %w", err)
		}
	case !o.asJSON:
		if _, err := io.WriteString(stdout, res.Patch); err != nil {
			return err
		}
	}
	if o.asJSON {
		if err := printFixJSON(stdout, res); err != nil {
			return err
		}
	} else if err := renderFix(summary, o, res); err != nil {
		return err
	}
	if writeErr != nil {
		return fmt.Errorf("gombit upgrade fix: %w", writeErr)
	}
	if len(res.Left) > 0 {
		return fmt.Errorf("gombit upgrade fix: %d use(s) left to change by hand", len(res.Left))
	}
	return nil
}

func printFixJSON(stdout io.Writer, res upgradeFixResult) error {
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return fmt.Errorf("gombit upgrade fix: %w", err)
	}
	_, err = fmt.Fprintf(stdout, "%s\n", data)
	return err
}

// renderFix is the summary of a gombit upgrade fix run.
func renderFix(w io.Writer, o upgradeFixOptions, res upgradeFixResult) error {
	var b strings.Builder
	if len(res.Codemods) == 0 {
		b.WriteString("No codemods: this gombit ships none. gombit upgrade check lists the deprecated APIs to change by hand.\n")
	}
	switch {
	case len(res.Codemods) == 0 && o.patchFile != "":
		fmt.Fprintf(&b, "%s is empty.\n", o.patchFile)
	case len(res.Codemods) == 0:
	case len(res.Files) == 0 && o.patchFile != "":
		fmt.Fprintf(&b, "Nothing to rewrite; %s is empty.\n", o.patchFile)
	case len(res.Files) == 0:
		b.WriteString("Nothing to rewrite.\n")
	case o.write:
		fmt.Fprintf(&b, "Rewrote %d of %d file(s):\n", len(res.Written), len(res.Files))
		for _, f := range res.Written {
			fmt.Fprintf(&b, "  %s\n", f)
		}
	case o.patchFile != "":
		fmt.Fprintf(&b, "Wrote the patch for %d file(s) to %s; nothing else was changed. Review it, then: git apply %s\n", len(res.Files), o.patchFile, o.patchFile)
	default:
		fmt.Fprintf(&b, "The patch above rewrites %d file(s); nothing was changed. Review it, then apply it (git apply) or rerun with --write.\n", len(res.Files))
	}
	if len(res.Left) > 0 {
		fmt.Fprintf(&b, "Left for you to change: %d\n", len(res.Left))
		for _, l := range res.Left {
			fmt.Fprintf(&b, "  %s:%d:%d: %s (%s)\n      %s\n", l.File, l.Line, l.Column, l.Symbol, l.Codemod, l.Reason)
		}
	}
	if len(res.Unchecked) > 0 {
		b.WriteString("Not checked (excluded by build constraints; rerun with their GOOS, GOARCH or tags):\n")
		for _, f := range res.Unchecked {
			fmt.Fprintf(&b, "  %s\n", f)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func upgradeUsage(stderr io.Writer) {
	_, _ = fmt.Fprintln(stderr, "Usage: gombit upgrade --to vX.Y.Z [--dir .] [--json]")
	_, _ = fmt.Fprintln(stderr, "       gombit upgrade --dry-run [--to vX.Y.Z] [--dir .] [--json]")
	_, _ = fmt.Fprintln(stderr, "       gombit upgrade <subcommand>")
	_, _ = fmt.Fprintln(stderr, "  baseline    Show (or record) the app's upgrade baseline")
	_, _ = fmt.Fprintln(stderr, "  check       Report uses of deprecated framework APIs")
	_, _ = fmt.Fprintln(stderr, "  config      Report the upgrade's configuration changes; --write upgrades .env templates")
	_, _ = fmt.Fprintln(stderr, "  contract    Report stale generated contract artifacts; --write regenerates them")
	_, _ = fmt.Fprintln(stderr, "  fix         Rewrite uses of changed framework APIs (codemods): print the patch, or --write it")
	_, _ = fmt.Fprintln(stderr, "  notes       Print upgrade notes from the compatibility manifest")
}
