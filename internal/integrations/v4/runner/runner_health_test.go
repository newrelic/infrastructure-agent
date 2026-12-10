// Copyright New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

//nolint:exhaustruct,exhaustruct_v5
package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/fixtures"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/health"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/integration"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/testhelp"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/testhelp/testemit"
	"github.com/newrelic/infrastructure-agent/pkg/databind/pkg/databind"
	"github.com/newrelic/infrastructure-agent/pkg/entity/host"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/cmdrequest"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/configrequest"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/v4/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	healthTestPath     = "/etc/newrelic-infra/integrations.d/test-config.yml"
	healthTestIndex    = "2"
	healthTestInstance = "foo"

	// discoveryYAML is a discovery source running the given command, matching any "name".
	discoveryYAML = "---\ndiscovery:\n  ttl: 0\n  command:\n    exec: %s\n    match:\n      name: /./\n"
)

// runOnceWithHealth executes a single-run integration entry and returns the health registry it wrote to.
func runOnceWithHealth(
	t *testing.T,
	cfgEntry config.ConfigEntry,
	dSources *databind.Sources,
) *health.InMemoryRegistry {
	t.Helper()

	cfgEntry.InstanceName = healthTestInstance
	cfgEntry.Interval = "0"

	def, err := integration.NewDefinition(cfgEntry, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	registry := health.NewInMemoryRegistry()
	runner := NewRunner(
		def, &testemit.RecordEmitter{}, dSources, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthWriter(registry),
	)

	// like in production, the context outlives Run: late process errors are still recorded.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)

	runner.Run(ctx, nil, nil)

	return registry
}

// runWithDiscoveryCommand runs an integration using ${discovery.name} with a discovery source running command.
func runWithDiscoveryCommand(t *testing.T, command string) health.Entry {
	t.Helper()

	dSources, err := databind.LoadYAML(fmt.Appendf(nil, discoveryYAML, command))
	require.NoError(t, err)

	registry := runOnceWithHealth(t, config.ConfigEntry{
		Exec: testhelp.Command(fixtures.IntegrationScript, "${discovery.name}"),
	}, dSources)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)

	return entry
}

func Test_runner_health(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		entry   config.ConfigEntry
		healthy bool
		status  string
		hasErr  bool
	}{
		{
			name:    "success",
			entry:   config.ConfigEntry{Exec: testhelp.Command(fixtures.IntegrationScript, "bar")},
			healthy: true,
			status:  health.StatusSuccess,
			hasErr:  false,
		},
		{
			name:    "failure: non-zero exit",
			entry:   config.ConfigEntry{Exec: testhelp.Command(fixtures.ErrorCmd)},
			healthy: false,
			status:  health.StatusFailed,
			hasErr:  true,
		},
		{
			name:    "empty report: clean exit without output",
			entry:   config.ConfigEntry{Exec: config.ShlexOpt{"true"}},
			healthy: false,
			status:  health.StatusEmptyData,
			hasErr:  false,
		},
		{
			name:    "empty report: clean exit with unparsable output",
			entry:   config.ConfigEntry{Exec: config.ShlexOpt{"echo", "ERROR: cannot connect"}},
			healthy: false,
			status:  health.StatusEmptyData,
			hasErr:  true,
		},
		{
			name:    "failure: executable not found",
			entry:   config.ConfigEntry{Exec: config.ShlexOpt{"/definitely/not/here/nri-missing"}},
			healthy: false,
			status:  health.StatusFailed,
			hasErr:  true,
		},
		{
			name: "never executed: when condition not met",
			entry: config.ConfigEntry{
				Exec: testhelp.Command(fixtures.IntegrationScript, "bar"),
				When: config.EnableConditions{FileExists: "/definitely/not/here"},
			},
			healthy: true,
			status:  health.StatusNeverExecuted,
			hasErr:  false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			registry := runOnceWithHealth(t, testCase.entry, nil)

			entry, found := registry.Get(healthTestPath, healthTestIndex)
			require.True(t, found)
			assert.Equal(t, testCase.healthy, entry.Healthy)
			assert.Equal(t, testCase.status, entry.Status)
			assert.Equal(t, testCase.hasErr, entry.LastError != "")
		})
	}
}

// The recorded error of an executable that can't start is the start error, not a follow-up such as
// "exec: not started", so the user can see what to fix.
func Test_runner_health_startFailureKeepsTheCause(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "nri-missing")
	registry := runOnceWithHealth(t, config.ConfigEntry{Exec: config.ShlexOpt{missing}}, nil)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.False(t, entry.Healthy)
	assert.Equal(t, health.StatusFailed, entry.Status)
	assert.Contains(t, entry.LastError, filepath.Base(missing)) // Windows may quote the path, doubling backslashes
	assert.NotContains(t, entry.LastError, "not started")
	assert.NotContains(t, entry.LastError, "file already closed")
}

// Output that isn't an integration payload is reported with "reporting empty data" and its parse error.
func Test_runner_health_invalidOutputIsTheLastError(t *testing.T) {
	t.Parallel()

	registry := runOnceWithHealth(t, config.ConfigEntry{Exec: config.ShlexOpt{"echo", "this is not json"}}, nil)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.False(t, entry.Healthy)
	assert.Equal(t, health.StatusEmptyData, entry.Status)
	assert.True(t, strings.HasPrefix(entry.LastError, "invalid integration output: "), entry.LastError)
}

func Test_runner_health_timeoutIsRecordedAsFailed(t *testing.T) {
	t.Parallel()

	// the timeout kills the process: it's an integration failure, unlike the runner being cancelled.
	timeout := 200 * time.Millisecond
	registry := runOnceWithHealth(t, config.ConfigEntry{
		Exec:    config.ShlexOpt{"sleep", "5"},
		Timeout: &timeout,
	}, nil)

	// execute returns as soon as the timeout expires, the kill error arrives right after.
	var entry health.Entry

	require.Eventually(t, func() bool {
		var found bool

		entry, found = registry.Get(healthTestPath, healthTestIndex)

		return found
	}, 3*time.Second, 10*time.Millisecond)

	assert.False(t, entry.Healthy)
	assert.Equal(t, health.StatusFailed, entry.Status)
	assert.NotEmpty(t, entry.LastError)
}

func Test_runner_health_stderrNeverWritesHealth(t *testing.T) {
	t.Parallel()

	// stderr output with a clean exit and no data is an empty report, never a failure.
	registry := runOnceWithHealth(t, config.ConfigEntry{
		Exec: testhelp.Command(fixtures.EchoFromEnv),
		Env:  map[string]string{"STDERR_STRING": "something bad"},
	}, nil)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.Equal(t, health.StatusEmptyData, entry.Status)
	assert.Empty(t, entry.LastError)
}

func Test_runner_health_disabledWithoutWriter(t *testing.T) {
	t.Parallel()

	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: healthTestInstance,
		Interval:     "0",
		Exec:         testhelp.Command(fixtures.IntegrationScript, "bar"),
	}, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	runner := NewRunner(def, &testemit.RecordEmitter{}, nil, nil, cmdrequest.NoopHandleFn,
		configrequest.NoopHandleFn, nil, host.IDLookup{})
	assert.Nil(t, runner.health)
}

func Test_runner_health_discoveryWithoutMatchesIsNeverExecuted(t *testing.T) {
	t.Parallel()

	// a discovery command that returns no matches at all
	entry := runWithDiscoveryCommand(t, "echo []")

	assert.True(t, entry.Healthy)
	assert.Equal(t, health.StatusNeverExecuted, entry.Status)
}

func Test_runner_health_discoveryFailureIsRecordedAsFailed(t *testing.T) {
	t.Parallel()

	// a discovery command that exits with an error
	entry := runWithDiscoveryCommand(t, "false")

	assert.False(t, entry.Healthy)
	assert.Equal(t, health.StatusFailed, entry.Status)
	assert.NotEmpty(t, entry.LastError)
}
