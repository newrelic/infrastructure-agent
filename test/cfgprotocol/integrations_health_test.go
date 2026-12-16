// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
//go:build linux || windows

//nolint:exhaustruct,exhaustruct_v5 // tests set only the fields they exercise
package cfgprotocol

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/health"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/testhelp"
	"github.com/newrelic/infrastructure-agent/internal/testhelpers"
	"github.com/newrelic/infrastructure-agent/test/cfgprotocol/agent"
)

// healthIntegrations are installed as copies of the spawner, which prints the payload a real integration of that
// name reports.
//
//nolint:gochecknoglobals // a slice can't be a constant
var healthIntegrations = []string{"nri-redis", "nri-flex", "nri-ibmmq"}

type expectedHealth struct {
	healthy   bool
	status    string
	lastError string
}

/*
Given the integrations health is enabled
When nri-redis (protocol v3), nri-flex (v3) and nri-ibmmq (Prometheus based, v4) instances run,
And instances whose config-protocol requests start a child that reports data or fails
Then the status API reports each instance's health as defined by the "Reporting OHI Health" CDD.
*/
func (suite *CfgProtocolTestSuite) Test_IntegrationsHealthIsReportedOnStatusAPI() {
	t := suite.T()

	port, err := testhelpers.GetFreeTCPPort()
	require.NoError(t, err)

	a := suite.createHealthAgentAndStart(port)
	defer a.Terminate()

	expected := map[string]map[string]expectedHealth{
		"nri-redis.yml": {
			"1": {healthy: true, status: health.StatusSuccess},
			"2": {healthy: false, status: health.StatusFailed, lastError: "exit status 1"},
		},
		"nri-flex.yml": {
			"1": {healthy: true, status: health.StatusSuccess},
			"2": {healthy: false, status: health.StatusEmptyData},
		},
		"nri-ibmmq.yml": {
			"1": {healthy: true, status: health.StatusSuccess},
			"2": {healthy: false, status: health.StatusFailed},
			"3": {healthy: true, status: health.StatusNeverExecuted},
		},
		// config-protocol children report under their parent's key.
		"config-protocol.yml": {
			"1": {healthy: true, status: health.StatusSuccess},
			"2": {healthy: false, status: health.StatusFailed, lastError: "exit status 10"},
		},
	}

	url := fmt.Sprintf("http://127.0.0.1:%d/v1/status/health/integrations", port)

	require.EventuallyWithT(t, func(reqT *assert.CollectT) {
		got := getHealthByFile(reqT, url)

		for file, instances := range expected {
			require.Contains(reqT, got, file)
			require.Len(reqT, got[file], len(instances), file)

			for index, want := range instances {
				entry := got[file][index]
				assert.Equal(reqT, want.healthy, entry.Healthy, "%s#%s", file, index)
				assert.Equal(reqT, want.status, entry.Status, "%s#%s", file, index)

				if want.lastError != "" {
					assert.Equal(reqT, want.lastError, entry.LastError, "%s#%s", file, index)
				}
			}
		}
	}, timeout, 500*time.Millisecond)
}

func (suite *CfgProtocolTestSuite) createHealthAgentAndStart(statusPort int) *agent.Emulator {
	t := suite.T()

	niDir, err := os.MkdirTemp("", "newrelic-integrations")
	require.NoError(t, err)

	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}

	spawner := filepath.Join(niDir, "spawner"+exe)
	require.NoError(t, testhelp.GoBuild(testhelp.Script(filepath.Join("testdata", "go", "spawner.go")), spawner))

	spawnerBin, err := os.ReadFile(spawner)
	require.NoError(t, err)

	for _, name := range healthIntegrations {
		//nolint:gosec // the spawner copies must be executable
		require.NoError(t, os.WriteFile(filepath.Join(niDir, name+exe), spawnerBin, 0o700))
	}

	a := agent.New(filepath.Join("testdata", "scenarios", "integrations_health"), niDir)
	a.EnableIntegrationsHealth(statusPort)
	require.NoError(t, a.RunAgent())

	return a
}

// getHealthByFile returns the reported health keyed by config file name, so the test doesn't depend on how the
// config path is resolved.
func getHealthByFile(collect require.TestingT, url string) map[string]map[string]health.Entry {
	client := http.Client{Timeout: 5 * time.Second}

	resp, err := client.Get(url) //nolint:noctx // the client timeout bounds this local test request
	require.NoError(collect, err)

	defer func() { _ = resp.Body.Close() }()

	require.Equal(collect, http.StatusOK, resp.StatusCode)

	var byPath map[string]map[string]health.Entry
	require.NoError(collect, json.NewDecoder(resp.Body).Decode(&byPath))

	byFile := make(map[string]map[string]health.Entry, len(byPath))
	for path, instances := range byPath {
		byFile[filepath.Base(path)] = instances
	}

	return byFile
}
