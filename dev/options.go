package dev

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gombit-dev/gombit/client"
	"github.com/gombit-dev/gombit/config"
)

const (
	// DefaultHTTPAddr is the Go API listen address when config and flags omit it.
	DefaultHTTPAddr = ":8080"
	// DefaultFrontendHost is the Vite bind host.
	DefaultFrontendHost = "127.0.0.1"
	// DefaultFrontendPort is Vite's conventional port.
	DefaultFrontendPort = 5173
	// DefaultPollInterval is how often the OpenAPI watcher fetches /openapi.json.
	DefaultPollInterval = time.Second
	// DefaultClientOut is the generated TypeScript client directory (design §23.3).
	DefaultClientOut = client.DefaultOutDir
)

// CommandFunc starts a subprocess. Tests replace this with short-lived fakes.
type CommandFunc func(name string, args ...string) *exec.Cmd

// LookPathFunc locates an executable. Tests replace this to simulate air/pnpm.
type LookPathFunc func(file string) (string, error)

// HTTPGetFunc fetches a URL. Tests replace this to stub /openapi.json.
type HTTPGetFunc func(ctx context.Context, rawURL string) ([]byte, error)

// GenerateFunc regenerates the TypeScript client from an OpenAPI document.
type GenerateFunc func(ctx context.Context, spec []byte) error

// Options configures `gombit dev`.
type Options struct {
	WorkDir string
	// HTTPAddr is the Go API listen address. Run normalises it before anything
	// is started, so its consumers — the child's GOMBIT_HTTP_ADDR and the
	// service table's origin — read the same host:port form. An Options built
	// outside Run has not been normalised; bare ports stay bare there. A value
	// Run had to rewrite is reported on Stderr, because outside dev the app
	// reads its GOMBIT_HTTP_ADDR verbatim.
	HTTPAddr     string
	APIPrefix    string
	FrontendHost string
	FrontendPort int
	ClientOut    string
	PollInterval time.Duration
	Stdout       io.Writer
	Stderr       io.Writer
	LookPath     LookPathFunc
	Command      CommandFunc
	HTTPGet      HTTPGetFunc
	Generate     GenerateFunc
	ShutdownWait time.Duration
	// AdminURL is printed in the service table when non-empty (cookie-mode
	// apps that mount the framework admin SPA). JWT apps leave this empty.
	AdminURL string
	// onCmdReady is an in-package test seam; see runProcesses. Always nil
	// outside dev's own tests.
	onCmdReady func(*exec.Cmd)
	// instance is the random id Run gives the backend; see package devinstance.
	instance string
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
		return fmt.Errorf("dev: resolve work dir: %w", err)
	}
	opts.WorkDir = abs
	if opts.HTTPAddr == "" {
		opts.HTTPAddr = DefaultHTTPAddr
	}
	// The child backend reads this value as GOMBIT_HTTP_ADDR verbatim, so the
	// normalisation validation performs has to be the value that is kept:
	// `--http 8080` means `:8080`, not a bare port the Go API cannot listen on.
	httpAddr, err := parseListenAddr(opts.HTTPAddr)
	if err != nil {
		// The source of this value is not known here: Options carries an
		// address, not where it came from. `gombit dev` validates an address
		// read from configuration as GOMBIT_HTTP_ADDR and one the flag sets as
		// --http before calling Run, so this error is for callers of Run itself.
		return fmt.Errorf("dev: API address %q is not usable: %w", opts.HTTPAddr, err)
	}
	if httpAddr != opts.HTTPAddr {
		// The rewrite is only safe here. An app started without `gombit dev`
		// reads its config address verbatim, so say what the address became and
		// where the written form would still be read — without claiming which of
		// the two this value came from: `--http 8080` is a documented form, and a
		// notice blaming .env for it sends the user to edit a file they did not
		// write (#513 review).
		_, _ = fmt.Fprintf(opts.Stderr, "gombit dev: using API address %q for %q; if it came from GOMBIT_HTTP_ADDR, write %q there — go run ./cmd/server and a deployed binary read that value verbatim\n",
			httpAddr, opts.HTTPAddr, httpAddr)
	}
	opts.HTTPAddr = httpAddr
	if opts.APIPrefix == "" {
		opts.APIPrefix = "/api/v1"
	}
	if opts.FrontendHost == "" {
		opts.FrontendHost = DefaultFrontendHost
	}
	if opts.FrontendPort == 0 {
		opts.FrontendPort = DefaultFrontendPort
	}
	if opts.ClientOut == "" {
		opts.ClientOut = DefaultClientOut
	}
	if opts.PollInterval == 0 {
		opts.PollInterval = DefaultPollInterval
	}
	if opts.ShutdownWait == 0 {
		opts.ShutdownWait = 3 * time.Second
	}
	return nil
}

// HTTPAddrProblem reports why addr cannot be the address the backend is
// handed, naming source — where the value came from ("--http" or
// GOMBIT_HTTP_ADDR) — so the error points at what the user wrote. A bare port
// is accepted: normalize turns it into ":"+port before the child sees it.
func HTTPAddrProblem(source, addr string) error {
	if strings.TrimSpace(addr) == "" {
		return fmt.Errorf("dev: %s must not be empty", source)
	}
	if _, err := parseListenAddr(addr); err != nil {
		return fmt.Errorf("dev: %s: %w", source, err)
	}
	return nil
}

// ValidateFlags reports user-facing errors for `gombit dev` flag values
// before defaults are applied.
func ValidateFlags(httpAddr string, frontendHost string, frontendPort int, poll time.Duration, clientOut string) error {
	if err := HTTPAddrProblem("--http", httpAddr); err != nil {
		return err
	}
	if strings.TrimSpace(frontendHost) == "" {
		return errors.New("dev: --frontend-host must not be empty")
	}
	if frontendPort < 1 || frontendPort > 65535 {
		return fmt.Errorf("dev: --frontend-port must be between 1 and 65535, got %d", frontendPort)
	}
	if poll <= 0 {
		return errors.New("dev: --poll must be greater than zero")
	}
	if strings.TrimSpace(clientOut) == "" {
		return errors.New("dev: --client-out must not be empty")
	}
	return nil
}

func (opts Options) validate() error {
	return ValidateFlags(opts.HTTPAddr, opts.FrontendHost, opts.FrontendPort, opts.PollInterval, opts.ClientOut)
}

// HTTPAddrFromConfig returns the listen address from cfg, or DefaultHTTPAddr.
func HTTPAddrFromConfig(cfg config.Config) string {
	addr := strings.TrimSpace(cfg.HTTP.Addr)
	if addr == "" {
		return DefaultHTTPAddr
	}
	return addr
}

// APIPrefixFromConfig returns config.API.Prefix, or D8 `/api/v1`.
func APIPrefixFromConfig(cfg config.Config) string {
	prefix := strings.TrimSuffix(strings.TrimSpace(cfg.API.Prefix), "/")
	if prefix == "" {
		return "/api/v1"
	}
	return prefix
}

// AdminURLFromConfig returns the admin SPA URL for cookie-mode apps with
// auth enabled. JWT apps and auth-disabled configs return "".
func AdminURLFromConfig(cfg config.Config, httpAddr string) string {
	if !cfg.Auth.Enabled() || cfg.Auth.EffectiveMode() != config.AuthModeCookie {
		return ""
	}
	return originFromAddr(httpAddr) + "/admin/"
}

func parseListenAddr(addr string) (hostPort string, err error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", errors.New("address must not be empty")
	}
	if !strings.Contains(addr, ":") {
		addr = ":" + addr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("invalid port %q", port)
	}
	// A port strconv.Atoi accepts is not necessarily one net.Listen accepts:
	// 99999 and -1 parse fine and fail only in the child, after the frontend is
	// already up.
	if n < 1 || n > 65535 {
		return "", fmt.Errorf("port %q must be between 1 and 65535", port)
	}
	// Return the reconstructed address rather than the input: Atoi is lenient
	// about a form the next parser is not, so `+8080` would validate here and
	// then fail in net/url, leaving the watcher with an origin it cannot fetch.
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

func originFromAddr(addr string) string {
	normalized, err := parseListenAddr(addr)
	if err != nil {
		normalized = DefaultHTTPAddr
	}
	host, port, err := net.SplitHostPort(normalized)
	if err != nil {
		return "http://127.0.0.1:8080"
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func frontendOrigin(host string, port int) string {
	display := host
	if display == "" || display == "0.0.0.0" || display == "::" || display == "[::]" {
		display = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(display, strconv.Itoa(port))
}
