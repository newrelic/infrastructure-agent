// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

//nolint:exhaustruct,exhaustruct_v5 // tests set only the fields they exercise
package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/integration"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/testhelp/testemit"
	"github.com/newrelic/infrastructure-agent/pkg/entity/host"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/configrequest"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/track"
	v4 "github.com/newrelic/infrastructure-agent/pkg/integrations/v4"
	integrationsConfig "github.com/newrelic/infrastructure-agent/pkg/integrations/v4/config"
)

func newHealthTestManager(t *testing.T) (*v4.Manager, string) {
	t.Helper()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "empty.yml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("integrations:\n  - name: empty\n    exec: /bin/sh -c true\n"), 0o600))

	mgr := v4.NewManager(
		v4.ManagerConfig{ConfigPaths: []string{dir}},
		integrationsConfig.NewPathLoader(), &testemit.RecordEmitter{}, integration.ErrLookup,
		make(chan integration.Definition), make(chan configrequest.Entry),
		track.NewTracker(nil), host.IDLookup{},
	)

	return mgr, cfgPath
}

func Test_newIntegrationsHealth_recordsManagerIntegrations(t *testing.T) {
	t.Parallel()

	mgr, cfgPath := newHealthTestManager(t)

	registry := newIntegrationsHealth(true, mgr)
	require.NotNil(t, registry)

	mgr.RunOnce(t.Context())

	entry, ok := registry.Get(cfgPath, "1")
	require.True(t, ok, "integration health not recorded: registry not wired to the manager")
	assert.False(t, entry.Healthy)
}

func Test_newIntegrationsHealth_disabled(t *testing.T) {
	t.Parallel()

	mgr, _ := newHealthTestManager(t)

	assert.Nil(t, newIntegrationsHealth(false, mgr))
	assert.NotPanics(t, func() { mgr.RunOnce(t.Context()) })
}
