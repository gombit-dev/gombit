package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gombit-dev/gombit/contract"
	"github.com/gombit-dev/gombit/internal/openapidoc"
	"github.com/spf13/cobra"
)

const (
	defaultOpenAPIURL     = "http://127.0.0.1:8080/openapi.json"
	defaultMaxOpenAPISize = 8 << 20
)

var (
	openAPIHTTPClient = &http.Client{Timeout: 30 * time.Second}
	// MaxOpenAPISize is the fetch cap for gombit openapi generate.
	MaxOpenAPISize int64 = defaultMaxOpenAPISize
)

func newOpenAPICommand(stdout io.Writer, stderr io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "openapi",
		Short: "OpenAPI document commands",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			openapiUsage(stderr)
			if len(args) == 0 {
				return errors.New("gombit openapi: subcommand is required")
			}
			return fmt.Errorf("gombit openapi: unknown subcommand %q", args[0])
		},
	})
	cmd.AddCommand(newOpenAPIGenerateCommand(stdout, stderr))
	return cmd
}

func newOpenAPIGenerateCommand(stdout io.Writer, stderr io.Writer) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "generate",
		Short: "Fetch and write the live OpenAPI 3.1 document",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 {
				return fmt.Errorf("gombit openapi generate: unexpected argument %q", args[0])
			}
			out, err := cmd.Flags().GetString("out")
			if err != nil {
				return err
			}
			rawURL, err := cmd.Flags().GetString("url")
			if err != nil {
				return err
			}
			spec, err := fetchOpenAPI(cmd.Context(), rawURL)
			if err != nil {
				return err
			}
			if err := openapidoc.Validate(spec); err != nil {
				return fmt.Errorf("gombit openapi generate: %w", err)
			}
			if err := contract.WriteOpenAPIFile(out, spec); err != nil {
				return err
			}
			_, err = fmt.Fprintf(stdout, "wrote OpenAPI document to %s\n", out)
			return err
		},
	})
	cmd.Flags().String("out", "openapi.json", "output path for the OpenAPI 3.1 document")
	cmd.Flags().String("url", defaultOpenAPIURL, "URL of the live /openapi.json document")
	return cmd
}

func fetchOpenAPI(ctx context.Context, rawURL string) ([]byte, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("gombit openapi generate: parse url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("gombit openapi generate: url scheme must be http or https")
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("gombit openapi generate: url host is required")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("gombit openapi generate: build request: %w", err)
	}
	resp, err := openAPIHTTPClient.Do(req) //nolint:gosec // URL is a user-supplied CLI flag for the local/live spec
	if err != nil {
		return nil, fmt.Errorf("gombit openapi generate: fetch %s: %w", parsed.String(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxOpenAPISize+1))
	if err != nil {
		return nil, fmt.Errorf("gombit openapi generate: read response: %w", err)
	}
	if int64(len(body)) > MaxOpenAPISize {
		return nil, fmt.Errorf("gombit openapi generate: spec exceeds 8MiB")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gombit openapi generate: GET %s: status %d", parsed.String(), resp.StatusCode)
	}
	return body, nil
}
