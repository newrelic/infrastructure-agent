// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package v4

//nolint:gci
import (
	"crypto/rand"
	"fmt"
	"io/ioutil"
	"math"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/newrelic/infrastructure-agent/internal/agent/cmdchannel/fflag"
	"github.com/newrelic/infrastructure-agent/internal/feature_flags"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/executor"
	"github.com/newrelic/infrastructure-agent/internal/testhelpers"
	"github.com/newrelic/infrastructure-agent/pkg/config"
	"github.com/newrelic/infrastructure-agent/pkg/entity"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/v4/logs"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFBSupervisorConfig_IsLogForwarderAvailable(t *testing.T) {
	// GIVEN
	file, err := ioutil.TempFile("", "nr_fb_config")
	if err != nil {
		assert.FailNow(t, "Could not create temporary testing file")
	}
	existing := file.Name()
	nonExisting := "non-existing-file"

	// GIVEN / THEN
	tests := []struct {
		name string
		cfg  fBSupervisorConfig
		want bool
	}{
		{
			"incorrect: all non-existing",
			fBSupervisorConfig{
				fluentBitExePath:     nonExisting,
				FluentBitNRLibPath:   nonExisting,
				FluentBitParsersPath: nonExisting,
				ConfTemporaryFolder:  os.TempDir(),
			},
			false,
		},
		{
			"incorrect: NR lib and parsers do not exist",
			fBSupervisorConfig{
				fluentBitExePath:     existing,
				FluentBitNRLibPath:   nonExisting,
				FluentBitParsersPath: nonExisting,
				ConfTemporaryFolder:  os.TempDir(),
			},
			false,
		},
		{
			"incorrect: parsers doesn't exist",
			fBSupervisorConfig{
				fluentBitExePath:     existing,
				FluentBitNRLibPath:   existing,
				FluentBitParsersPath: nonExisting,
				ConfTemporaryFolder:  os.TempDir(),
			},
			false,
		},
		{
			"correct configuration",
			fBSupervisorConfig{
				fluentBitExePath:     existing,
				FluentBitNRLibPath:   existing,
				FluentBitParsersPath: existing,
				ConfTemporaryFolder:  os.TempDir(),
			},
			true,
		},
	}

	// WHEN
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			available := tt.cfg.IsLogForwarderAvailable()

			assert.Equal(t, tt.want, available)
		})
	}

	// Teardown
	file.Close()
	if err := os.Remove(existing); err != nil {
		assert.FailNow(t, "Could not remove temporary test file")
	}
}

func TestFBSupervisorConfig_LicenseKeyShouldBePassedAsEnvVar(t *testing.T) {
	t.Parallel()

	fbConf := fBSupervisorConfig{ConfTemporaryFolder: os.TempDir()} //nolint:exhaustruct,exhaustruct_v5
	bypassIsLogForwarderAvailable(t, &fbConf)

	agentIdentity := func() entity.Identity {
		return entity.Identity{ID: 13}
	}
	hostnameResolver := testhelpers.NewFakeHostnameResolver("full_hostname", "short_hostname", nil)
	license := "some_license"
	c := config.LogForward{License: license, Troubleshoot: config.Troubleshoot{Enabled: true}}

	confLoader := logs.NewFolderLoader(c, agentIdentity, hostnameResolver)
	executorBuilder := buildFbExecutor(fbConf, confLoader)

	exec, err := executorBuilder()
	require.NoError(t, err)

	assert.Contains(t, exec.(*executor.Executor).Cfg.Environment, "NR_LICENSE_KEY_ENV_VAR")       // nolint:forcetypeassert
	assert.Equal(t, exec.(*executor.Executor).Cfg.Environment["NR_LICENSE_KEY_ENV_VAR"], license) //nolint:forcetypeassert
}

func Test_ConfigTemporaryFolderCreation(t *testing.T) {
	t.Parallel()

	randNumber, err := rand.Int(rand.Reader, big.NewInt(math.MaxInt64))
	assert.NoError(t, err)

	termporaryFolderPath := path.Join(os.TempDir(), fmt.Sprintf("ConfigTemporaryFolderCreation_%d", randNumber))
	defer func() {
		os.Remove(termporaryFolderPath)
	}()

	fbConf := fBSupervisorConfig{ConfTemporaryFolder: termporaryFolderPath}
	bypassIsLogForwarderAvailable(t, &fbConf)

	agentIdentity := func() entity.Identity {
		return entity.Identity{ID: 13}
	}
	hostnameResolver := testhelpers.NewFakeHostnameResolver("full_hostname", "short_hostname", nil)
	c := config.LogForward{Troubleshoot: config.Troubleshoot{Enabled: true}}

	confLoader := logs.NewFolderLoader(c, agentIdentity, hostnameResolver)
	executorBuilder := buildFbExecutor(fbConf, confLoader)

	_, err = executorBuilder()
	require.NoError(t, err)
	assert.DirExists(t, termporaryFolderPath)
}

func TestRemoveFbConfigTempFiles(t *testing.T) {
	t.Parallel()
	configFiles := []struct {
		name    string
		content string
	}{
		{"nr_fb_config1", "nr_fb_lua_filter1,nr_fb_lua_filter2"},
		{"nr_fb_config2", ""},
		{"nr_fb_config3", "nr_fb_lua_filter3"},
		{"nr_fb_config4", "nr_fb_lua_filter0"},
		{"nr_fb_config5", ""},
		{"nr_fb_config6", ""},
		{"nr_fb_lua_filter1", ""},
		{"nr_fb_lua_filter2", ""},
		{"nr_fb_lua_filter3", ""},
		{"nr_fb_lua_filter4", ""},
	}

	tests := []struct {
		name                     string
		maxNumConfFiles          int
		expectedRemovedConfFiles []string
		expectedKeptConfFiles    []string
		wantErr                  bool
	}{
		{
			name:                     "No config files are removed",
			maxNumConfFiles:          10,
			expectedRemovedConfFiles: []string{},
			expectedKeptConfFiles:    []string{"nr_fb_config1", "nr_fb_config2", "nr_fb_config3", "nr_fb_config4", "nr_fb_config5", "nr_fb_config6", "nr_fb_lua_filter1", "nr_fb_lua_filter2", "nr_fb_lua_filter3", "nr_fb_lua_filter4"},
			wantErr:                  false,
		},
		{
			name:                     "Config file 1 and config lua files 1 and 2 are removed",
			maxNumConfFiles:          5,
			expectedRemovedConfFiles: []string{"nr_fb_config1", "nr_fb_lua_filter1", "nr_fb_lua_filter2"},
			expectedKeptConfFiles:    []string{"nr_fb_config2", "nr_fb_config3", "nr_fb_config4", "nr_fb_config5", "nr_fb_config6", "nr_fb_lua_filter3", "nr_fb_lua_filter4"},
			wantErr:                  false,
		},
		{
			name:                     "Config files 1, 2 and 3 and config lua files 1, 2 and 3 are removed",
			maxNumConfFiles:          3,
			expectedRemovedConfFiles: []string{"nr_fb_config1", "nr_fb_config2", "nr_fb_config3", "nr_fb_lua_filter1", "nr_fb_lua_filter2", "nr_fb_lua_filter3"},
			expectedKeptConfFiles:    []string{"nr_fb_config4", "nr_fb_config5", "nr_fb_config6", "nr_fb_lua_filter4"},
			wantErr:                  false,
		},
		{
			name:                     "Config files 1, 2, 3, 4 and 5 and config lua files 1, 2 and 3 are removed. Error removing non-existing lua file 0 referenced by config file 4.",
			maxNumConfFiles:          1,
			expectedRemovedConfFiles: []string{"nr_fb_config1", "nr_fb_config2", "nr_fb_config3", "nr_fb_config4", "nr_fb_config5", "nr_fb_lua_filter1", "nr_fb_lua_filter2", "nr_fb_lua_filter3"},
			expectedKeptConfFiles:    []string{"nr_fb_config6", "nr_fb_lua_filter4"},
			wantErr:                  true,
		},
	}

	for _, testItem := range tests {
		// Prevent the loop variable from being captured in the closure below
		test := testItem

		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// create temp directory and set it as default directory to use for temporary files
			tmpDir, err := os.MkdirTemp("", "TestRemoveFbConfigTempFiles")
			defer os.RemoveAll(tmpDir)
			if err != nil {
				assert.FailNow(t, "Could not create temporary testing directory")
			}

			// create config files in temp directory
			for _, file := range configFiles {
				addFile(t, tmpDir, file.name, file.content)
			}

			got, err := removeFbConfigTempFiles(tmpDir, test.maxNumConfFiles)
			if (err != nil) != test.wantErr {
				t.Errorf("removeFbConfigTempFiles() error = %v, wantErr %v", err, test.wantErr)

				return
			}

			// read the remaining config file names from the temp directory
			files, err := os.Open(tmpDir)
			require.NoError(t, err)
			keptConfTempFilenames, err := files.Readdirnames(0)
			require.NoError(t, err)

			assert.ElementsMatchf(t, test.expectedRemovedConfFiles, got, "Config files removed do not match")
			assert.ElementsMatchf(t, test.expectedKeptConfFiles, keptConfTempFilenames, "Config files kept do not match")
		})
	}
}

func addFile(t *testing.T, dir, name, contents string) {
	t.Helper()
	filePath := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(filePath, []byte(contents), 0o0600))
}

//nolint:funlen
func TestNewSupervisorConfig(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name                 string
		ffEnabled            bool
		ffExists             bool
		agentDir             string
		integrationsDir      string
		loggingBinDir        string
		fluentBitExePath     string
		fluentBitNRLibPath   string
		fluentBitParsersPath string
		fbVerbose            bool
		expectedPathLinux    string
		expectedPathWindows  string
	}{
		{
			name:                "configuration should rule with no ff",
			fluentBitExePath:    "fluentBitExePath",
			expectedPathLinux:   "fluentBitExePath",
			expectedPathWindows: "fluentBitExePath",
		},
		{
			name:                "configuration should rule with no ff and loggin dir defined",
			loggingBinDir:       "loggingBinDir",
			fluentBitExePath:    "fluentBitExePath",
			expectedPathLinux:   "fluentBitExePath",
			expectedPathWindows: "fluentBitExePath",
		},
		{
			name:                "configuration should rule with ff disabled and loggin dir defined",
			ffExists:            true,
			loggingBinDir:       "loggingBinDir",
			fluentBitExePath:    "fluentBitExePath",
			expectedPathLinux:   "fluentBitExePath",
			expectedPathWindows: "fluentBitExePath",
		},
		{
			name:                "configuration should rule with ff enabled and loggin dir defined",
			ffExists:            true,
			ffEnabled:           true,
			loggingBinDir:       "loggingBinDir",
			fluentBitExePath:    "fluentBitExePath",
			expectedPathLinux:   "fluentBitExePath",
			expectedPathWindows: "fluentBitExePath",
		},
		{
			name:                "loggingBinDir configuration should rule when no fluentBitExePath is present",
			loggingBinDir:       "loggingBinDir",
			integrationsDir:     "integrationsDir",
			expectedPathLinux:   filepath.Join("loggingBinDir", "fluent-bit"),
			expectedPathWindows: filepath.Join("loggingBinDir", "fluent-bit.exe"),
		},
		{
			name:                "loggingBinDir configuration should rule when no fluentBitExePath is present with ff",
			loggingBinDir:       "loggingBinDir",
			integrationsDir:     "integrationsDir",
			ffEnabled:           true,
			ffExists:            true,
			expectedPathLinux:   filepath.Join("loggingBinDir", "fluent-bit"),
			expectedPathWindows: filepath.Join("loggingBinDir", "fluent-bit.exe"),
		},
		{
			name:                "no conf options without ff",
			integrationsDir:     "integrationsDir",
			agentDir:            "some_agent_dir",
			expectedPathLinux:   filepath.Join("/opt/fluent-bit/bin", "fluent-bit"),
			expectedPathWindows: filepath.Join("some_agent_dir", "integrationsDir", "logging", "fluent-bit.exe"),
		},
		{
			name:                "no conf options with ff",
			ffEnabled:           true,
			ffExists:            true,
			integrationsDir:     "integrationsDir",
			agentDir:            "some_agent_dir",
			expectedPathLinux:   filepath.Join("/opt/fluent-bit/bin", "fluent-bit"),
			expectedPathWindows: filepath.Join("some_agent_dir", "integrationsDir", "logging", "fluent-bit.exe"),
		},
	}

	// create temp directory and set it as default directory to use for temporary files
	tmpDir := t.TempDir()

	for i := range testCases {
		testCase := testCases[i]
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			ffRetriever := &feature_flags.FeatureFlagRetrieverMock{}
			ffRetriever.ShouldGetFeatureFlag(fflag.FlagFluentBit19, testCase.ffEnabled, testCase.ffExists)

			fbIntCfg := NewFBSupervisorConfig(
				ffRetriever,
				testCase.agentDir,
				testCase.integrationsDir,
				testCase.loggingBinDir,
				testCase.fluentBitExePath,
				testCase.fluentBitNRLibPath,
				testCase.fluentBitParsersPath,
				testCase.fbVerbose,
				tmpDir,
			)

			path := fbIntCfg.getFbPath()
			if runtime.GOOS == "linux" {
				assert.Equal(t, testCase.expectedPathLinux, path)
			}
			if runtime.GOOS == "windows" {
				assert.Equal(t, testCase.expectedPathWindows, path)
			}
		})
	}
}

func Test_buildFbExecutorFailsIfNoFbFiles(t *testing.T) {
	t.Parallel()

	ffRetriever := &feature_flags.FeatureFlagRetrieverMock{}
	ffRetriever.ShouldNotGetFeatureFlag(fflag.FlagFluentBit19)

	//nolint:goconst
	agentDir := "agentDir"
	integrationsDir := "integrationsDir"
	loggingBinDir := "loggingBinDir"
	fbVerbose := false
	// create temp directory and set it as default directory to use for temporary files
	tmpDir := t.TempDir()

	fbIntCfg := NewFBSupervisorConfig(
		ffRetriever,
		agentDir,
		integrationsDir,
		loggingBinDir,
		"not existent file",
		"not existent file",
		"not existent file",
		fbVerbose,
		tmpDir,
	)

	executorBuilder := buildFbExecutor(fbIntCfg, confLoaderForTest())
	_, err := executorBuilder()
	require.ErrorIs(t, err, errFbNotAvailable)
}

func Test_buildFbExecutor(t *testing.T) {
	t.Parallel()

	tmpDir, err := os.MkdirTemp("", "")
	assert.NoError(t, err)

	defer func() {
		os.RemoveAll(tmpDir)
	}()

	fluentBitExePath, err := os.CreateTemp(tmpDir, "fb_exe_")
	assert.NoError(t, err)
	fluentBitNRLibPath, err := os.CreateTemp(tmpDir, "fb_lib")
	assert.NoError(t, err)
	fluentBitParsersPath, err := os.CreateTemp(tmpDir, "fb_parser")
	assert.NoError(t, err)

	ffRetriever := &feature_flags.FeatureFlagRetrieverMock{}
	ffRetriever.ShouldNotGetFeatureFlag(fflag.FlagFluentBit19)
	ffRetriever.ShouldNotGetFeatureFlag(fflag.FlagFluentBitYAML)

	agentDir := "agentDir"
	integrationsDir := "agentDir"
	loggingBinDir := "loggingBinDir"
	fbVerbose := false
	// create temp directory and set it as default directory to use for temporary files
	fbTmpDir, err := os.MkdirTemp(tmpDir, "fb_tmp_dir")
	assert.NoError(t, err)

	fbIntCfg := NewFBSupervisorConfig(
		ffRetriever,
		agentDir,
		integrationsDir,
		loggingBinDir,
		fluentBitExePath.Name(),
		fluentBitNRLibPath.Name(),
		fluentBitParsersPath.Name(),
		fbVerbose,
		fbTmpDir,
	)

	executorBuilder := buildFbExecutor(fbIntCfg, confLoaderForTest())

	exec, err := executorBuilder()
	require.NoError(t, err)

	assert.Equal(t, fbIntCfg.getFbPath(), exec.(*executor.Executor).Command)        //nolint:forcetypeassert
	assert.Equal(t, fluentBitNRLibPath.Name(), exec.(*executor.Executor).Args[3])   //nolint:forcetypeassert
	assert.Equal(t, fluentBitParsersPath.Name(), exec.(*executor.Executor).Args[5]) //nolint:forcetypeassert
	// the fake binary cannot report its version, so the classic format is kept
	assert.True(t, strings.HasSuffix(exec.(*executor.Executor).Args[1], ".conf")) //nolint:forcetypeassert
}

func Test_buildFbExecutor_ConfigFormatFromVersion(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("fake fluent-bit binary is a shell script")
	}

	cases := []struct {
		name           string
		fbVersion      string
		yamlFlag       bool
		yamlFlagExists bool
		expectedExt    string
		expectedPrefix string
		external       string
		include        string
		setting        string
		wantErr        error
	}{
		{"5.1 keeps classic", "5.1.2", false, true, ".conf", "[INPUT]", "", "", "", nil},
		{"5.1 flag not received keeps classic", "5.1.2", false, false, ".conf", "[INPUT]", "", "", "", nil},
		{"5.0 flag disabled keeps classic", "5.0.0", false, true, ".conf", "[INPUT]", "", "", "", nil},
		{"5.0 flag enabled gets yaml", "5.0.0", true, true, ".yaml", "pipeline:", "", "", "", nil},
		{"5.1 flag enabled gets yaml", "5.1.2", true, true, ".yaml", "pipeline:", "", "", "", nil},
		{"3.2 flag enabled gets yaml", "3.2.0", true, true, ".yaml", "pipeline:", "", "", "", nil},
		{"3.1 flag enabled keeps classic", "3.1.9", true, true, ".conf", "[INPUT]", "", "", "", nil},
		{"external classic", "5.0.0", true, true, ".conf", "[INPUT]", "/etc/fb/custom.conf",
			"@INCLUDE /etc/fb/custom.conf", "", nil},
		{"external yaml", "5.1.2", true, true, ".yaml", "pipeline:", "/etc/fb/custom.yaml",
			"/etc/fb/custom.yaml", "", nil},
		{"external yaml on old fluent bit fails", "3.1.9", true, true, "", "", "/etc/fb/custom.yaml", "", "",
			errFbYAMLNotSupported},
		// customer setting
		{"setting yaml is ignored without the flag", "5.1.2", false, true, ".conf", "[INPUT]", "", "", "yaml", nil},
		{"setting yaml is ignored when the flag was not received", "5.1.2", false, false, ".conf", "[INPUT]", "", "",
			"yaml", nil},
		{"external yaml is not honored without the flag", "5.1.2", false, true, ".conf", "[INPUT]",
			"/etc/fb/custom.yaml", "@INCLUDE /etc/fb/custom.yaml", "", nil},
		{"setting yaml on old fluent bit keeps classic", "3.1.9", true, true, ".conf", "[INPUT]", "", "", "yaml", nil},
		{"setting conf beats the flag", "5.1.2", true, true, ".conf", "[INPUT]", "", "", "conf", nil},
		{"setting yaml with external classic gives classic", "5.1.2", true, true, ".conf", "[INPUT]",
			"/etc/fb/custom.conf", "@INCLUDE /etc/fb/custom.conf", "yaml", nil},
		{"setting yaml with external yaml", "5.1.2", true, true, ".yaml", "pipeline:", "/etc/fb/custom.yaml",
			"/etc/fb/custom.yaml", "yaml", nil},
		{"setting conf with external classic", "5.1.2", true, true, ".conf", "[INPUT]", "/etc/fb/custom.conf",
			"@INCLUDE /etc/fb/custom.conf", "conf", nil},
		{"setting conf with external yaml fails", "5.1.2", true, true, "", "", "/etc/fb/custom.yaml", "", "conf",
			errFbConfFormatVsYAMLExternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tmpDir := t.TempDir()
			fbExe := filepath.Join(tmpDir, "fluent-bit")
			script := "#!/bin/sh\necho 'Fluent Bit v" + tc.fbVersion + "'\n"
			require.NoError(t, os.WriteFile(fbExe, []byte(script), 0o700)) //nolint:gosec
			fbLib := filepath.Join(tmpDir, "out_newrelic.so")
			require.NoError(t, os.WriteFile(fbLib, nil, 0o600))
			fbParsers := filepath.Join(tmpDir, "parsers.conf")
			require.NoError(t, os.WriteFile(fbParsers, nil, 0o600))

			ffRetriever := &feature_flags.FeatureFlagRetrieverMock{}
			ffRetriever.ShouldNotGetFeatureFlag(fflag.FlagFluentBit19)
			ffRetriever.ShouldGetFeatureFlag(fflag.FlagFluentBitYAML, tc.yamlFlag, tc.yamlFlagExists)

			fbIntCfg := NewFBSupervisorConfig(ffRetriever, "agentDir", "agentDir", "loggingBinDir",
				fbExe, fbLib, fbParsers, false, filepath.Join(tmpDir, "fb")).WithConfigFormat(tc.setting)

			loader := confLoaderForTest()
			if tc.external != "" {
				loggingDir := filepath.Join(tmpDir, "logging.d")
				require.NoError(t, os.Mkdir(loggingDir, 0o700))
				loggingConfig := "logs:\n  - name: app\n    file: /var/log/app.log\n" +
					"  - name: external\n    fluentbit:\n      config_file: " + tc.external + "\n"
				require.NoError(t, os.WriteFile(filepath.Join(loggingDir, "logging.yml"), []byte(loggingConfig), 0o600))
				loader = logs.NewFolderLoader(config.LogForward{ConfigsDir: loggingDir},
					func() entity.Identity { return entity.Identity{ID: 13} },
					testhelpers.NewFakeHostnameResolver("full_hostname", "short_hostname", nil))
			}

			exec, err := buildFbExecutor(fbIntCfg, loader)()
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)

				return
			}
			require.NoError(t, err)

			cfgPath := exec.(*executor.Executor).Args[1] //nolint:forcetypeassert
			assert.Equal(t, tc.expectedExt, filepath.Ext(cfgPath))
			content, err := os.ReadFile(cfgPath)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(strings.TrimSpace(string(content)), tc.expectedPrefix), string(content))
			if tc.include != "" {
				assert.Contains(t, string(content), tc.include)
			}
		})
	}
}

func confLoaderForTest() *logs.CfgLoader {
	agentIdentity := func() entity.Identity {
		return entity.Identity{ID: 13}
	}
	hostnameResolver := testhelpers.NewFakeHostnameResolver("full_hostname", "short_hostname", nil)
	license := "some_license"
	c := config.LogForward{License: license, Troubleshoot: config.Troubleshoot{Enabled: true}}

	return logs.NewFolderLoader(c, agentIdentity, hostnameResolver)
}

// bypassIsLogForwarderAvailable bypasses the check of some files to be able to run fb
// this check was not done before the FF so in some tests this needs to be bypassed.
func bypassIsLogForwarderAvailable(t *testing.T, conf *fBSupervisorConfig) {
	t.Helper()
	// bypass is forwarder available
	file, err := os.CreateTemp("", "")
	assert.NoError(t, err)
	conf.fluentBitExePath = file.Name()
	conf.FluentBitNRLibPath = file.Name()
	conf.FluentBitParsersPath = file.Name()
}
