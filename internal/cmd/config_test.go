package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	kongyaml "github.com/alecthomas/kong-yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testConfig struct {
	Config ConfigFile `name:"config" short:"c" default:"${config}"`
	Debug  bool       `env:"TEST_DEBUG"`
	Group  struct {
		Value   string        `env:"VALUE" default:"default"`
		Timeout time.Duration `env:"TIMEOUT" default:"10s"`
	} `embed:"" prefix:"group." envprefix:"TEST_GROUP_"`
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func parse(t *testing.T, loader kong.ConfigurationLoader, defaultConfig string, args ...string) (testConfig, error) {
	t.Helper()
	var cfg testConfig
	parser, err := kong.New(&cfg,
		kong.Configuration(loader),
		kong.Vars{"config": defaultConfig},
		kong.Exit(func(int) { t.Fatal("unexpected exit") }),
	)
	require.NoError(t, err)
	_, err = parser.Parse(args)
	return cfg, err
}

const testYAML = `
debug: true
group:
  value: from-file
`

func TestConfigFile(t *testing.T) {
	loader := Dotted(kongyaml.Loader)
	valid := writeConfig(t, testYAML)
	invalid := writeConfig(t, "debug: [")
	missing := filepath.Join(t.TempDir(), "missing.yaml")

	tests := []struct {
		name          string
		defaultConfig string
		args          []string
		wantErr       assert.ErrorAssertionFunc
		wantDebug     bool
		wantValue     string
	}{
		{"flag", missing, []string{"-c", valid}, assert.NoError, true, "from-file"},
		{"long flag", missing, []string{"--config=" + valid}, assert.NoError, true, "from-file"},
		{"default path", valid, nil, assert.NoError, true, "from-file"},
		{"missing file", missing, nil, assert.NoError, false, "default"},
		{"missing file on command line", valid, []string{"-c", missing}, assert.NoError, false, "default"},
		{"invalid file", missing, []string{"-c", invalid}, assert.Error, false, ""},
		{"flag overrides file", missing, []string{"-c", valid, "--group.value=from-flag"}, assert.NoError, true, "from-flag"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := parse(t, loader, tt.defaultConfig, tt.args...)
			tt.wantErr(t, err)
			if err != nil {
				return
			}
			assert.Equal(t, tt.wantDebug, cfg.Debug)
			assert.Equal(t, tt.wantValue, cfg.Group.Value)
			assert.Equal(t, 10*time.Second, cfg.Group.Timeout)
		})
	}
}

func TestEnvFirst(t *testing.T) {
	path := writeConfig(t, testYAML)
	loader := EnvFirst(Dotted(kongyaml.Loader))

	t.Run("file without env", func(t *testing.T) {
		cfg, err := parse(t, loader, path)
		require.NoError(t, err)
		assert.True(t, cfg.Debug)
		assert.Equal(t, "from-file", cfg.Group.Value)
	})

	t.Run("env overrides file", func(t *testing.T) {
		t.Setenv("TEST_GROUP_VALUE", "from-env")
		t.Setenv("TEST_DEBUG", "false")
		cfg, err := parse(t, loader, path)
		require.NoError(t, err)
		assert.False(t, cfg.Debug)
		assert.Equal(t, "from-env", cfg.Group.Value)
	})

	t.Run("flag overrides env", func(t *testing.T) {
		t.Setenv("TEST_GROUP_VALUE", "from-env")
		cfg, err := parse(t, loader, path, "--group.value=from-flag")
		require.NoError(t, err)
		assert.Equal(t, "from-flag", cfg.Group.Value)
	})

	t.Run("without EnvFirst, file overrides env", func(t *testing.T) {
		t.Setenv("TEST_GROUP_VALUE", "from-env")
		cfg, err := parse(t, Dotted(kongyaml.Loader), path)
		require.NoError(t, err)
		assert.Equal(t, "from-file", cfg.Group.Value)
	})

	t.Run("loader error", func(t *testing.T) {
		_, err := parse(t, loader, writeConfig(t, "debug: ["))
		assert.Error(t, err)
	})
}

func TestDotted(t *testing.T) {
	path := writeConfig(t, testYAML)

	t.Run("nested keys", func(t *testing.T) {
		cfg, err := parse(t, Dotted(kongyaml.Loader), path)
		require.NoError(t, err)
		assert.True(t, cfg.Debug)
		assert.Equal(t, "from-file", cfg.Group.Value)
	})

	t.Run("without Dotted, nested keys are ignored", func(t *testing.T) {
		cfg, err := parse(t, kongyaml.Loader, path)
		require.NoError(t, err)
		assert.True(t, cfg.Debug)
		assert.Equal(t, "default", cfg.Group.Value)
	})

	t.Run("loader error", func(t *testing.T) {
		_, err := parse(t, Dotted(kongyaml.Loader), writeConfig(t, "debug: ["))
		assert.Error(t, err)
	})
}

func TestCLI_ConfigFile(t *testing.T) {
	path := writeConfig(t, `
debug: true
metrics:
  addr: ":1234"
transmission:
  url: http://transmission:9091
sonarr:
  apikey: sonarr-key
radarr:
  apikey: radarr-key
prowlarr:
  apikey: prowlarr-key
plex:
  url: http://plex:32400
  jwt:
    enable: true
    path: storage.enc
    passphrase: test-passphrase
openvpn:
  connectivity:
    interval: 1m
`)
	var cli CLI
	parser, err := kong.New(&cli,
		kong.Configuration(EnvFirst(Dotted(kongyaml.Loader))),
		kong.Vars{"version": "test"},
	)
	require.NoError(t, err)
	_, err = parser.Parse([]string{"-c", path})
	require.NoError(t, err)

	assert.True(t, cli.Configuration.Debug)
	assert.Equal(t, ":1234", cli.Configuration.Metrics.Addr)
	assert.Equal(t, "/metrics", cli.Configuration.Metrics.Path)
	assert.Equal(t, "http://transmission:9091", cli.Configuration.Transmission.URL)
	assert.Equal(t, "sonarr-key", cli.Configuration.Sonarr.APIKey)
	assert.Equal(t, "radarr-key", cli.Configuration.Radarr.APIKey)
	assert.Equal(t, "prowlarr-key", cli.Configuration.Prowlarr.APIKey)
	assert.Equal(t, "http://plex:32400", cli.Configuration.Plex.URL)
	assert.True(t, cli.Configuration.Plex.JWT.Enabled)
	assert.Equal(t, "storage.enc", cli.Configuration.Plex.JWT.Path)
	assert.Equal(t, "test-passphrase", cli.Configuration.Plex.JWT.Passphrase)
	assert.Equal(t, time.Minute, cli.Configuration.OpenVPN.Connectivity.Interval)
}

func TestCLI_PlexJWTEnv(t *testing.T) {
	t.Setenv("MEDIAMON_PLEX.JWT.ENABLE", "true")
	var cli CLI
	parser, err := kong.New(&cli, kong.Configuration(EnvFirst(Dotted(kongyaml.Loader))))
	require.NoError(t, err)
	_, err = parser.Parse([]string{"--config=" + writeConfig(t, "plex: {jwt: {enable: false}}")})
	require.NoError(t, err)
	assert.True(t, cli.Configuration.Plex.JWT.Enabled)
}
