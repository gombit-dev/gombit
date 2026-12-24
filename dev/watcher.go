package dev

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gombit-dev/gombit/client"
	"github.com/gombit-dev/gombit/internal/devinstance"
)

// watchOpenAPI regenerates the TypeScript client when the backend's OpenAPI
// document changes. A document from a server that gombit dev did not start is
// not used: the backend is away while air rebuilds it, and another program can
// take the address then.
func watchOpenAPI(ctx context.Context, opts Options, specURL string) error {
	get := defaultHTTPGet
	if opts.HTTPGet != nil {
		get = func(ctx context.Context, rawURL string) ([]byte, string, error) {
			spec, err := opts.HTTPGet(ctx, rawURL)
			return spec, opts.instance, err
		}
	}
	generate := opts.Generate
	if generate == nil {
		generate = func(ctx context.Context, spec []byte) error {
			return generateClient(ctx, opts, spec)
		}
	}

	var lastAttempted []byte
	// An app on a framework older than the id sends none, so a document without
	// one is accepted until the backend has sent it once.
	var identified, warned bool
	ticker := time.NewTicker(opts.PollInterval)
	defer ticker.Stop()

	try := func() {
		spec, instance, err := get(ctx, specURL)
		if err != nil {
			return
		}
		if instance != opts.instance && (instance != "" || identified) {
			if !warned {
				_, _ = fmt.Fprintf(opts.Stderr, "gombit dev: %s is answered by a server that gombit dev did not start; the TypeScript client is not regenerated from it. Stop that server, or restart gombit dev with another --http address\n", specURL)
			}
			warned = true
			return
		}
		warned = false
		identified = identified || instance != ""
		if len(spec) == 0 || bytes.Equal(spec, lastAttempted) {
			return
		}

		// Remember the spec before generating so a failed generation is reported
		// once, rather than starting the same process again on every poll tick.
		lastAttempted = append([]byte(nil), spec...)
		if err := generate(ctx, spec); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gombit dev: regenerate TypeScript client: %v (will retry when the OpenAPI spec changes; restart gombit dev to retry now)\n", err)
			return
		}
	}

	try()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			try()
		}
	}
}

func generateClient(ctx context.Context, opts Options, spec []byte) error {
	const gombitDir = ".gombit"
	dir := filepath.Join(opts.WorkDir, gombitDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	specPath := filepath.Join(dir, "openapi.json")
	if err := os.WriteFile(specPath, spec, 0o600); err != nil {
		return fmt.Errorf("write spec: %w", err)
	}
	return client.Generate(ctx, client.Options{
		WorkDir:   opts.WorkDir,
		SpecPath:  filepath.Join(gombitDir, "openapi.json"),
		OutDir:    opts.ClientOut,
		APIPrefix: opts.APIPrefix,
		Stdout:    opts.Stdout,
		Stderr:    opts.Stderr,
	})
}

// specHTTPClient fetches the dev server's /openapi.json. The 2s timeout
// bounds a hung server; tests swap the transport.
var specHTTPClient = &http.Client{Timeout: 2 * time.Second}

// defaultHTTPGet returns the document and the id of the gombit dev that started
// the server, if it sent one.
func defaultHTTPGet(ctx context.Context, rawURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := specHTTPClient.Do(req) //nolint:gosec // URL is the local Go server's /openapi.json
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("GET %s: status %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) > 8<<20 {
		return nil, "", fmt.Errorf("spec exceeds 8MiB")
	}
	return body, resp.Header.Get(devinstance.Header), nil
}
