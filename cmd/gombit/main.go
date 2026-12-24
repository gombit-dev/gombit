package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/gombit-dev/gombit/cli"
)

func main() {
	ctx, stop := cli.SignalContext(context.Background())
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(cli.ExitCode(err))
	}
}

func run(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) error {
	return cli.Execute(ctx, args, stdout, stderr)
}
