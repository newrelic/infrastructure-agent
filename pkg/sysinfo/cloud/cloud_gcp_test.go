// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cloud

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gcpTestInstanceJSON = `{
	"id": 6331980990053453154,
	"machineType": "projects/260890654058/machineTypes/f1-micro",
	"zone": "projects/260890654058/zones/us-central1-c"
}`

// newGCPTestServer serves the instance and project ID endpoints, counting requests to each.
func newGCPTestServer(t *testing.T, projectStatus int, projectBody string) (*httptest.Server, *int32, *int32) {
	t.Helper()

	var instanceHits, projectHits int32

	mux := http.NewServeMux()
	mux.HandleFunc("/computeMetadata/v1/instance/", func(writer http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&instanceHits, 1)

		if req.Header.Get("Metadata-Flavor") != "Google" || req.URL.Query().Get("recursive") != "true" {
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		_, _ = writer.Write([]byte(gcpTestInstanceJSON))
	})
	mux.HandleFunc("/computeMetadata/v1/project/project-id", func(writer http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&projectHits, 1)

		if req.Header.Get("Metadata-Flavor") != "Google" {
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		writer.WriteHeader(projectStatus)
		_, _ = writer.Write([]byte(projectBody))
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server, &instanceHits, &projectHits
}

func newTestGCPHarvester(serverURL string) *GCPHarvester {
	harvester := NewGCPHarvester(true)
	harvester.instanceEndpoint = serverURL + "/computeMetadata/v1/instance/?recursive=true"
	harvester.projectEndpoint = serverURL + "/computeMetadata/v1/project/project-id"

	return harvester
}

func TestGCPHarvester_MetadataServer(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		projectStatus int
		projectBody   string
		wantProjectID string
		wantErr       bool
	}{
		{
			name: "project id available", projectStatus: http.StatusOK,
			projectBody: "beyond-181918\n", wantProjectID: "beyond-181918", wantErr: false,
		},
		{
			name: "project id not found", projectStatus: http.StatusNotFound,
			projectBody: "Not Found", wantProjectID: "", wantErr: true,
		},
		{
			name: "project id empty", projectStatus: http.StatusOK,
			projectBody: "", wantProjectID: "", wantErr: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server, instanceHits, _ := newGCPTestServer(t, testCase.projectStatus, testCase.projectBody)
			harvester := newTestGCPHarvester(server.URL)

			// Detection and the instance fields only depend on the instance endpoint.
			instanceID, err := harvester.GetInstanceID()
			require.NoError(t, err)
			assert.Equal(t, "gcp-6331980990053453154", instanceID)

			hostType, err := harvester.GetHostType()
			require.NoError(t, err)
			assert.Equal(t, "f1-micro", hostType)

			zone, err := harvester.GetZone()
			require.NoError(t, err)
			assert.Equal(t, "us-central1-c", zone)

			region, err := harvester.GetRegion()
			require.NoError(t, err)
			assert.Equal(t, "us-central1", region)

			assert.Equal(t, int32(1), atomic.LoadInt32(instanceHits), "instance metadata must be fetched once")

			projectID, err := harvester.GetAccountID()
			if testCase.wantErr {
				require.Error(t, err)
				assert.Empty(t, projectID)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, testCase.wantProjectID, projectID)
		})
	}
}

func TestGCPHarvester_ProjectIDIsCached(t *testing.T) {
	t.Parallel()

	server, _, projectHits := newGCPTestServer(t, http.StatusOK, "beyond-181918")
	harvester := newTestGCPHarvester(server.URL)

	for range 3 {
		projectID, err := harvester.GetAccountID()
		require.NoError(t, err)
		assert.Equal(t, "beyond-181918", projectID)
	}

	assert.Equal(t, int32(1), atomic.LoadInt32(projectHits))
}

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

	// Non-expired timeouts and cached values: no getter may hit the metadata server.
	harvester := NewGCPHarvester(true)
	harvester.metadata = &gcpMetadata{Zone: "us-central1-c", Id: "gcp-123", MachineType: "e2-medium"}
	harvester.projectID = "my-gcp-project"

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
