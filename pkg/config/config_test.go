// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package config

import (
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/newrelic/infrastructure-agent/pkg/helpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	. "gopkg.in/check.v1"
)

type ConfigSuite struct{}

var _ = Suite(&ConfigSuite{})

func Test(t *testing.T) { TestingT(t) }

func (s *ConfigSuite) TestParseConfig(c *C) {
	config := `
collector_url:  http://url.test
ignored_inventory:
   - files/config/stuff.bar
   - files/config/stuff.foo
license_key: abc123
custom_attributes:
   my_group:  test group
   agent_role:  test role
remove_entities_period: 1h
logging_retry_limit: 10
log:
   file: agent.log
   forward: true
   level: debug
http:
  headers:
    "test-key": "test-value"
`
	f, err := os.CreateTemp("", "opsmatic_config_test")
	c.Assert(err, IsNil)
	f.WriteString(config)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	c.Assert(err, IsNil)
	c.Assert(cfg.MetricURL, Equals, "http://url.test")
	c.Assert(cfg.CollectorURL, Equals, "http://url.test")
	c.Assert(cfg.License, Equals, "abc123")
	c.Assert(cfg.IgnoredInventoryPaths, HasLen, 2)
	c.Assert(
		cfg.IgnoredInventoryPathsMap,
		DeepEquals,
		map[string]struct{}{
			"files/config/stuff.bar": {},
			"files/config/stuff.foo": {},
		},
	)
	c.Assert(cfg.CustomAttributes, HasLen, 2)
	c.Assert(cfg.CustomAttributes["my_group"], Equals, "test group")
	c.Assert(cfg.CustomAttributes["agent_role"], Equals, "test role")
	c.Assert(cfg.RemoveEntitiesPeriod, Equals, "1h")
	c.Assert(cfg.Log.Level, Equals, LogLevelDebug)
	c.Assert(*cfg.Log.Forward, Equals, true)
	c.Assert(cfg.Log.File, Equals, "agent.log")
	c.Assert(cfg.LoggingRetryLimit, Equals, "10")

	c.Assert(cfg.Http.Headers, DeepEquals, KeyValMap{
		"test-key": "test-value",
	})
}

func (s *ConfigSuite) TestParseConfigBadLicense(c *C) {
	keyTest := []struct {
		inputKey  string
		parsedKey string
		isBad     bool
	}{
		{"bad_with_underscore", "bad_with_underscore", true},
		{"<angles are bad>", "<angles are bad>", true},
		{"the word lice as in license or licence is bad", "the word lice as in license or licence is bad", true},
		{"dont use relic", "dont use relic", true},
		{"CAP RELIC ARE BAD", "CAP RELIC ARE BAD", true},
		{"don't use single quote", "don't use single quote", true},
		{"do not use period.", "do not use period.", true},
		{"<abcdef12345667890>", "<abcdef12345667890>", true},
		{".abcdef12345667890", ".abcdef12345667890", true},
		{"'abcdef12345667890'", "abcdef12345667890", false},
		{"abcdef12345667890", "abcdef12345667890", false},
		{"ABCDEF12345667890", "ABCDEF12345667890", false},
		{"    fabcdef12345667890  ", "fabcdef12345667890", false},
		{"XYZabcdef12345667890", "XYZabcdef12345667890", false},
		{"0123456789012345678901234567890123456789", "0123456789012345678901234567890123456789", false},
		{"eu01xx6789012345678901234567890123456789", "eu01xx6789012345678901234567890123456789", false},
		{"gov01x6789012345678901234567890123456789", "gov01x6789012345678901234567890123456789", false},
	}

	config := `
collector_url:  http://foo.bar
license_key: `
	for _, test := range keyTest {
		finalConfig := fmt.Sprintf("%s%s", config, test.inputKey)
		f, err := os.CreateTemp("", "opsmatic_config_test")
		c.Assert(err, IsNil)
		f.WriteString(finalConfig)
		f.Close()

		cfg, err := LoadConfig(f.Name())
		c.Logf("Testing %+v", test)
		if test.isBad {
			c.Assert(err, NotNil)
		} else {
			c.Assert(err, IsNil)
		}
		c.Assert(cfg.License, Equals, test.parsedKey)
	}
}

func (s *ConfigSuite) TestValidateConfigFrequencySettings(c *C) {
	testCases := []struct {
		req      int64
		min      int64
		def      int64
		disable  bool
		expected time.Duration
	}{
		// Request is larger than min, so use request
		{10, 5, 13, false, time.Duration(10)},
		// Request is same as min, so use request
		{10, 10, 13, false, time.Duration(10)},
		// Request is smaller than min and greater than
		// FREQ_DISABLE_SAMPLING, so use def
		{5, 10, 13, false, time.Duration(13)},
		// Request is FREQ_DEFAULT_SAMPLING, so use default
		{FREQ_DEFAULT_SAMPLING, 10, 13, false, time.Duration(13)},
		// Request is less than FREQ_DISABLE_SAMPLING returns
		// FREQ_DISABLE_SAMPLING, meaning OFF
		{FREQ_DISABLE_SAMPLING - 1, 10, 13, false, time.Duration(FREQ_DISABLE_SAMPLING)},
		// Request is FREQ_DEFAULT_SAMPLING, so use default
		{FREQ_DEFAULT_SAMPLING, 10, 13, false, time.Duration(13)},
		// Disable with default returns FREQ_DISABLE_SAMPLING
		{FREQ_DEFAULT_SAMPLING, 10, 13, true, time.Duration(FREQ_DISABLE_SAMPLING)},
		// Disable with required different than FREQ_DEFAULT_SAMPLING
		// ignores disable
		{10, 5, 13, true, time.Duration(10)},
	}
	for _, tc := range testCases {
		c.Assert(
			ValidateConfigFrequencySetting(tc.req, tc.min, tc.def, tc.disable),
			Equals,
			time.Duration(tc.expected),
		)
	}
}

func (s *ConfigSuite) TestJitterFrequency(c *C) {
	var t time.Duration

	// Less than 1 second == 1 second
	t = time.Millisecond
	c.Assert(JitterFrequency(t), Equals, time.Second)

	t = time.Second - time.Hour
	c.Assert(JitterFrequency(t), Equals, time.Second)

	t = time.Duration(3) * time.Second
	j := JitterFrequency(t) / time.Second
	if j < 1 || j > 3 {
		c.Errorf("Jitter outside of range failure: 1 < %v < 3", j)
	}
}

func (s *ConfigSuite) TestYaml(c *C) {
	configStr := `
license_key: abc123
startup_connection_timeout: 33s
startup_connection_retries: 10
win_process_priority_class: "Normal"
max_procs: 3
ignore_system_proxy: true
override_hostname: superhost.newrelic.com
override_hostname_short: superhost
dns_hostname_resolution: false
ignore_reclaimable: true
proxy_validate_certificates: true
win_removable_drives: false
proxy_config_plugin: false
trunc_text_values: false
verbose: 4
`
	f, err := os.CreateTemp("", "yaml_config_test")
	c.Assert(err, IsNil)
	f.WriteString(configStr)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	c.Assert(err, IsNil)
	c.Assert(cfg.StartupConnectionRetries, Equals, 10)
	c.Assert(cfg.StartupConnectionTimeout, Equals, "33s")
	c.Assert(cfg.WinProcessPriorityClass, Equals, "Normal")
	c.Assert(cfg.MaxProcs, Equals, 3)
	c.Assert(cfg.IgnoreSystemProxy, Equals, true)
	c.Assert(cfg.OverrideHostname, Equals, "superhost.newrelic.com")
	c.Assert(cfg.OverrideHostnameShort, Equals, "superhost")
	c.Assert(cfg.DnsHostnameResolution, Equals, false)
	c.Assert(cfg.IgnoreReclaimable, Equals, true)
	c.Assert(cfg.ProxyValidateCerts, Equals, true)
	c.Assert(cfg.WinRemovableDrives, Equals, false)
	c.Assert(cfg.ProxyConfigPlugin, Equals, false)
	c.Assert(cfg.TruncTextValues, Equals, false)
	c.Assert(cfg.Verbose, Equals, 4)
	c.Assert(cfg.Log.Level, Equals, LogLevelTrace)
}

func (s *ConfigSuite) TestEnv(c *C) {
	configStr := `
license_key: abc123
`
	os.Setenv("NRIA_IGNORE_RECLAIMABLE", "true")
	defer os.Unsetenv("NRIA_IGNORE_RECLAIMABLE")
	os.Setenv("NRIA_PROXY_VALIDATE_CERTIFICATES", "true")
	defer os.Unsetenv("NRIA_PROXY_VALIDATE_CERTIFICATES")
	os.Setenv("NRIA_INCLUDE_MATCHING_METRICS", "process.name:\n - regex \"kube*\" \n")
	defer os.Unsetenv("NRIA_INCLUDE_MATCHING_METRICS")
	os.Setenv("NRIA_LOG_FILE", "agent.log")
	defer os.Unsetenv("NRIA_LOG_FILE")
	os.Setenv("NRIA_LOG_LEVEL", "debug")
	defer os.Unsetenv("NRIA_LOG_LEVEL")

	f, err := ioutil.TempFile("", "env_config_test")
	c.Assert(err, IsNil)
	f.WriteString(configStr)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	c.Assert(err, IsNil)
	c.Assert(cfg.IgnoreReclaimable, Equals, true)
	c.Assert(cfg.ProxyValidateCerts, Equals, true)
	c.Assert(fmt.Sprintf("%v", cfg.IncludeMetricsMatchers), Equals, "map[process.name:[regex \"kube*\"]]")
	c.Assert(cfg.Log.Level, Equals, LogLevelDebug)
	c.Assert(cfg.Log.File, Equals, "agent.log")
}

//nolint:varnamelen
func (s *ConfigSuite) TestWrongFormatDurations(c *C) {
	// Given wrong duration format
	configStr := `
license_key: abc123
startup_connection_timeout: a duck
startup_connection_retry_time: cow and pineapples
`
	f, err := os.CreateTemp("", "wrong_yaml_config_test")
	c.Assert(err, IsNil)
	f.WriteString(configStr)
	f.Close()

	// They are reverted to default values (showing a warning into stdiout)
	cfg, err := LoadConfig(f.Name())
	c.Assert(err, IsNil)
	c.Assert(cfg.StartupConnectionTimeout, Equals, defaultStartupConnectionTimeout)
}

func (s *ConfigSuite) TestEscapedString(c *C) {
	configStr := `
license_key: abc123
custom_attributes:
   attr1: some unescaped\nstring\here
   attr2: "some escaped\nstring\\here"
   attr3: 'other unescaped\nstring\here'
   attr4: >
      Multiline string
      ignoring breaks
      and indents
   attr5: |
      Multiline string
      ignoring indents
`
	f, err := ioutil.TempFile("", "opsmatic_config_test")
	c.Assert(err, IsNil)
	f.WriteString(configStr)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	c.Assert(err, IsNil)
	c.Assert(cfg.License, Equals, "abc123")
	c.Assert(cfg.CustomAttributes, HasLen, 5)
	c.Assert(cfg.CustomAttributes["attr1"], Equals, "some unescaped\\nstring\\here")
	c.Assert(cfg.CustomAttributes["attr2"], Equals, "some escaped\nstring\\here")
	c.Assert(cfg.CustomAttributes["attr3"], Equals, "other unescaped\\nstring\\here")
	c.Assert(cfg.CustomAttributes["attr4"], Equals, "Multiline string ignoring breaks and indents\n")
	c.Assert(cfg.CustomAttributes["attr5"], Equals, "Multiline string\nignoring indents\n")
}

func (s *ConfigSuite) TestDefaultConfig(c *C) {
	// Test that missing fields are replaced by its default
	configStr := `
license_key: abc123
agent_dir: /my/overriden/agent/dir
`
	f, err := ioutil.TempFile("", "opsmatic_config_test")
	c.Assert(err, IsNil)
	f.WriteString(configStr)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	c.Assert(cfg.PidFile, Equals, defaultPidFile)
	c.Assert(cfg.MetricURL, Equals, "https://metric-api.newrelic.com")
	c.Assert(cfg.CollectorURL, Equals, "https://infra-api.newrelic.com")
	c.Assert(cfg.AgentDir, Equals, "/my/overriden/agent/dir")
	c.Assert(cfg.AppDataDir, Equals, defaultAppDataDir)
	c.Assert(cfg.LogToStdout, Equals, defaultLogToStdout)
	c.Assert(cfg.DisableWinSharedWMI, Equals, defaultDisableWinSharedWMI)
	c.Assert(cfg.EnableWinUpdatePlugin, Equals, defaultWinUpdatePlugin)
	c.Assert(cfg.PayloadCompressionLevel, Equals, defaultPayloadCompressionLevel)
	c.Assert(cfg.CompactEnabled, Equals, defaultCompactEnabled)
	c.Assert(cfg.CompactThreshold, Equals, uint64(defaultCompactThreshold))
	c.Assert(cfg.FilesConfigOn, Equals, defaultFilesConfigOn)
	c.Assert(cfg.SupervisorRpcSocket, Equals, defaultSupervisorRpcSock)
	c.Assert(cfg.DebugLogSec, Equals, defaultDebugLogSec)
	c.Assert(cfg.StripCommandLine, Equals, DefaultStripCommandLine)
	c.Assert(cfg.NetworkInterfaceFilters, DeepEquals, defaultNetworkInterfaceFilters)
	c.Assert(cfg.HTTPServerHost, Equals, defaultHTTPServerHost)
	c.Assert(cfg.HTTPServerPort, Equals, defaultHTTPServerPort)
	c.Assert(cfg.OfflineTimeToReset, Equals, DefaultOfflineTimeToReset)
	c.Assert(cfg.StartupConnectionTimeout, Equals, defaultStartupConnectionTimeout)
	c.Assert(cfg.StartupConnectionRetries, Equals, defaultStartupConnectionRetries)
	c.Assert(cfg.MaxInventorySize, Equals, defaultMaxInventorySize)
	c.Assert(cfg.DisableInventorySplit, Equals, defaultDisableInventorySplit)
	c.Assert(cfg.MaxProcs, Equals, defaultMaxProcs)
	c.Assert(cfg.IgnoreSystemProxy, Equals, false)
	c.Assert(cfg.MaxMetricBatchEntitiesCount, Equals, 300)
	c.Assert(cfg.MaxMetricBatchEntitiesQueue, Equals, 1000)

	expectedMetricEndpoint := defaultMetricsIngestEndpoint
	if cfg.ConnectEnabled {
		expectedMetricEndpoint = defaultMetricsIngestV2Endpoint
	}
	c.Assert(cfg.MetricsIngestEndpoint, Equals, expectedMetricEndpoint)
	c.Assert(cfg.InventoryIngestEndpoint, Equals, defaultInventoryIngestEndpoint)
	c.Assert(cfg.IdentityIngestEndpoint, Equals, defaultIdentityIngestEndpoint)

	// Checking there are not empty and duplicate entries in the plugins directories
	deduped := helpers.RemoveEmptyAndDuplicateEntries(cfg.PluginInstanceDirs)
	c.Assert(cfg.PluginInstanceDirs, DeepEquals, deduped)

	c.Assert(cfg.OverrideHostname, Equals, "")
	c.Assert(cfg.OverrideHostnameShort, Equals, "")

	c.Assert(cfg.FirstReapInterval, Equals, defaultFirstReapInterval)
	c.Assert(cfg.ReapInterval, Equals, defaultReapInterval)
	c.Assert(cfg.SendInterval, Equals, defaultSendInterval)

	c.Assert(cfg.DockerApiVersion, Equals, DefaultDockerApiVersion)
	c.Assert(cfg.DockerContainerdNamespace, Equals, DefaultDockerContainerdNamespace)
	c.Assert(cfg.SelinuxEnableSemodule, Equals, defaultSelinuxEnableSemodule)
	c.Assert(cfg.DnsHostnameResolution, Equals, defaultDnsHostnameResolution)
	c.Assert(cfg.IgnoreReclaimable, Equals, defaultIgnoreReclaimable)
	c.Assert(cfg.ProxyValidateCerts, Equals, defaultProxyValidateCerts)
	c.Assert(cfg.ProxyConfigPlugin, Equals, defaultProxyConfigPlugin)
	c.Assert(cfg.TruncTextValues, Equals, defaultTruncTextValues)

	c.Assert(cfg.PassthroughEnvironment, DeepEquals, defaultPassthroughEnvironment)

	if runtime.GOOS == "windows" {
		c.Assert(cfg.WinRemovableDrives, Equals, defaultWinRemovableDrives)
		// verify that init function configured all default environment variables
		c.Assert(cfg.PassthroughEnvironment, HasLen, 21)
	}

	c.Assert(cfg.NtpMetrics.Enabled, Equals, defaultNtpEnabled)
	c.Assert(cfg.NtpMetrics.Pool, DeepEquals, defaultNtpPool)
	c.Assert(cfg.NtpMetrics.Timeout, DeepEquals, defaultNtpTimeout)
	c.Assert(cfg.NtpMetrics.Interval, DeepEquals, defaultNtpInterval)
}

func (s *ConfigSuite) TestCalculateCollectorURL(c *C) {
	testcases := []struct {
		license   string
		expectURL string
		staging   bool
		fedramp   bool
	}{
		// non-region license, staging false
		{license: "0123456789012345678901234567890123456789", expectURL: "https://infra-api.newrelic.com", staging: false, fedramp: false},
		// non-region license, staging true
		{license: "0123456789012345678901234567890123456789", expectURL: "https://staging-infra-api.newrelic.com", staging: true, fedramp: false},
		// two letter region eu
		{license: "eu01xx6789012345678901234567890123456789", expectURL: "https://infra-api.eu.newrelic.com", staging: false, fedramp: false},
		// two letter region eu, staging
		{license: "eu01xx6789012345678901234567890123456789", expectURL: "https://staging-infra-api.eu.newrelic.com", staging: true, fedramp: false},
		// two letter region jp
		{
			license:   "jpxxxx6789012345678901234567890123456789",
			expectURL: "https://infra-api.jp.nr-data.net",
			staging:   false,
			fedramp:   false,
		},
		// two letter region jp, staging
		{
			license:   "jpxxxx6789012345678901234567890123456789",
			expectURL: "https://staging-infra-api.jp.nr-data.net",
			staging:   true,
			fedramp:   false,
		},
		// non-region license, fedramp true
		{license: "0123456789012345678901234567890123456789", expectURL: "https://gov-infra-api.newrelic.com", staging: false, fedramp: true},
	}

	for _, tc := range testcases {
		u := calculateCollectorURL(tc.license, tc.staging, tc.fedramp)
		c.Assert(u, Equals, tc.expectURL)
	}
}

func (s *ConfigSuite) TestCalculateDimensionalMetricURL(c *C) {
	testCases := []struct {
		name         string
		license      string
		collectorURL string
		staging      bool
		fedramp      bool
		want         string
	}{
		{
			"Default URL, no region license, no collector URL",
			"0123456789012345678901234567890123456789",
			"",
			false,
			false,
			"https://metric-api.newrelic.com",
		},
		{
			"Staging URL, no region license, no collector URL",
			"0123456789012345678901234567890123456789",
			"",
			true,
			false,
			"https://staging-metric-api.newrelic.com",
		},
		{
			"Default URL, eu license region, no collector URL",
			"eu01xx6789012345678901234567890123456789",
			"",
			false,
			false,
			"https://metric-api.eu.newrelic.com",
		},
		{
			"Staging URL, eu license region, no collector URL",
			"eu01xx6789012345678901234567890123456789",
			"",
			true,
			false,
			"https://staging-metric-api.eu.newrelic.com",
		},
		{
			"Default URL, jp license region, no collector URL",
			"jpxxxx6789012345678901234567890123456789",
			"",
			false,
			false,
			"https://metric-api.jp.nr-data.net",
		},
		{
			"Staging URL, jp license region, no collector URL",
			"jpxxxx6789012345678901234567890123456789",
			"",
			true,
			false,
			"https://staging-metric-api.jp.nr-data.net",
		},
		{
			"Default URL, fedramp flag, no collector URL",
			"0123456789012345678901234567890123456789",
			"",
			false,
			true,
			"https://gov-metric-api.newrelic.com",
		},
		{
			"Staging flag prevails over fedramp one",
			"0123456789012345678901234567890123456789",
			"",
			true,
			true,
			"https://staging-metric-api.newrelic.com",
		},
	}

	for _, tc := range testCases {
		u := calculateDimensionalMetricURL(tc.collectorURL, tc.license, tc.staging, tc.fedramp)
		c.Assert(u, Equals, tc.want)
	}
}

//nolint:exhaustruct
func (s *ConfigSuite) TestCalculateIdentityURL(c *C) {
	testcases := []struct {
		license   string
		expectURL string
		staging   bool
		fedramp   bool
	}{
		// non-region license
		{license: "0123456789012345678901234567890123456789", expectURL: defaultIdentityURL, staging: false},
		// non-region license
		{license: "0123456789012345678901234567890123456789", expectURL: defaultIdentityStagingURL, staging: true},
		// four letter region
		{license: "eu01xx6789012345678901234567890123456789", expectURL: defaultIdentityURLEu, staging: false},
		// four letter region
		{license: "eu01xx6789012345678901234567890123456789", expectURL: defaultIdentityStagingURLEu, staging: true},
		// two letter region jp
		{
			license:   "jpxxxx6789012345678901234567890123456789",
			expectURL: fmt.Sprintf(baseIdentityURLRegion, "jp"),
			staging:   false, fedramp: false,
		},
		// two letter region jp, staging
		{
			license:   "jpxxxx6789012345678901234567890123456789",
			expectURL: fmt.Sprintf(baseIdentityStagingURLRegion, "jp"),
			staging:   true, fedramp: false,
		},
		// five letter region
		{license: "gov01x6789012345678901234567890123456789", expectURL: defaultIdentityURL, staging: false},
		// five letter region
		{license: "gov01x6789012345678901234567890123456789", expectURL: defaultIdentityStagingURL, staging: true},
		// non-region license, fedramp true
		{license: "0123456789012345678901234567890123456789", expectURL: defaultSecureFedralIdentityURL, staging: false, fedramp: true},
	}

	for _, tc := range testcases {
		c.Assert(calculateIdentityURL(tc.license, tc.staging, tc.fedramp), Equals, tc.expectURL)
	}
}

//nolint:exhaustruct
func (s *ConfigSuite) TestCalculateCmdChannelURL(c *C) {
	testcases := []struct {
		license   string
		expectURL string
		staging   bool
		fedramp   bool
	}{
		// non-region license
		{license: "0123456789012345678901234567890123456789", expectURL: defaultCmdChannelURL, staging: false},
		// non-region license
		{license: "0123456789012345678901234567890123456789", expectURL: defaultCmdChannelStagingURL, staging: true},
		// four letter region
		{license: "eu01xx6789012345678901234567890123456789", expectURL: defaultCmdChannelURLEu, staging: false},
		// four letter region
		{license: "eu01xx6789012345678901234567890123456789", expectURL: defaultCmdChannelStagingURLEu, staging: true},
		// two letter region jp
		{
			license:   "jpxxxx6789012345678901234567890123456789",
			expectURL: fmt.Sprintf(baseCmdChannelURLRegion, "jp"),
			staging:   false, fedramp: false,
		},
		// two letter region jp, staging
		{
			license:   "jpxxxx6789012345678901234567890123456789",
			expectURL: fmt.Sprintf(baseCmdChannelStagingURLRegion, "jp"),
			staging:   true, fedramp: false,
		},
		// five letter region
		{license: "gov01x6789012345678901234567890123456789", expectURL: defaultCmdChannelURL, staging: false},
		// five letter region
		{license: "gov01x6789012345678901234567890123456789", expectURL: defaultCmdChannelStagingURL, staging: true},
		// non-region license, fedramp true
		{license: "0123456789012345678901234567890123456789", expectURL: defaultSecureFedralCmdChannelURL, staging: false, fedramp: true},
	}

	for _, tc := range testcases {
		c.Assert(calculateCmdChannelURL(tc.license, tc.staging, tc.fedramp), Equals, tc.expectURL)
	}
}

func TestPublicFields_ReturnsErrorOnNilConfig(t *testing.T) {
	var config *Config

	_, err := config.PublicFields()
	assert.Error(t, err)
}

func TestPublicFields_Empty(t *testing.T) {
	var config Config

	_, err := config.PublicFields()
	assert.NoError(t, err)
}

func TestPublicFields_New(t *testing.T) {
	config := NewConfig()

	_, err := config.PublicFields()
	assert.NoError(t, err)
}

func TestPublicFields_HidePrivate(t *testing.T) {
	config := NewConfig()
	config.CollectorURL = "test"

	actual, err := config.PublicFields()
	assert.NoError(t, err)

	_, exists := actual["collector_url"]
	assert.False(t, exists)
}

func TestPublicFields_Public(t *testing.T) {
	config := NewConfig()
	config.Proxy = "test"

	actual, err := config.PublicFields()
	assert.NoError(t, err)

	actualVal, exists := actual["proxy"]
	assert.True(t, exists)
	assert.Equal(t, "test", actualVal)
}

func TestPublicFields_DereferencePointers(t *testing.T) {
	config := NewConfig()
	b := true
	config.EnableProcessMetrics = &b

	actual, err := config.PublicFields()
	assert.NoError(t, err)

	actualVal, exists := actual["enable_process_metrics"]
	assert.True(t, exists)
	assert.Equal(t, "true", actualVal)
}

func TestPublicFields_Obfuscate(t *testing.T) {
	config := NewConfig()
	config.License = "testabcd"

	actual, err := config.PublicFields()
	assert.NoError(t, err)

	actualVal, exists := actual["license_key"]
	assert.True(t, exists)
	assert.Equal(t, "<HIDDEN>", actualVal)
}

func TestPublicFields_AgentControlManagedEnvVars(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		yamlOption string
		setValue   func(cfg *Config)
		expected   string
	}{
		{
			name:       "agent_dir",
			yamlOption: "agent_dir",
			setValue:   func(cfg *Config) { cfg.AgentDir = "/opt/ac/newrelic-infra" },
			expected:   "/opt/ac/newrelic-infra",
		},
		{
			name:       "safe_bin_dir",
			yamlOption: "safe_bin_dir",
			setValue:   func(cfg *Config) { cfg.SafeBinDir = "/opt/ac/safe-bin" },
			expected:   "/opt/ac/safe-bin",
		},
		{
			name:       "plugin_dir",
			yamlOption: "plugin_dir",
			setValue:   func(cfg *Config) { cfg.PluginDir = "/opt/ac/integrations.d" },
			expected:   "/opt/ac/integrations.d",
		},
		{
			name:       "logging_configs_dir",
			yamlOption: "logging_configs_dir",
			setValue:   func(cfg *Config) { cfg.LoggingConfigsDir = "/opt/ac/logging.d" },
			expected:   "/opt/ac/logging.d",
		},
		{
			name:       "logging_home_dir",
			yamlOption: "logging_home_dir",
			setValue:   func(cfg *Config) { cfg.LoggingHomeDir = "/opt/ac/logging" },
			expected:   "/opt/ac/logging",
		},
		{
			name:       "logging_bin_dir",
			yamlOption: "logging_bin_dir",
			setValue:   func(cfg *Config) { cfg.LoggingBinDir = "/opt/ac/logging-bin" },
			expected:   "/opt/ac/logging-bin",
		},
		{
			name:       "custom_plugin_installation_dir",
			yamlOption: "custom_plugin_installation_dir",
			setValue:   func(cfg *Config) { cfg.CustomPluginInstallationDir = "/opt/ac/newrelic-integrations" },
			expected:   "/opt/ac/newrelic-integrations",
		},
		{
			name:       "agent_temp_dir",
			yamlOption: "agent_temp_dir",
			setValue:   func(cfg *Config) { cfg.AgentTempDir = "/opt/ac/tmp" },
			expected:   "/opt/ac/tmp",
		},
		{
			name:       "status_server_enabled",
			yamlOption: "status_server_enabled",
			setValue:   func(cfg *Config) { cfg.StatusServerEnabled = true },
			expected:   "true",
		},
		{
			name:       "status_server_port",
			yamlOption: "status_server_port",
			setValue:   func(cfg *Config) { cfg.StatusServerPort = 18003 },
			expected:   "18003",
		},
		{
			name:       "integrations_health_enabled",
			yamlOption: "integrations_health_enabled",
			setValue:   func(cfg *Config) { cfg.IntegrationsHealthEnabled = true },
			expected:   "true",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			cfg := NewConfig()
			testCase.setValue(cfg)

			fields, err := cfg.PublicFields()
			require.NoError(t, err)

			actual, exists := fields[testCase.yamlOption]
			assert.True(t, exists, "%s should be reported in inventory's public fields", testCase.yamlOption)
			assert.Equal(t, testCase.expected, actual)
		})
	}
}

func TestConfig_SetBoolValueByYamlAttribute(t *testing.T) {
	c := &Config{
		ConnectEnabled: false,
	}
	if err := c.SetBoolValueByYamlAttribute("connect_enabled", true); err != nil {
		t.Errorf("unable to update config value: %s", err)
	}
	assert.True(t, c.ConnectEnabled)
	assert.Error(t, c.SetBoolValueByYamlAttribute("no_a_value", false))
}

//nolint:varnamelen
func (s *ConfigSuite) Test_ParseIncludeMatchingRules(c *C) {
	config := `
license_key: test
include_matching_metrics:
  process.name:
    - test
    - other-test
  process.executable:
    - regex "^some-process" 
`
	f, err := os.CreateTemp("", "include_matching_rules_config_test")
	c.Assert(err, IsNil)
	_, err = f.WriteString(config)
	c.Assert(err, IsNil)
	_ = f.Close()
	defer func(f *os.File) {
		err = os.Remove(f.Name())
		c.Assert(err, IsNil)
	}(f)

	cfg, err := LoadConfig(f.Name())
	c.Assert(err, IsNil)
	c.Assert(cfg.IncludeMetricsMatchers, HasLen, 2)
	c.Assert(cfg.IncludeMetricsMatchers["process.name"], HasLen, 2)
	c.Assert(cfg.IncludeMetricsMatchers["process.executable"], HasLen, 1)
}

func Test_ParseIncludeMatchingRule_EnvVar(t *testing.T) {
	os.Setenv("NRIA_INCLUDE_MATCHING_METRICS", "process.name:\n - regex \"kube*\" \n")
	defer os.Unsetenv("NRIA_INCLUDE_MATCHING_METRICS")

	configStr := "license_key: abc123"
	f, err := ioutil.TempFile("", "yaml_config_test")
	assert.NoError(t, err)
	f.WriteString(configStr)
	f.Close()

	cfg, err := LoadConfig(f.Name())
	assert.NoError(t, err)
	expected := IncludeMetricsMap{"process.name": []string{"regex \"kube*\""}}
	assert.True(t, reflect.DeepEqual(cfg.IncludeMetricsMatchers, expected))
}

func TestLoadYamlConfig_withDatabindJSONVariables(t *testing.T) {
	yamlData := []byte(`
variables:
  var1:
    test:
      value: "10.0.2.2:8888"
staging: true
license_key: "xxx"
proxy: ${var1}
verbose: 0
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)
	defer os.Remove(tmp.Name())

	cfg, err := LoadConfig(tmp.Name())

	require.NoError(t, err)

	assert.True(t, cfg.Staging)
	assert.Equal(t, "xxx", cfg.License)
	assert.Equal(t, "10.0.2.2:8888", cfg.Proxy)
	assert.Equal(t, LogLevelInfo, cfg.Log.Level)
}

func TestLoadYamlConfig_disablePluginDefaultDirScan(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		yaml string
		want bool
	}{
		{
			// Customer does not set the option: it must default to false so the agent keeps scanning
			// the default integration dirs (backward compatible).
			name: "omitted defaults to false",
			yaml: `license_key: "xxx"`,
			want: false,
		},
		{
			name: "explicitly enabled",
			yaml: "license_key: \"xxx\"\ndisable_plugin_default_dir_scan: true",
			want: true,
		},
		{
			name: "explicitly disabled",
			yaml: "license_key: \"xxx\"\ndisable_plugin_default_dir_scan: false",
			want: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tmp, err := createTestFile([]byte(testCase.yaml))
			require.NoError(t, err)

			defer os.Remove(tmp.Name())

			cfg, err := LoadConfig(tmp.Name())
			require.NoError(t, err)

			assert.Equal(t, testCase.want, cfg.DisablePluginDefaultDirScan)
		})
	}
}

func TestLoadYamlConfig_integrationsHealthEnabled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		yaml string
		want bool
	}{
		{
			// The feature is opt-in: customers that don't set the option must not get it.
			name: "omitted defaults to false",
			yaml: `license_key: "xxx"`,
			want: false,
		},
		{
			name: "explicitly enabled",
			yaml: "license_key: \"xxx\"\nintegrations_health_enabled: true",
			want: true,
		},
		{
			name: "explicitly disabled",
			yaml: "license_key: \"xxx\"\nintegrations_health_enabled: false",
			want: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tmp, err := createTestFile([]byte(testCase.yaml))
			require.NoError(t, err)

			defer os.Remove(tmp.Name())

			cfg, err := LoadConfig(tmp.Name())
			require.NoError(t, err)

			assert.Equal(t, testCase.want, cfg.IntegrationsHealthEnabled)
		})
	}
}

// Not parallel: t.Setenv can't be used from parallel tests, as the environment is shared by the whole process.
func TestLoadConfig_integrationsHealthEnabledFromEnv(t *testing.T) {
	t.Setenv("NRIA_INTEGRATIONS_HEALTH_ENABLED", "true")

	tmp, err := createTestFile([]byte(`license_key: "xxx"`))
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	cfg, err := LoadConfig(tmp.Name())
	require.NoError(t, err)

	assert.True(t, cfg.IntegrationsHealthEnabled)
}

func TestLoadYamlConfig_safeDirCheckEnabled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		yaml string
		want bool
	}{
		{
			name: "omitted defaults to true",
			yaml: `license_key: "xxx"`,
			want: true,
		},
		{
			name: "explicitly enabled",
			yaml: "license_key: \"xxx\"\nsafe_dir_check_enabled: true",
			want: true,
		},
		{
			name: "explicitly disabled",
			yaml: "license_key: \"xxx\"\nsafe_dir_check_enabled: false",
			want: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tmp, err := createTestFile([]byte(testCase.yaml))
			require.NoError(t, err)

			defer os.Remove(tmp.Name())

			cfg, err := LoadConfig(tmp.Name())
			require.NoError(t, err)

			assert.Equal(t, testCase.want, cfg.SafeDirCheckEnabled)
		})
	}
}

// TestNormalizeConfig_disablePluginDefaultDirScan verifies the flag drops the default (standalone)
// integration config dirs and the legacy newrelic-infra-plugins.yml files, keeping only plugin_dir.
func TestNormalizeConfig_disablePluginDefaultDirScan(t *testing.T) {
	t.Parallel()

	const (
		pluginDir = "/ac/integrations.d"
		agentDir  = "/var/db/newrelic-infra"
	)

	agentConfigDir := filepath.Join(agentDir, defaultPluginActiveConfigsDir)

	loadWith := func(t *testing.T, disable bool) *Config {
		t.Helper()

		yamlData := fmt.Sprintf(
			"license_key: \"xxx\"\nagent_dir: %q\nplugin_dir: %q\ndisable_plugin_default_dir_scan: %t",
			agentDir, pluginDir, disable)

		tmp, err := createTestFile([]byte(yamlData))
		require.NoError(t, err)

		defer os.Remove(tmp.Name())

		cfg, err := LoadConfig(tmp.Name())
		require.NoError(t, err)

		return cfg
	}

	t.Run("standalone scans default config dirs and legacy plugin files", func(t *testing.T) {
		t.Parallel()

		cfg := loadWith(t, false)

		// agentConfigDir (agent_dir/integrations.d) is platform-independent and always appended in
		// standalone mode; defaultPluginInstanceDir is only set on Linux/Windows, so we don't assert it here.
		assert.Contains(t, cfg.PluginInstanceDirs, pluginDir)
		assert.Contains(t, cfg.PluginInstanceDirs, agentConfigDir)
		assert.Equal(t, defaultPluginConfigFiles, cfg.PluginConfigFiles)
	})

	t.Run("managed mode keeps only plugin_dir and drops legacy plugin files", func(t *testing.T) {
		t.Parallel()

		cfg := loadWith(t, true)

		assert.Equal(t, []string{pluginDir}, cfg.PluginInstanceDirs)
		assert.NotContains(t, cfg.PluginInstanceDirs, defaultPluginInstanceDir)
		assert.NotContains(t, cfg.PluginInstanceDirs, agentConfigDir)
		assert.Empty(t, cfg.PluginConfigFiles)
	})
}

func TestLoadYamlConfig_withLogVariables(t *testing.T) {
	yamlData := []byte(`
log:
  file: agent.log
  format: json
  level: smart
  stdout: true
  smart_level_entry_limit: 5
license_key: "xxx"
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	cfg, err := LoadConfig(tmp.Name())

	require.NoError(t, err)

	assert.Equal(t, "xxx", cfg.License)
	assert.Equal(t, "agent.log", cfg.LogFile)
	assert.Equal(t, "json", cfg.LogFormat)
	assert.True(t, cfg.LogToStdout)
	assert.Equal(t, 5, cfg.SmartVerboseModeEntryLimit)
	assert.Equal(t, SmartVerboseLogging, cfg.Verbose)
	assert.Equal(t, LogLevelSmart, cfg.Log.Level)
}

func TestLoadYamlConfig_withLogFormat(t *testing.T) {
	t.Parallel()

	yamlData := []byte(`
log:
  file: agent.log
  format: json
  stdout: true
  smart_level_entry_limit: 5
license_key: "xxx"
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	cfg, err := LoadConfig(tmp.Name())

	require.NoError(t, err)

	assert.Equal(t, "xxx", cfg.License)
	assert.Equal(t, "agent.log", cfg.LogFile)
	assert.Equal(t, "json", cfg.LogFormat)
	assert.True(t, cfg.LogToStdout)
	assert.Equal(t, 5, cfg.SmartVerboseModeEntryLimit)
	assert.Equal(t, LogLevelWarn, cfg.Log.Level)
}

func TestLoadLogConfig_HasIncludeFilter(t *testing.T) {
	testCases := []struct {
		name     string
		yamlCfg  string
		expected bool
	}{
		{
			name: "WhenOnIncludes",
			yamlCfg: `
log:
  include_filters:
    "traces":
      - "supervisor"
`,
			expected: true,
		},
		{
			name: "WhenOnIncludesWithWildcardValue",
			yamlCfg: `
log:
  include_filters:
    "traces":
      - "*"
`,
			expected: true,
		},
		{
			name: "WhenWildcardAsKey",
			yamlCfg: `
log:
  include_filters:
    - "*":
`,
			expected: false,
		},
		{
			name: "WhenNotIncluded",
			yamlCfg: `
log:
  include_filters:
`,
			expected: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tmp, err := createTestFile([]byte(testCase.yamlCfg))
			require.NoError(t, err)

			cfg, err := LoadConfig(tmp.Name())
			assert.Equal(t, testCase.expected, cfg.Log.HasIncludeFilter(TracesFieldName, SupervisorTrace))
			os.Remove(tmp.Name())
		})
	}
}

func TestLoadLogConfig_BackwardsCompatability(t *testing.T) {
	toPtr := func(a bool) *bool {
		return &a
	}
	logConfigs := []struct {
		name    string
		c       Config
		verbose int
	}{
		{"Empty configuration", Config{Log: LogConfig{}}, NonVerboseLogging},
		{"Debug and forward disabled", Config{Log: LogConfig{Level: "debug", Forward: toPtr(false)}}, VerboseLogging},
		{"Debug and forward enabled", Config{Log: LogConfig{Level: "debug", Forward: toPtr(true)}}, TroubleshootLogging},
		{"Trace and forward disabled", Config{Log: LogConfig{Level: "trace", Forward: toPtr(false)}}, TraceLogging},
		{"Trace and forward enabled", Config{Log: LogConfig{Level: "trace", Forward: toPtr(true)}}, TraceTroubleshootLogging},
	}

	for i := range logConfigs {
		tt := &logConfigs[i]
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, NonVerboseLogging, tt.c.Verbose)
			tt.c.loadLogConfig()
			assert.Equal(t, tt.verbose, tt.c.Verbose)
		})
	}
}

func TestLoadLogConfig_Populate(t *testing.T) {
	// TODO: migrate to generic function with go1.18
	boolPtr := func(a bool) *bool {
		return &a
	}
	intPtr := func(a int) *int {
		return &a
	}
	//nolint:exhaustruct,exhaustruct_v5,goconst,lll,modernize // each case sets only the fields it exercises
	configs := []struct {
		name              string
		c                 Config
		expectedLogConfig LogConfig
	}{
		{"Verbose disabled (info level) and custom log file", Config{Verbose: 0, LogFile: "agent.log"}, LogConfig{Level: LogLevelInfo, File: "agent.log", ToStdout: boolPtr(false), Forward: boolPtr(false), ExcludeFilters: LogFilters{"traces": []interface{}{"supervisor", "feature", "process"}, "component": []interface{}{"integration-errors"}}, SmartLevelEntryLimit: intPtr(0), Rotate: loadDefaultLogRotation()}},
		{"Smart Verbose enabled with defined limit", Config{Verbose: 2, SmartVerboseModeEntryLimit: 200}, LogConfig{Level: LogLevelSmart, File: "", ToStdout: boolPtr(false), Forward: boolPtr(false), ExcludeFilters: LogFilters{"traces": []interface{}{"supervisor", "feature", "process"}, "component": []interface{}{"integration-errors"}}, SmartLevelEntryLimit: intPtr(200), Rotate: loadDefaultLogRotation()}},
		{"Forward Verbose enabled and stdout", Config{Verbose: 3, LogToStdout: true}, LogConfig{Level: LogLevelDebug, File: "", ToStdout: boolPtr(true), Forward: boolPtr(true), ExcludeFilters: LogFilters{"traces": []interface{}{"supervisor", "feature", "process"}, "component": []interface{}{"integration-errors"}}, SmartLevelEntryLimit: intPtr(0), Rotate: loadDefaultLogRotation()}},
		{"Trace Verbose enabled and file", Config{Verbose: 4, LogFile: "agent.log"}, LogConfig{Level: LogLevelTrace, File: "agent.log", ToStdout: boolPtr(false), Forward: boolPtr(false), ExcludeFilters: LogFilters{"traces": []interface{}{"supervisor", "feature", "process"}, "component": []interface{}{"integration-errors"}}, SmartLevelEntryLimit: intPtr(0), Rotate: loadDefaultLogRotation()}},
	}

	for i := range configs {
		tt := &configs[i]
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.c.loadLogConfig()
			assert.Equal(t, tt.expectedLogConfig, tt.c.Log)
		})
	}
}

func TestLoadNtpConfig(t *testing.T) {
	testCases := []struct {
		name     string
		yamlCfg  string
		expected NtpConfig
	}{
		{
			name:    "Default",
			yamlCfg: ``,
			expected: NtpConfig{
				Enabled:  defaultNtpEnabled,
				Pool:     defaultNtpPool,
				Timeout:  defaultNtpTimeout,
				Interval: defaultNtpInterval,
			},
		},
		{
			name: "Disabled",
			yamlCfg: `
ntp_metrics:
  enabled: false
`,
			expected: NtpConfig{
				Enabled:  false,
				Pool:     defaultNtpPool,
				Timeout:  defaultNtpTimeout,
				Interval: defaultNtpInterval,
			},
		},
		{
			name: "Custom server pool, interval and timeout",
			yamlCfg: `
ntp_metrics:
  pool:
    - "one.server.com"
    - "two.server.com"
    - "three.server.com"
  interval: 10
  timeout: 300
`,
			expected: NtpConfig{
				Enabled:  defaultNtpEnabled,
				Pool:     []string{"one.server.com", "two.server.com", "three.server.com"},
				Timeout:  300,
				Interval: 10,
			},
		},
		{
			name: "Custom server pool, interval and timeout",
			yamlCfg: `
ntp_metrics:
  enabled: true
  pool:
    - "one.server.com"
    - "two.server.com"
    - "three.server.com"
  interval: 10
  timeout: 300
`,
			expected: NtpConfig{
				Enabled:  true,
				Pool:     []string{"one.server.com", "two.server.com", "three.server.com"},
				Timeout:  300,
				Interval: 10,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tmp, err := createTestFile([]byte(testCase.yamlCfg))
			require.NoError(t, err)

			cfg, err := LoadConfig(tmp.Name())
			assert.Equal(t, testCase.expected, cfg.NtpMetrics)
			os.Remove(tmp.Name())
		})
	}
}

func TestLoadYamlConfig_withDatabindAndEnvVars(t *testing.T) {
	yamlData := []byte(`
variables:
  license:
    test:
      value: {{ SOME_LICENSE }}
license_key: ${license}
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)
	defer os.Remove(tmp.Name())

	os.Setenv("SOME_LICENSE", "XXX")
	cfg, err := LoadConfig(tmp.Name())
	os.Unsetenv("SOME_LICENSE")

	require.NoError(t, err)
	assert.Equal(t, "XXX", cfg.License)
}

func TestLoadYamlConfig_withDatabindNotUsed(t *testing.T) {
	yamlData := []byte(`
variables:
  license:
    test:
      value: XXX
license_key: YYY
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	cfg, err := LoadConfig(tmp.Name())

	require.NoError(t, err)
	assert.Equal(t, "YYY", cfg.License)
}

func TestLoadYamlConfig_withDatabindNotUsedEnvVarsUsed(t *testing.T) {
	yamlData := []byte(`
variables:
  license:
    test:
      value: {{ SOME_LICENSE }}
license_key: YYY
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	os.Setenv("SOME_LICENSE", "XXX")
	cfg, err := LoadConfig(tmp.Name())

	os.Unsetenv("SOME_LICENSE")

	require.NoError(t, err)
	assert.Equal(t, "YYY", cfg.License)
}

func TestLoadYamlConfig_withDatabindReload(t *testing.T) {
	yamlData := []byte(`
variables:
  license:
    command:
      path: "sh"
      # Careful with escaping characters here
      args: ["-c", "echo $SOME_LICENSE"]
      passthrough_environment: ["SOME_LICENSE"]
    ttl: 1s
license_key: ${license}
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)
	defer os.Remove(tmp.Name())

	t.Setenv("SOME_LICENSE", "AAA")
	cfg, err := LoadConfig(tmp.Name())
	require.NoError(t, err)
	assert.Equal(t, "AAA", cfg.License)

	t.Setenv("SOME_LICENSE", "BBB")
	refreshedCfg := cfg.Provide()

	assert.Equal(t, "AAA", refreshedCfg.License, "ttl didn't expire for AAA")

	time.Sleep(2 * time.Second)
	refreshedCfg = cfg.Provide()
	assert.Equal(t, "BBB", refreshedCfg.License, "ttl expired for AAA and value should be updated")

	refreshedCfg = cfg.Provide()
	assert.Equal(t, "BBB", refreshedCfg.License, "ttl didn't expire for BBB")
}

func TestLoadYamlConfig_multipleRefreshesInARow(t *testing.T) {
	yamlData := []byte(`
variables:
  license:
    command:
      path: "sh"
      # Careful with escaping characters here
      args: ["-c", "echo $SOME_LICENSE"]
      passthrough_environment: ["SOME_LICENSE"]
    ttl: 1s
license_key: ${license}
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	t.Setenv("SOME_LICENSE", "AAA")
	cfg, err := LoadConfig(tmp.Name())
	require.NoError(t, err)
	assert.Equal(t, "AAA", cfg.License)

	refreshedCfg := cfg.Provide().Provide().Provide().Provide().Provide()

	assert.Equal(t, "AAA", refreshedCfg.License, "ttl didn't expire for AAA")
}

func BenchmarkDatabindRefresh(b *testing.B) {
	yamlData := []byte(`
variables:
  license:
    command:
      path: "sh"
      # Careful with escaping characters here
      args: ["-c", "echo $SOME_LICENSE"]
      passthrough_environment: ["SOME_LICENSE"]
    ttl: 0.1s
license_key: ${license}
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(b, err)

	defer os.Remove(tmp.Name())

	b.Setenv("SOME_LICENSE", "XXX")
	cfg, err := LoadConfig(tmp.Name())

	for i := 0; i < b.N; i++ {
		cfg = cfg.Provide()
	}
}

func BenchmarkDatabindDaisyChainedRefresh(b *testing.B) {
	yamlData := []byte(`
variables:
  license:
    command:
      path: "sh"
      # Careful with escaping characters here
      args: ["-c", "echo $SOME_LICENSE"]
      passthrough_environment: ["SOME_LICENSE"]
    ttl: 0.1s
license_key: ${license}
`)

	tmp, err := createTestFile(yamlData)
	require.NoError(b, err)

	defer os.Remove(tmp.Name())

	b.Setenv("SOME_LICENSE", "XXX")
	cfg, err := LoadConfig(tmp.Name())
	require.NoError(b, err)

	for i := 0; i < b.N; i++ {
		cfg = cfg.Provide()
	}
}

func TestLoadLogConfig_CloudProviders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		yamlCfg  string
		expected string
	}{
		{
			name: "Valid cloud",
			yamlCfg: `
license_key: "xxx"
cloud_provider: aws
`,
			expected: "aws",
		},
		{
			name: "Invalid cloud",
			yamlCfg: `
license_key: "xxx"
cloud_provider: kubernetes
`,
			expected: defaultCloudProvider,
		},
		{
			name: "No cloud",
			yamlCfg: `
license_key: "xxx"
cloud_provider: no_cloud
`,
			expected: defaultCloudProvider,
		},
		{
			name: "Cloud config unset",
			yamlCfg: `
license_key: "xxx"
`,
			expected: defaultCloudProvider,
		},
	}

	for _, tt := range testCases {
		testCase := tt

		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			tmp, err := createTestFile([]byte(testCase.yamlCfg))
			require.NoError(t, err)

			cfg, err := LoadConfig(tmp.Name())
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, cfg.CloudProvider)
			os.Remove(tmp.Name())
		})
	}
}

func createTestFile(data []byte) (*os.File, error) {
	tmp, err := os.CreateTemp("", "loadconfig")
	if err != nil {
		return nil, err
	}
	_, err = tmp.Write(data)
	if err != nil {
		return nil, err
	}
	tmp.Close()
	return tmp, nil
}

func TestNrDomainForRegion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		prefix string
		want   string
	}{
		{"empty prefix (US)", "", oldNRDomain},
		{"eu region", "eu.", oldNRDomain},
		{"jp region", "jp.", newNRDomain},
		{"jp subregion jp01", "jp01.", newNRDomain},
		{"single char prefix", "j", oldNRDomain},
	}
	for _, tc := range cases {
		testCase := tc
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, nrDomainForRegion(tc.prefix))
		})
	}
}

// A config without a log section must still get the platform default log
// rotation. Before the fix the default was only applied when the file had a
// log section.
func TestLoadLogConfig_DefaultRotationWithoutLogSection(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		yamlCfg string
	}{
		{
			name:    "OnlyLicenseKey",
			yamlCfg: "license_key: abc123\n",
		},
		{
			name:    "LicenseKeyAndLegacyLogOptions",
			yamlCfg: "license_key: abc123\nlog_format: json\n",
		},
		{
			name:    "WithLogSectionWithoutRotate",
			yamlCfg: "license_key: abc123\nlog:\n  level: info\n",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tmp, err := createTestFile([]byte(testCase.yamlCfg))
			require.NoError(t, err)

			defer os.Remove(tmp.Name())

			cfg, err := LoadConfig(tmp.Name())
			require.NoError(t, err)

			assert.True(t, cfg.Log.Rotate.IsSet())
			assert.Equal(t, loadDefaultLogRotation(), cfg.Log.Rotate)
		})
	}
}

func TestLoadLogConfig_ExplicitRotationIsKeptWithoutOtherLogOptions(t *testing.T) {
	t.Parallel()

	tmp, err := createTestFile([]byte("license_key: abc123\nlog:\n  rotate:\n    max_size_mb: 10\n    max_files: 2\n"))
	require.NoError(t, err)

	defer os.Remove(tmp.Name())

	cfg, err := LoadConfig(tmp.Name())
	require.NoError(t, err)

	require.True(t, cfg.Log.Rotate.IsSet())
	assert.Equal(t, 10, *cfg.Log.Rotate.MaxSizeMb)
	assert.Equal(t, 2, cfg.Log.Rotate.MaxFiles)
}
