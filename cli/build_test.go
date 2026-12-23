package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/build"
)

func TestBuildWithoutEmbedRefusesSplitDefault(t *testing.T) {
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{"build"})
	if err == nil {
		t.Fatal("gombit build error = nil, want --embed required")
	}
	msg := err.Error()
	if !strings.Contains(msg, "--embed") {
		t.Fatalf("error = %q, want --embed", msg)
	}
	if !strings.Contains(msg, "split") {
		t.Fatalf("error = %q, want split default", msg)
	}
}

func TestBuildEmbedFalseRefuses(t *testing.T) {
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{"build", "--embed=false"})
	if err == nil {
		t.Fatal("gombit build --embed=false error = nil, want refusal")
	}
	if !strings.Contains(err.Error(), "--embed") {
		t.Fatalf("error = %q, want --embed", err)
	}
}

func TestBuildHelpDescribesEmbed(t *testing.T) {
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{"build", "--help"})
	if err != nil {
		t.Fatalf("gombit build --help: %v", err)
	}
	out := stdout.String() + stderr.String()
	for _, want := range []string{"--embed", "--out", "--dry-run", "Split", "collectstatic", "required to run this command"} {
		if !strings.Contains(out, want) {
			t.Fatalf("help missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "required for v0.1") {
		t.Fatalf("help still says required for v0.1:\n%s", out)
	}
}

func TestRootHelpListsBuild(t *testing.T) {
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{"--help"})
	if err != nil {
		t.Fatalf("gombit --help: %v", err)
	}
	out := stdout.String() + stderr.String()
	if !strings.Contains(out, "build") {
		t.Fatalf("root help missing build:\n%s", out)
	}
}

func TestRootUsageListsBuild(t *testing.T) {
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	err := ExecuteRoot(context.Background(), NewRoot(stdout, stderr), []string{})
	if err == nil {
		t.Fatal("gombit with no command: error = nil, want command required")
	}
	out := stderr.String()
	if !strings.Contains(out, "build") {
		t.Fatalf("usage missing build:\n%s", out)
	}
}

// An omitted --out must reach build.Run empty: build.Run fills DefaultOut and
// only then adds the target's executable suffix. Passing DefaultOut from the
// flag would make an omitted --out indistinguishable from an explicit one.
func TestBuildCommandLeavesOmittedOutEmpty(t *testing.T) {
	orig := RunBuild
	t.Cleanup(func() { RunBuild = orig })
	var got build.Options
	RunBuild = func(_ context.Context, opts build.Options) error {
		got = opts
		return nil
	}
	err := ExecuteRoot(context.Background(), NewRoot(new(bytes.Buffer), new(bytes.Buffer)), []string{"build", "--embed"})
	if err != nil {
		t.Fatalf("gombit build --embed: %v", err)
	}
	if got.Out != "" {
		t.Fatalf("omitted --out reached build.Run as %q, want empty so only the default takes the target suffix", got.Out)
	}
}

func TestBuildCommandPassesExplicitOutLiterally(t *testing.T) {
	orig := RunBuild
	t.Cleanup(func() { RunBuild = orig })
	var got build.Options
	RunBuild = func(_ context.Context, opts build.Options) error {
		got = opts
		return nil
	}
	err := ExecuteRoot(context.Background(), NewRoot(new(bytes.Buffer), new(bytes.Buffer)), []string{"build", "--embed", "--out", "bin/"})
	if err != nil {
		t.Fatalf("gombit build --embed --out bin/: %v", err)
	}
	if got.Out != "bin/" {
		t.Fatalf("explicit --out reached build.Run as %q, want bin/", got.Out)
	}
}
