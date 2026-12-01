package build

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// DefaultOut is the server binary path when --out is omitted on non-Windows
	// targets. Prefer DefaultOutPath when the resolved Windows name matters.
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
}

// DefaultOutPath is the default --out for the current build target: bin/server
// on non-Windows, bin/server.exe when GOOS (or the host OS) is windows.
func DefaultOutPath() string {
	return withWindowsExe(DefaultOut)
}

// targetGOOS is the go build target OS: GOOS when set, otherwise the host.
func targetGOOS() string {
	if v := strings.TrimSpace(os.Getenv("GOOS")); v != "" {
		return v
	}
	return runtime.GOOS
}

// withWindowsExe appends .exe when the target is Windows and path has no
// extension. go build only adds .exe when -o names a directory, never a file.
func withWindowsExe(path string) string {
	if targetGOOS() != "windows" {
		return path
	}
	if filepath.Ext(path) != "" {
		return path
	}
	return path + ".exe"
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
	}
	opts.Out = withWindowsExe(opts.Out)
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
