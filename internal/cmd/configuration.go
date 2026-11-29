package cmd

import "time"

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
