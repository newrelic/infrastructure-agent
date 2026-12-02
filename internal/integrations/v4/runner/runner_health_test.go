// Copyright New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

package runner

import (
	"context"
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
	healthTestPath  = "/etc/newrelic-infra/integrations.d/test-config.yml"
	healthTestIndex = "2"
)

// runOnce executes a single-run integration entry and returns the health registry it wrote to.
func runOnceWithHealth(t *testing.T, cfgEntry config.ConfigEntry) *health.InMemoryHealthRegistry {
	t.Helper()

	cfgEntry.InstanceName = "foo"
	cfgEntry.Interval = "0"

	def, err := integration.NewDefinition(cfgEntry, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	registry := health.NewInMemoryHealthRegistry()
	runner := NewRunner(
		def, &testemit.RecordEmitter{}, nil, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthWriter(registry),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	runner.Run(ctx, nil, nil)

	return registry
}

func Test_runner_health(t *testing.T) {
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
			registry := runOnceWithHealth(t, testCase.entry)

			entry, found := registry.Get(healthTestPath, healthTestIndex)
			require.True(t, found)
			assert.Equal(t, testCase.healthy, entry.Healthy)
			assert.Equal(t, testCase.status, entry.Status)
			assert.Equal(t, testCase.hasErr, entry.LastError != "")
		})
	}
}

func Test_runner_health_stderrNeverWritesHealth(t *testing.T) {
	// stderr output with a clean exit and no data is an empty report, never a failure.
	registry := runOnceWithHealth(t, config.ConfigEntry{
		Exec: testhelp.Command(fixtures.EchoFromEnv),
		Env:  map[string]string{"STDERR_STRING": "something bad"},
	})

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.Equal(t, health.StatusEmptyData, entry.Status)
	assert.Empty(t, entry.LastError)
}

func Test_runner_health_disabledWithoutWriter(t *testing.T) {
	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: "foo",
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
	// a discovery command that returns no matches at all
	dSources, err := databind.LoadYAML([]byte("---\ndiscovery:\n  ttl: 0\n  command:\n    exec: echo []\n    match:\n      name: /./\n"))
	require.NoError(t, err)

	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: "foo",
		Interval:     "0",
		Exec:         testhelp.Command(fixtures.IntegrationScript, "${discovery.name}"),
	}, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	registry := health.NewInMemoryHealthRegistry()
	runner := NewRunner(
		def, &testemit.RecordEmitter{}, dSources, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthWriter(registry),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	runner.Run(ctx, nil, nil)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.True(t, entry.Healthy)
	assert.Equal(t, health.StatusNeverExecuted, entry.Status)
}

func Test_runner_health_discoveryFailureIsRecordedAsFailed(t *testing.T) {
	// a discovery command that exits with an error
	dSources, err := databind.LoadYAML([]byte("---\ndiscovery:\n  ttl: 0\n  command:\n    exec: false\n    match:\n      name: /./\n"))
	require.NoError(t, err)

	def, err := integration.NewDefinition(config.ConfigEntry{
		InstanceName: "foo",
		Interval:     "0",
		Exec:         testhelp.Command(fixtures.IntegrationScript, "${discovery.name}"),
	}, integration.ErrLookup, nil, nil)
	require.NoError(t, err)

	def.HealthKey = &health.Key{Path: healthTestPath, Index: healthTestIndex}

	registry := health.NewInMemoryHealthRegistry()
	runner := NewRunner(
		def, &testemit.RecordEmitter{}, dSources, nil,
		cmdrequest.NoopHandleFn, configrequest.NoopHandleFn, nil, host.IDLookup{},
		WithHealthWriter(registry),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	runner.Run(ctx, nil, nil)

	entry, found := registry.Get(healthTestPath, healthTestIndex)
	require.True(t, found)
	assert.False(t, entry.Healthy)
	assert.Equal(t, health.StatusFailed, entry.Status)
	assert.NotEmpty(t, entry.LastError)
}
