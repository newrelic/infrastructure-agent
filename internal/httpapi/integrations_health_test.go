// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//nolint:noctx // test requests to a local httptest server need no cancellation
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/health"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/testhelp/testemit"
	networkHelpers "github.com/newrelic/infrastructure-agent/pkg/helpers/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	redisConfigPath   = "/etc/newrelic-infra/integrations.d/redis-config.yml"
	mysqlConfigPath   = "/etc/newrelic-infra/integrations.d/mysql-config.yml"
	windowsConfigPath = `C:\Program Files\New Relic\newrelic-infra\integrations.d\flex-config.yml`

	statusRunning = "running"

	requestTimeout = 5 * time.Second
)

func newTestHealthRegistry() *health.InMemoryRegistry {
	registry := health.NewInMemoryRegistry()

	registry.Record(health.Key{Path: redisConfigPath, Index: "0", Generation: 0}, health.Entry{
		Healthy: true, Status: statusRunning, LastError: "", StartTimeUnixNano: 100, StatusTimeUnixNano: 200,
	})
	registry.Record(health.Key{Path: redisConfigPath, Index: "1", Generation: 0}, health.Entry{
		Healthy: false, Status: "failed", LastError: "connection refused", StartTimeUnixNano: 100, StatusTimeUnixNano: 300,
	})
	registry.Record(health.Key{Path: mysqlConfigPath, Index: "0", Generation: 0}, health.Entry{
		Healthy: true, Status: statusRunning, LastError: "", StartTimeUnixNano: 110, StatusTimeUnixNano: 210,
	})
	registry.Record(health.Key{Path: windowsConfigPath, Index: "0", Generation: 0}, health.Entry{
		Healthy: true, Status: statusRunning, LastError: "", StartTimeUnixNano: 120, StatusTimeUnixNano: 220,
	})

	return registry
}

// newHealthRouter returns the status router of a server with the integrations health enabled on registry.
func newHealthRouter(t *testing.T, registry *health.InMemoryRegistry) http.Handler {
	t.Helper()

	srv, err := NewServer(&noopReporter{}, &testemit.RecordEmitter{})
	require.NoError(t, err)

	srv.EnableIntegrationsHealth(registry)

	return srv.statusRouter()
}

func getIntegrationsHealth(t *testing.T, router http.Handler, query url.Values) *httptest.ResponseRecorder {
	t.Helper()

	target := statusHealthIntegrationsAPIPath
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))

	return rec
}

func TestIntegrationsHealth_ListAll(t *testing.T) {
	t.Parallel()

	registry := newTestHealthRegistry()
	rec := getIntegrationsHealth(t, newHealthRouter(t, registry), nil)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=UTF-8", rec.Header().Get("Content-Type"))

	var got map[string]map[string]health.Entry
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, registry.ListAll(), got)
	assert.Len(t, got, 3, "one key per config file")
}

// The wire shape is part of the API contract: path -> index -> entry, with these exact field names.
func TestIntegrationsHealth_ListAll_WireShape(t *testing.T) {
	t.Parallel()

	registry := health.NewInMemoryRegistry()
	registry.Record(health.Key{Path: redisConfigPath, Index: "1", Generation: 0}, health.Entry{
		Healthy: false, Status: "failed", LastError: "connection refused", StartTimeUnixNano: 100, StatusTimeUnixNano: 300,
	})

	rec := getIntegrationsHealth(t, newHealthRouter(t, registry), nil)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{
		"/etc/newrelic-infra/integrations.d/redis-config.yml": {
			"1": {
				"healthy": false,
				"status": "failed",
				"last_error": "connection refused",
				"start_time_unix_nano": 100,
				"status_time_unix_nano": 300
			}
		}
	}`, rec.Body.String())
}

func TestIntegrationsHealth_ListAll_EmptyRegistry(t *testing.T) {
	t.Parallel()

	rec := getIntegrationsHealth(t, newHealthRouter(t, health.NewInMemoryRegistry()), nil)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{}`, rec.Body.String(), "no instances yet is an empty object, not null")
}

func TestIntegrationsHealth_ListByPath(t *testing.T) {
	t.Parallel()

	registry := newTestHealthRegistry()
	router := newHealthRouter(t, registry)

	for _, path := range []string{redisConfigPath, mysqlConfigPath, windowsConfigPath} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			rec := getIntegrationsHealth(t, router, url.Values{healthPathQueryParam: {path}})

			require.Equal(t, http.StatusOK, rec.Code)

			var got map[string]health.Entry

			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))

			want, found := registry.ListByPath(path)
			require.True(t, found)
			assert.Equal(t, want, got)
		})
	}
}

func TestIntegrationsHealth_OneInstance(t *testing.T) {
	t.Parallel()

	registry := newTestHealthRegistry()
	router := newHealthRouter(t, registry)

	tests := []struct {
		path  string
		index string
	}{
		{redisConfigPath, "0"},
		{redisConfigPath, "1"},
		{mysqlConfigPath, "0"},
		{windowsConfigPath, "0"},
	}

	for _, instance := range tests {
		t.Run(fmt.Sprintf("%s#%s", instance.path, instance.index), func(t *testing.T) {
			t.Parallel()

			rec := getIntegrationsHealth(t, router, url.Values{
				healthPathQueryParam:  {instance.path},
				healthIndexQueryParam: {instance.index},
			})

			require.Equal(t, http.StatusOK, rec.Code)

			var got health.Entry

			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))

			want, found := registry.Get(instance.path, instance.index)
			require.True(t, found)
			assert.Equal(t, want, got)
		})
	}
}

func TestIntegrationsHealth_NotFound(t *testing.T) {
	t.Parallel()

	router := newHealthRouter(t, newTestHealthRegistry())

	tests := map[string]url.Values{
		"unknown path": {
			healthPathQueryParam: {"/etc/newrelic-infra/integrations.d/unknown.yml"},
		},
		"unknown path with an index": {
			healthPathQueryParam:  {"/etc/newrelic-infra/integrations.d/unknown.yml"},
			healthIndexQueryParam: {"0"},
		},
		"unknown index under a known path": {
			healthPathQueryParam:  {redisConfigPath},
			healthIndexQueryParam: {"99"},
		},
		"empty path": {
			healthPathQueryParam: {""},
		},
	}

	for name, query := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := getIntegrationsHealth(t, router, query)

			assert.Equal(t, http.StatusNotFound, rec.Code)

			var body responseError

			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.NotEmpty(t, body.Error)
		})
	}
}

func TestIntegrationsHealth_IndexWithoutPath(t *testing.T) {
	t.Parallel()

	router := newHealthRouter(t, newTestHealthRegistry())
	rec := getIntegrationsHealth(t, router, url.Values{healthIndexQueryParam: {"0"}})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

// The route must not exist unless integrations_health_enabled is on, even though the status server is.
// A real server is started, to also prove the 404 is not just a status server that never came up.
func TestIntegrationsHealth_GatedBehindIntegrationsHealthEnabled(t *testing.T) {
	t.Parallel()

	queries := map[string]url.Values{
		"list all":     nil,
		"list by path": {healthPathQueryParam: {redisConfigPath}},
		"one instance": {healthPathQueryParam: {redisConfigPath}, healthIndexQueryParam: {"0"}},
	}

	tests := []struct {
		name                      string
		integrationsHealthEnabled bool
		wantStatus                int
	}{
		{"status server on, integrations health off", false, http.StatusNotFound},
		{"status server on, integrations health on", true, http.StatusOK},
	}

	for _, scenario := range tests {
		for queryName, query := range queries {
			t.Run(scenario.name+"/"+queryName, func(t *testing.T) {
				t.Parallel()

				port, err := networkHelpers.TCPPort()
				require.NoError(t, err)

				srv, err := NewServer(&noopReporter{}, &testemit.RecordEmitter{})
				require.NoError(t, err)

				srv.Status.Enable("localhost", port)

				if scenario.integrationsHealthEnabled {
					srv.EnableIntegrationsHealth(newTestHealthRegistry())
				}

				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)

				go srv.Serve(ctx)

				srv.waitUntilReady()

				base := fmt.Sprintf("http://localhost:%d", port)

				// The status server itself is up in both cases.
				require.Equal(t, http.StatusOK, getStatusCode(ctx, t, base+statusAPIPathReady))

				target := base + statusHealthIntegrationsAPIPath
				if len(query) > 0 {
					target += "?" + query.Encode()
				}

				assert.Equal(t, scenario.wantStatus, getStatusCode(ctx, t, target))
			})
		}
	}
}

// getStatusCode GETs target and returns the HTTP status, failing the test if no response comes within requestTimeout.
func getStatusCode(ctx context.Context, t *testing.T, target string) int {
	t.Helper()

	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())

	return res.StatusCode
}
