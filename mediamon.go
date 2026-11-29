package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"
	kongyaml "github.com/alecthomas/kong-yaml"
	"github.com/clambin/mediamon/v2/internal/cmd"
)

var version = "(devel)"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cli := cmd.CLI{Version: version}
	kctx := kong.Parse(&cli,
		kong.Name("mediamon"),
		kong.Configuration(cmd.EnvFirst(cmd.Dotted(kongyaml.Loader))),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.Vars{"version": version},
	)
	kctx.FatalIfErrorf(kctx.Run(ctx, &cli))
}
