package cmd

import (
	"io"
	"os"
	"strings"

	"github.com/alecthomas/kong"
)

// EnvFirst wraps a kong configuration loader, so that environment variables take precedence over the configuration file.
//
// kong applies environment variables together with the defaults, i.e. before it consults resolvers,
// so a value in the configuration file would otherwise override the environment.
func EnvFirst(loader kong.ConfigurationLoader) kong.ConfigurationLoader {
	return func(r io.Reader) (kong.Resolver, error) {
		resolver, err := loader(r)
		if err != nil {
			return nil, err
		}
		return kong.ResolverFunc(func(ctx *kong.Context, parent *kong.Path, flag *kong.Flag) (any, error) {
			for _, env := range flag.Envs {
				if _, ok := os.LookupEnv(env); ok {
					return nil, nil
				}
			}
			return resolver.Resolve(ctx, parent, flag)
		}), nil
	}
}

func Dotted(loader kong.ConfigurationLoader) kong.ConfigurationLoader {
	return func(r io.Reader) (kong.Resolver, error) {
		resolver, err := loader(r)
		if err != nil {
			return nil, err
		}
		return kong.ResolverFunc(func(ctx *kong.Context, parent *kong.Path, flag *kong.Flag) (any, error) {
			f, v := *flag, *flag.Value
			v.Name = strings.ReplaceAll(v.Name, ".", "-")
			f.Value = &v
			return resolver.Resolve(ctx, parent, &f)
		}), nil
	}
}
