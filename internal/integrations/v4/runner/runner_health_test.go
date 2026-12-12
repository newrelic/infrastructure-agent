// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

//nolint:exhaustruct,exhaustruct_v5 // tests set only the fields they exercise
package runner

import (
	"context"
	"fmt"
	"os"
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
		WithHealthRegistry(registry),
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

	// a single run: the killed process' exit error arrives in the same round, like with interval > timeout.
	timeout := 200 * time.Millisecond
	registry := runOnceWithHealth(t, config.ConfigEntry{
		Exec:    config.ShlexOpt{"sleep", "5"},
		Timeout: &timeout,
	}, nil)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.False(t, entry.Healthy)
	assert.Equal(t, health.StatusFailed, entry.Status)
	assert.Equal(t, "integration timed out after 200ms", entry.LastError)

	// the kill error that follows must not replace the timeout as the cause.
	assert.Never(t, func() bool {
		entry, _ = registry.Get(healthTestPath, healthTestIndex)

		return entry.LastError != "integration timed out after 200ms"
	}, 500*time.Millisecond, 10*time.Millisecond, "a later error replaced the timeout as last_error")
}

func Test_runner_health_stoppedRunnerRecordsNothing(t *testing.T) {
	t.Parallel()

	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: healthTestInstance,
		Exec:         config.ShlexOpt{"sleep", "5"},
	}, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	registry := health.NewInMemoryRegistry()
	runner := NewRunner(
		def, &testemit.RecordEmitter{}, nil, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthRegistry(registry),
	)

	ctx, cancel := context.WithCancel(t.Context())
	pidCh := make(chan int, 1)
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		runner.Run(ctx, pidCh, nil)
	}()

	// the process is running: stopping the runner kills it, which is neither a failure nor a timeout.
	<-pidCh
	cancel()
	<-stopped

	assert.Never(t, func() bool {
		_, found := registry.Get(healthTestPath, healthTestIndex)

		return found
	}, 300*time.Millisecond, 10*time.Millisecond, "got %v", registry.ListAll())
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
	assert.Nil(t, runner.recorder)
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

// healthTestPayload is a valid integration payload line.
const healthTestPayload = `{"name":"com.newrelic.test","protocol_version":"1","integration_version":"1.0.0",` +
	`"metrics":[{"event_type":"TestSample","value":"ok"}]}`

// With the interval shorter than the timeout (the defaults are 30s and 120s), the next round starts as soon
// as the timeout fires, and the killed process' exit error must not land in it.
func Test_runner_health_timeoutKillStaysInItsRound(t *testing.T) {
	t.Parallel()

	runs := filepath.Join(t.TempDir(), "runs")
	// run 1 hangs until the timeout kills it, run 2 reports data and exits, run 3 and later hang again.
	script := fmt.Sprintf(
		`n=$(($(cat %[1]s 2>/dev/null || echo 0)+1)); echo $n > %[1]s; `+
			`if [ $n -eq 2 ]; then echo '%[2]s'; else exec sleep 5; fi`,
		runs, healthTestPayload)

	timeout := time.Second
	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: healthTestInstance,
		Exec:         config.ShlexOpt{"sh", "-c", script},
		Timeout:      &timeout,
	}, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.Interval = 100 * time.Millisecond
	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	registry := health.NewInMemoryRegistry()
	runner := NewRunner(
		def, &testemit.RecordEmitter{}, nil, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthRegistry(registry),
	)

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	go runner.Run(ctx, nil, nil)

	// once run 3 has started, run 2's round is over, and run 3 writes nothing before its own timeout.
	require.Eventually(t, func() bool {
		n, _ := os.ReadFile(runs)

		return strings.TrimSpace(string(n)) == "3"
	}, 5*time.Second, 10*time.Millisecond)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.Equal(t, health.StatusSuccess, entry.Status, "run 2 sent data and exited cleanly: %s", entry.LastError)
}

// A config-protocol parent re-sending its config request must not hide the failure of the child that
// reports under the same key.
func Test_runner_health_configRequestKeepsChildFailure(t *testing.T) {
	t.Parallel()

	key := health.Key{Path: healthTestPath, Index: healthTestIndex}
	registry := health.NewInMemoryRegistry()

	// the child, sharing its parent's key, failed its last run.
	health.NewRecorder(registry, key).BeginRound().Failed("", "exit status 1")

	cfgRequest := `{"config_protocol_version":"1","action":"register_config","config_name":"myconfig",` +
		`"config":{"variables":{},"integrations":[{"name":"nri-test","exec":["echo {}"]}]}}`

	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: healthTestInstance,
		Exec:         config.ShlexOpt{"sh", "-c", "echo '" + cfgRequest + "'"},
		Interval:     "0",
	}, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &key

	runner := NewRunner(
		def, &testemit.RecordEmitter{}, nil, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthRegistry(registry),
	)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)

	// the parent's next run sends the same config request again and exits cleanly.
	runner.Run(ctx, nil, nil)

	entry, found := registry.Get(key.Path, key.Index)
	require.True(t, found)
	assert.Equal(t, health.StatusFailed, entry.Status, "a config request is not data: only the child reports")
}
