package cmd

import (
	"bytes"
	"flag"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "update golden files")

func TestRegisterCollectors(t *testing.T) {
	getMetrics := func(t *testing.T, cfg Configuration) []string {
		t.Helper()
		logger := slog.New(slog.DiscardHandler)
		r := prometheus.NewPedanticRegistry()
		cli := &CLI{
			Version:       "test",
			Configuration: cfg,
		}
		require.NoError(t, registerCollectors(t.Context(), cli, r, logger))

		ch := make(chan *prometheus.Desc)
		go func() {
			r.Describe(ch)
			close(ch)
		}()

		var metrics []string
		for m := range ch {
			metrics = append(metrics, m.String())
		}
		slices.Sort(metrics)
		return metrics
	}
	assert.Empty(t, getMetrics(t, Configuration{}))

	metrics := getMetrics(t, Configuration{
		Transmission: TransmissionConfiguration{URL: "http://transmission"},
		Sonarr:       SonarrConfiguration{URL: "http://sonarr"},
		Radarr:       RadarrConfiguration{URL: "http://radarr"},
		Prowlarr:     ProwlarrConfiguration{URL: "http://prowlarr"},
		Plex:         PlexConfiguration{URL: "http://plex", Token: "123"},
		OpenVPN: OpenVPNConfiguration{
			Connectivity: OpenVPNConnectivityConfiguration{Proxy: "http://proxy:8080"},
			Bandwidth:    OpenVPNBandwidthConfiguration{Filename: "/data/client.status"},
		},
	})

	gp := filepath.Join("testdata", strings.ToLower(t.Name())+".golden")
	if *update {
		require.NoError(t, os.WriteFile(gp, []byte(strings.Join(metrics, "\n")), 0644))
	}
	golden, err := os.ReadFile(gp)
	require.NoError(t, err)
	want := strings.Split(string(golden), "\n")

	assert.Equal(t, want, metrics)
}

func TestParseProxy(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantErr  assert.ErrorAssertionFunc
		expected string
	}{
		{"valid proxy url", "http://proxy:8080", assert.NoError, "http://proxy:8080"},
		{"valid proxy url (no port)", "http://proxy", assert.NoError, "http://proxy"},
		{"invalid proxy url", "proxy", assert.Error, ""},
		{"invalid proxy url", "\001", assert.Error, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := parseProxy(tt.input)
			tt.wantErr(t, err)
			if err == nil {
				assert.Equal(t, tt.expected, output.String())
			}
		})
	}
}

func TestRegisterCollectors_PlexTokenFailure(t *testing.T) {
	pms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer pms.Close()

	var logs bytes.Buffer
	r := prometheus.NewPedanticRegistry()
	cli := &CLI{Configuration: Configuration{
		Plex: PlexConfiguration{URL: pms.URL},
		OpenVPN: OpenVPNConfiguration{Bandwidth: OpenVPNBandwidthConfiguration{
			Filename: "/data/client.status",
		}},
	}}
	require.NoError(t, registerCollectors(t.Context(), cli, r, slog.New(slog.NewTextHandler(&logs, nil))))
	assert.Contains(t, logs.String(), "collector=plex")
	assert.Contains(t, logs.String(), "failed to get Plex token")
	// A second registration would succeed if startup had skipped bandwidth.
	var alreadyRegistered prometheus.AlreadyRegisteredError
	collectors, err := constructors["bandwidth"](t.Context(), cli, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.Len(t, collectors, 1)
	assert.ErrorAs(t, r.Register(collectors[0]), &alreadyRegistered)
}

func TestProxyErrorOmitsCredentials(t *testing.T) {
	for _, tt := range []struct{ proxy, diagnostic string }{
		{"http://username:password@proxy:invalid-secret", "invalid port"},
		{"//username:password@proxy", "missing scheme / host"},
		{"http://username:%xy@proxy", "invalid URL escape"},
	} {
		cli := &CLI{Configuration: Configuration{OpenVPN: OpenVPNConfiguration{
			Connectivity: OpenVPNConnectivityConfiguration{Proxy: tt.proxy},
		}}}
		err := registerCollectors(t.Context(), cli, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
		require.EqualError(t, err, "failed to parse proxy URL: "+tt.diagnostic)
	}
}
