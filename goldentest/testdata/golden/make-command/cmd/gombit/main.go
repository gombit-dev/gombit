package main

import (
	"context"
	"fmt"
	"os"

	"github.com/gombit-dev/gombit/cli"

	"github.com/example/demo/internal/commands"
	"github.com/example/demo/internal/product"
)

func main() {
	ctx, stop := cli.SignalContext(context.Background())
	defer stop()

	root := cli.NewRoot(os.Stdout, os.Stderr)
	product.RegisterCommands(root)
	commands.RegisterCommands(root)
	if err := cli.ExecuteRoot(ctx, root, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(cli.ExitCode(err))
	}
}
