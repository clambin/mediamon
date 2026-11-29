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

type Configuration struct {
	Debug        bool                      `name:"debug" help:"Enable debug logging" env:"DEBUG"`
	Metrics      MetricsConfiguration      `embed:"" prefix:"metrics." envprefix:"METRICS."`
	Transmission TransmissionConfiguration `embed:"" prefix:"transmission." envprefix:"TRANSMISSION."`
	Sonarr       SonarrConfiguration       `embed:"" prefix:"sonarr." envprefix:"SONARR."`
	Radarr       RadarrConfiguration       `embed:"" prefix:"radarr." envprefix:"RADARR."`
	Prowlarr     ProwlarrConfiguration     `embed:"" prefix:"prowlarr." envprefix:"PROWLARR."`
	Plex         PlexConfiguration         `embed:"" prefix:"plex." envprefix:"PLEX."`
	OpenVPN      OpenVPNConfiguration      `embed:"" prefix:"openvpn." envprefix:"OPENVPN."`
}

type MetricsConfiguration struct {
	Path string `default:"/metrics" env:"PATH" help:"Prometheus scraper endpoint"`
	Addr string `default:":9090" env:"ADDR" help:"Prometheus scraper listener address"`
}

type TransmissionConfiguration struct {
	URL     string        `env:"URL" help:"Transmission client URL"`
	Timeout time.Duration `env:"TIMEOUT" default:"10s" help:"Transmission client timeout"`
}

type SonarrConfiguration struct {
	URL     string        `env:"URL" help:"Sonarr server URL"`
	APIKey  string        `name:"apikey" env:"APIKEY" help:"Sonarr API key"`
	Timeout time.Duration `env:"TIMEOUT" default:"10s" help:"Sonarr client timeout"`
}

type RadarrConfiguration struct {
	URL     string        `env:"URL" help:"Radarr server URL"`
	APIKey  string        `name:"apikey" env:"APIKEY" help:"Radarr API key"`
	Timeout time.Duration `env:"TIMEOUT" default:"10s" help:"Radarr client timeout"`
}

type ProwlarrConfiguration struct {
	URL     string        `env:"URL" help:"Prowlarr server URL"`
	APIKey  string        `name:"apikey" env:"APIKEY" help:"Prowlarr API key"`
	Timeout time.Duration `env:"TIMEOUT" default:"10s" help:"Prowlarr client timeout"`
}

type PlexConfiguration struct {
	URL      string               `env:"URL" help:"Plex server URL"`
	Token    string               `env:"TOKEN" help:"Plex server token"`
	ClientID string               `env:"CLIENTID" help:"Plex client ID"`
	Username string               `env:"USERNAME" help:"Plex username"`
	Password string               `env:"PASSWORD" help:"Plex password"`
	Timeout  time.Duration        `env:"TIMEOUT" default:"10s" help:"Plex client timeout"`
	JWT      PlexJWTConfiguration `embed:"" prefix:"jwt." envprefix:"JWT."`
}

type PlexJWTConfiguration struct {
	Enabled    bool   `name:"enable" env:"ENABLE" help:"Enable JWT authentication"`
	Path       string `env:"PATH" help:"Location of Plex token file"`
	Passphrase string `env:"PASSPHRASE" help:"Passphrase to encrypt Plex token file"`
}

type OpenVPNConfiguration struct {
	Connectivity OpenVPNConnectivityConfiguration `embed:"" prefix:"connectivity." envprefix:"CONNECTIVITY."`
	Bandwidth    OpenVPNBandwidthConfiguration    `embed:"" prefix:"bandwidth." envprefix:"BANDWIDTH."`
}

type OpenVPNConnectivityConfiguration struct {
	Proxy    string        `env:"PROXY" help:"Proxy server address"`
	Interval time.Duration `env:"INTERVAL" default:"10s" help:"How ofter to check OpenVPN connectivity"`
}

type OpenVPNBandwidthConfiguration struct {
	Filename string `env:"FILENAME" help:"Location of OpenVPN status file"`
}

type CLI struct {
	VersionFlag   kong.VersionFlag `name:"version" short:"v" help:"Print the application version and exit"`
	Version       string           `kong:"-"`
	ConfigPath    ConfigFile       `name:"config" short:"c" default:"" help:"Path to configuration file"`
	Configuration Configuration    `embed:"" envprefix:"MEDIAMON_"`

	Cmd cmd `cmd:"" default:"1" hidden:""`
}

type cmd struct{}

func (c *cmd) Run(ctx context.Context, cli *CLI) error {
	logger := c.logger(cli.Configuration)
	logger.Info("Starting mediamon", slog.String("version", cli.Version))

	if err := registerCollectors(ctx, cli, prometheus.DefaultRegisterer, logger); err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.Handle(cli.Configuration.Metrics.Path, promhttp.Handler())
	server := &http.Server{Addr: cli.Configuration.Metrics.Addr, Handler: mux}
	served := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		served <- err
	}()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := server.Shutdown(shutdownCtx)
		if err != nil {
			_ = server.Close()
		}
		return errors.Join(err, <-served)
	}
}

func (c *cmd) logger(cfg Configuration) *slog.Logger {
	var opts *slog.HandlerOptions
	if cfg.Debug {
		opts = &slog.HandlerOptions{Level: slog.LevelDebug}
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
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
		coll, err := transmission.NewCollector(httpClient, cli.Configuration.Transmission.URL, logger.With(slog.String("collector", "transmission")))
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
		coll, err := xxxarr.NewSonarrCollector(cli.Configuration.Sonarr.URL, cli.Configuration.Sonarr.APIKey, httpClient, logger.With(slog.String("collector", "sonarr")))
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
		coll, err := xxxarr.NewRadarrCollector(cli.Configuration.Radarr.URL, cli.Configuration.Radarr.APIKey, httpClient, logger.With(slog.String("collector", "radarr")))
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
		coll, err := prowlarr.New(cli.Configuration.Prowlarr.URL, cli.Configuration.Prowlarr.APIKey, httpClient, logger.With(slog.String("collector", "prowlarr")))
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
		coll, err := plex.NewCollector(cli.Configuration.Plex.URL, plexConfiguration, httpClient, logger.With(slog.String("collector", "plex")))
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
			bandwidth.NewCollector(cli.Configuration.OpenVPN.Bandwidth.Filename, logger.With(slog.String("collector", "bandwidth"))),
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
			logger.With(slog.String("collector", "connectivity")),
		)), nil
	},
}

func registerCollectors(ctx context.Context, cli *CLI, r prometheus.Registerer, logger *slog.Logger) error {
	for name, c := range constructors {
		collectors, err := c(ctx, cli, logger)
		if err != nil {
			if name == "plex" {
				logger.Error("failed to initialize collector", "collector", name, "err", err)
				continue
			}
			return err
		}
		if collectors != nil {
			logger.Info("added collector", slog.String("name", name))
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
