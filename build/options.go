package build

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// DefaultOut is the default --out: a target-independent stem. When --out is
	// omitted, Run appends the build target's executable suffix from the Go
	// toolchain, so a Windows target writes bin/server.exe. An explicit --out is
	// taken literally, the way go build -o takes it.
	DefaultOut = "bin/server"

	frontendPkgRel  = "frontend/package.json"
	frontendDirRel  = "frontend"
	frontendDistRel = "frontend/dist"
	staticRel       = "internal/web/static"
	embedGoRel      = "internal/web/embed.go"
	serverPkg       = "./cmd/server"
	keepName        = ".keep"
)

// CommandFunc starts a subprocess. Tests replace this with short-lived fakes.
type CommandFunc func(name string, args ...string) *exec.Cmd

// LookPathFunc locates an executable. Tests replace this to simulate npm/go.
type LookPathFunc func(file string) (string, error)

// Options configures `gombit build --embed`.
type Options struct {
	WorkDir  string
	Out      string
	Embed    bool
	DryRun   bool
	Stdout   io.Writer
	Stderr   io.Writer
	LookPath LookPathFunc
	Command  CommandFunc

	// outDefaulted records that Out was empty and took DefaultOut. Only that
	// default gains the target's executable suffix; an explicit --out never does.
	outDefaulted bool
}

// withGOEXE appends the toolchain's executable suffix to the default output.
// Explicit --out values never pass through here: rewriting them turned
// `--out bin/` into `bin/.exe` and broke the directory form go build handles.
func withGOEXE(path, goexe string) string {
	if goexe == "" {
		return path
	}
	return path + goexe
}

func (opts *Options) normalize() error {
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.LookPath == nil {
		opts.LookPath = exec.LookPath
	}
	if opts.Command == nil {
		opts.Command = exec.Command
	}
	if opts.WorkDir == "" {
		opts.WorkDir = "."
	}
	abs, err := filepath.Abs(opts.WorkDir)
	if err != nil {
		return fmt.Errorf("build: resolve work dir: %w", err)
	}
	opts.WorkDir = abs
	if strings.TrimSpace(opts.Out) == "" {
		opts.Out = DefaultOut
		opts.outDefaulted = true
	}
	return nil
}

func (opts Options) validate() error {
	if strings.TrimSpace(opts.Out) == "" {
		return errors.New("build: --out must not be empty")
	}
	if strings.Contains(opts.Out, "..") {
		return errors.New("build: --out must not contain path traversal")
	}
	return nil
}
