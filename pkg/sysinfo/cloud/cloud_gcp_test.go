// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cloud

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGCPHarvester_GetRegion(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		zone     string
		expected string
	}{
		{name: "zone with suffix", zone: "us-central1-c", expected: "us-central1"},
		{name: "multi-dash zone", zone: "europe-west4-a", expected: "europe-west4"},
		{name: "zone without dash", zone: "local", expected: "local"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// Cached metadata with a non-expired timeout, so no metadata request is made.
			harvester := NewGCPHarvester(true)
			harvester.metadata = &gcpMetadata{Zone: testCase.zone} //nolint:exhaustruct,exhaustruct_v5

			region, err := harvester.GetRegion()
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, region)
		})
	}
}

func TestGCPHarvester_GettersShareCachedMetadata(t *testing.T) {
	t.Parallel()

	// Non-expired timeout and cached metadata: no getter may hit the metadata server.
	harvester := NewGCPHarvester(true)
	harvester.metadata = &gcpMetadata{
		Zone: "us-central1-c", Id: "gcp-123", MachineType: "e2-medium", ProjectID: "my-gcp-project",
	}

	instanceID, err := harvester.GetInstanceID()
	require.NoError(t, err)
	assert.Equal(t, "gcp-123", instanceID)

	hostType, err := harvester.GetHostType()
	require.NoError(t, err)
	assert.Equal(t, "e2-medium", hostType)

	projectID, err := harvester.GetAccountID()
	require.NoError(t, err)
	assert.Equal(t, "my-gcp-project", projectID)

	zone, err := harvester.GetZone()
	require.NoError(t, err)
	assert.Equal(t, "us-central1-c", zone)
}
