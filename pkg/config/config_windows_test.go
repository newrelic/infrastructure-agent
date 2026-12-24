// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
//go:build windows
// +build windows

package config

import (
	"io/ioutil"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultConfig(t *testing.T) {
	// Test that missing fields are replaced by its default
	configStr := `
license_key: abc123
log:
  level: debug
    
`
	f, err := ioutil.TempFile("", "default_config_test")
	assert.NoError(t, err)

	n, err := f.WriteString(configStr)
	assert.NoError(t, err)
	assert.EqualValues(t, n, len(configStr))

	err = f.Close()
	assert.NoError(t, err)

	cfg, err := LoadConfig(f.Name())
	assert.NoError(t, err)
	assert.Equal(t, "debug", cfg.Log.Level)

	assert.Equal(t, 100, *cfg.Log.Rotate.MaxSizeMb)
	assert.Equal(t, 5, cfg.Log.Rotate.MaxFiles)
	assert.Equal(t, true, cfg.Log.Rotate.CompressionEnabled)
	assert.Equal(t, "", cfg.Log.Rotate.FilePattern)

	assert.Equal(t, filepath.Join(cfg.AppDataDir, agentTemporaryFolderName), cfg.AgentTempDir)
}

func TestRotateConfig(t *testing.T) {
	// Test that missing fields are replaced by its default
	configStr := `
license_key: abc123
log:
  level: debug
  rotate:
    max_size_mb: 10
    max_files: 20
    compression_enabled: true
    file_pattern: pattern.log
    
`
	f, err := ioutil.TempFile("", "default_config_test")
	assert.NoError(t, err)

	n, err := f.WriteString(configStr)
	assert.NoError(t, err)
	assert.EqualValues(t, n, len(configStr))

	err = f.Close()
	assert.NoError(t, err)

	cfg, err := LoadConfig(f.Name())
	assert.NoError(t, err)
	assert.Equal(t, "debug", cfg.Log.Level)

	assert.Equal(t, 10, *cfg.Log.Rotate.MaxSizeMb)
	assert.Equal(t, 20, cfg.Log.Rotate.MaxFiles)
	assert.Equal(t, true, cfg.Log.Rotate.CompressionEnabled)
	assert.Equal(t, "pattern.log", cfg.Log.Rotate.FilePattern)
}

func Test_ParseLogConfigRule_EnvVar(t *testing.T) {
	os.Setenv("NRIA_LOG_FILE", "agent.log")
	defer os.Unsetenv("NRIA_LOG_FILE")
	os.Setenv("NRIA_LOG_LEVEL", "smart")
	defer os.Unsetenv("NRIA_LOG_LEVEL")
	os.Setenv("NRIA_LOG_FORMAT", "json")
	defer os.Unsetenv("NRIA_LOG_FORMAT")
	os.Setenv("NRIA_LOG_STDOUT", "false")
	defer os.Unsetenv("NRIA_LOG_STDOUT")
	os.Setenv("NRIA_LOG_SMART_LEVEL_ENTRY_LIMIT", "50")
	defer os.Unsetenv("NRIA_LOG_SMART_LEVEL_ENTRY_LIMIT")
	os.Setenv("NRIA_LOG_INCLUDE_FILTERS", "component:\n - ProcessSample\n - StorageSample\n")
	defer os.Unsetenv("NRIA_LOG_INCLUDE_FILTERS")

	intPtr := func(a int) *int {
		return &a
	}

	configStr := "license_key: abc123"
	f, err := ioutil.TempFile("", "yaml_config_test")
	assert.NoError(t, err)
	f.WriteString(configStr)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	assert.NoError(t, err)
	expectedStdout := false
	expectedSmartLevelEntryLimit := 50
	expected := LogConfig{
		File:                 "agent.log",
		Level:                LogLevelSmart,
		Format:               "json",
		ToStdout:             &expectedStdout,
		Forward:              nil,
		SmartLevelEntryLimit: &expectedSmartLevelEntryLimit,
		IncludeFilters:       map[string][]interface{}{"component": {"ProcessSample", "StorageSample"}},
		ExcludeFilters: map[string][]interface{}{
			TracesFieldName: {SupervisorTrace, FeatureTrace, ProcessTrace}, IntegrationsErrorsField: {IntegrationsErrorsValue},
		},
		Rotate: LogRotateConfig{
			MaxSizeMb:          intPtr(100),
			MaxFiles:           5,
			CompressionEnabled: true,
			FilePattern:        "",
		},
	}
	assert.EqualValues(t, expected, cfg.Log)
}

// A config that only has license_key must get the Windows default log
// rotation (100 MiB, 5 files, compressed), as the v1.36.0 release notes say.
func TestDefaultLogRotationWithOnlyLicenseKey(t *testing.T) {
	t.Parallel()

	tmp, err := os.CreateTemp(t.TempDir(), "default_rotation_test")
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	_, err = tmp.WriteString("license_key: abc123\n")
	require.NoError(t, err)
	require.NoError(t, tmp.Close())

	cfg, err := LoadConfig(tmp.Name())
	require.NoError(t, err)

	require.NotNil(t, cfg.Log.Rotate.MaxSizeMb)
	assert.Equal(t, 100, *cfg.Log.Rotate.MaxSizeMb)
	assert.Equal(t, 5, cfg.Log.Rotate.MaxFiles)
	assert.True(t, cfg.Log.Rotate.CompressionEnabled)
	assert.True(t, cfg.Log.Rotate.IsEnabled())
}
