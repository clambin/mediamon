package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"codeberg.org/clambin/go-common/httputils"
	"github.com/alecthomas/kong"
	"github.com/clambin/mediamon/v2/internal/collectors/bandwidth"
	"github.com/clambin/mediamon/v2/internal/collectors/connectivity"
	"github.com/clambin/mediamon/v2/internal/collectors/plex"
	"github.com/clambin/mediamon/v2/internal/collectors/prowlarr"
	"github.com/clambin/mediamon/v2/internal/collectors/transmission"
	"github.com/clambin/mediamon/v2/internal/collectors/xxxarr"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type CLI struct {
	VersionFlag   kong.VersionFlag `name:"version" short:"v" help:"Print the application version and exit"`
	Version       string           `kong:"-"`
	ConfigPath    kong.ConfigFlag  `name:"config" short:"c" default:"/etc/mediamon/config.yaml" help:"Path to configuration file"`
	Configuration Configuration    `embed:"" envprefix:"MEDIAMON_"`
}

func (c *CLI) Run(ctx context.Context) error {
	// create logger
	var opts *slog.HandlerOptions
	if c.Configuration.Debug {
		opts = &slog.HandlerOptions{Level: slog.LevelDebug}
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, opts))
	logger.Info("Starting mediamon", slog.String("version", c.Version))

	// create and register all required collectors
	if err := registerCollectors(ctx, c, prometheus.DefaultRegisterer, logger); err != nil {
		return err
	}

	// run the Prometheus scrape server
	mux := http.NewServeMux()
	mux.Handle(c.Configuration.Metrics.Path, promhttp.Handler())
	server := http.Server{Addr: c.Configuration.Metrics.Addr, Handler: mux}
	err := httputils.RunServer(ctx, &server)
	if err != nil {
		logger.Error("Failed to start Prometheus scrape server", "err", err)
	}
	return err
}

func instrumentedHttpClient(application string, roundTripper http.RoundTripper, timeout time.Duration) (*http.Client, []prometheus.Collector) {
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   "mediamon",
		Subsystem:   "http",
		Name:        "requests_total",
		Help:        "total number of http requests",
		ConstLabels: prometheus.Labels{"application": application},
	}, []string{"method", "code"})
	latency := prometheus.NewSummaryVec(prometheus.SummaryOpts{
		Namespace:   "mediamon",
		Subsystem:   "http",
		Name:        "request_duration_seconds",
		Help:        "duration of http requests",
		ConstLabels: prometheus.Labels{"application": application},
	}, []string{"method", "code"})

	client := http.Client{
		Timeout: cmp.Or(timeout, 10*time.Second),
		Transport: promhttp.InstrumentRoundTripperCounter(counter,
			promhttp.InstrumentRoundTripperDuration(latency,
				cmp.Or(roundTripper, http.DefaultTransport),
			),
		),
	}
	return &client, []prometheus.Collector{counter, latency}
}

type constructor func(ctx context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error)

var constructors = map[string]constructor{
	// Transmission
	"transmission": func(_ context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.Transmission.URL == "" {
			return nil, nil
		}
		httpClient, collectors := instrumentedHttpClient("transmission", nil, cli.Configuration.Transmission.Timeout)
		coll, err := transmission.NewCollector(httpClient, cli.Configuration.Transmission.URL, logger)
		if err != nil {
			return nil, err
		}
		return append(collectors, coll), nil

	},
	// Sonarr
	"sonarr": func(_ context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.Sonarr.URL == "" {
			return nil, nil
		}
		httpClient, collectors := instrumentedHttpClient("sonarr", nil, cli.Configuration.Sonarr.Timeout)
		coll, err := xxxarr.NewSonarrCollector(cli.Configuration.Sonarr.URL, cli.Configuration.Sonarr.APIKey, httpClient, logger)
		if err != nil {
			return nil, err
		}
		return append(collectors, coll), nil
	},
	// Radarr
	"radarr": func(_ context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.Radarr.URL == "" {
			return nil, nil
		}
		httpClient, collectors := instrumentedHttpClient("radarr", nil, cli.Configuration.Radarr.Timeout)
		coll, err := xxxarr.NewRadarrCollector(cli.Configuration.Radarr.URL, cli.Configuration.Radarr.APIKey, httpClient, logger)
		if err != nil {
			return nil, err
		}
		return append(collectors, coll), nil
	},
	// Prowlarr
	"prowlarr": func(_ context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.Prowlarr.URL == "" {
			return nil, nil
		}
		httpClient, collectors := instrumentedHttpClient("prowlarr", nil, cli.Configuration.Prowlarr.Timeout)
		coll, err := prowlarr.New(cli.Configuration.Prowlarr.URL, cli.Configuration.Prowlarr.APIKey, httpClient, logger)
		if err != nil {
			return nil, err
		}
		return append(collectors, coll), nil
	},
	// Plex
	"plex": func(_ context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.Plex.URL == "" {
			return nil, nil
		}
		httpClient, collectors := instrumentedHttpClient("plex", nil, cli.Configuration.Plex.Timeout)
		plexConfiguration := plex.Config{
			Token:         cli.Configuration.Plex.Token,
			UserName:      cli.Configuration.Plex.Username,
			Password:      cli.Configuration.Plex.Password,
			ClientID:      cli.Configuration.Plex.ClientID,
			JWTLocation:   cli.Configuration.Plex.JWT.Path,
			JWTPassphrase: cli.Configuration.Plex.JWT.Passphrase,
			Version:       cli.Version,
			UseJWT:        cli.Configuration.Plex.JWT.Enabled,
		}
		coll, err := plex.NewCollector(cli.Configuration.Plex.URL, plexConfiguration, httpClient, logger)
		if err != nil {
			return nil, err
		}
		return append(collectors, coll), nil

	},
	// OpenVPN Bandwidth
	"bandwidth": func(ctx context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.OpenVPN.Bandwidth.Filename == "" {
			return nil, nil
		}
		return []prometheus.Collector{
			bandwidth.NewCollector(cli.Configuration.OpenVPN.Bandwidth.Filename, logger),
		}, nil
	},
	// OpenVPN Connectivity
	"connectivity": func(_ context.Context, cli *CLI, logger *slog.Logger) ([]prometheus.Collector, error) {
		if cli.Configuration.OpenVPN.Connectivity.Proxy == "" {
			return nil, nil
		}
		proxy, err := parseProxy(cli.Configuration.OpenVPN.Connectivity.Proxy)
		if err != nil {
			return nil, fmt.Errorf("failed to parse proxy URL: %w", err)
		}
		httpClient, collectors := instrumentedHttpClient("connectivity", &http.Transport{Proxy: http.ProxyURL(proxy)}, 10*time.Second)
		return append(collectors, connectivity.NewCollector(
			httpClient,
			cli.Configuration.OpenVPN.Connectivity.Interval,
			logger,
		)), nil
	},
}

func registerCollectors(ctx context.Context, cli *CLI, r prometheus.Registerer, logger *slog.Logger) error {
	for name, c := range constructors {
		l := logger.With(slog.String("collector", name))
		collectors, err := c(ctx, cli, l)
		if err != nil {
			l.Error("failed to initialize collector", "err", err)
			return err
		}
		if collectors != nil {
			l.Info("added collector")
			r.MustRegister(collectors...)
		}
	}
	return nil
}

func parseProxy(proxyURL string) (*url.URL, error) {
	proxy, err := url.Parse(proxyURL)
	if err != nil {
		// Both url.Error and its underlying error can contain pieces of the URL.
		var escape url.EscapeError
		var host url.InvalidHostError
		var parseErr *url.Error
		switch {
		case errors.As(err, &escape):
			return nil, errors.New("invalid URL escape")
		case errors.As(err, &host):
			return nil, errors.New("invalid host")
		case errors.As(err, &parseErr) && strings.HasPrefix(parseErr.Err.Error(), "invalid port "):
			return nil, errors.New("invalid port")
		default:
			return nil, errors.New("invalid URL syntax")
		}
	}
	if proxy.Scheme == "" || proxy.Host == "" {
		return nil, fmt.Errorf("missing scheme / host")
	}
	return proxy, nil
}
