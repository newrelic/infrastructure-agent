// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/newrelic/infrastructure-agent/pkg/sysinfo"
)

const (
	// gcpEndpoint is the URL used for requesting GCP instance metadata.
	gcpEndpoint = "http://metadata.google.internal/computeMetadata/v1/instance/?recursive=true"
	// gcpProjectIDEndpoint returns the project ID as plain text.
	gcpProjectIDEndpoint = "http://metadata.google.internal/computeMetadata/v1/project/project-id"

	// GCE caps all metadata entries of an instance at 512 KB, so 1 MiB leaves headroom.
	gcpMaxInstanceMetadataBytes = 1 << 20
	// Project IDs are at most 30 characters.
	gcpMaxProjectIDBytes = 1 << 10

	gcpRefreshIntervalSeconds = 600
)

var (
	errGCPEmptyProjectID = errors.New("GCP project ID response was empty")
	errGCPProjectIDNonOK = errors.New("GCP project ID request returned non-OK response")
)

// GCPHarvester is used to fetch data from GCP API.
type GCPHarvester struct {
	timeout          *Timeout // Interval for re-fetching the instance metadata.
	projectIDTimeout *Timeout // Interval for re-fetching the project ID.
	disableKeepAlive bool
	instanceEndpoint string
	projectEndpoint  string
	metadata         *gcpMetadata // Cache of the last instance metadata response.
	projectID        string       // Cache of the last project ID response.
}

// NewGCPHarvester return a new GCPHarvester instance.
func NewGCPHarvester(disableKeepAlive bool) *GCPHarvester {
	return &GCPHarvester{
		timeout:          NewTimeout(gcpRefreshIntervalSeconds),
		projectIDTimeout: NewTimeout(gcpRefreshIntervalSeconds),
		disableKeepAlive: disableKeepAlive,
		instanceEndpoint: gcpEndpoint,
		projectEndpoint:  gcpProjectIDEndpoint,
		metadata:         nil,
		projectID:        "",
	}
}

func (gcp *GCPHarvester) GetHarvester() (Harvester, error) {
	return gcp, nil
}

// GetInstanceID returns the gcp instance ID.
func (gcp *GCPHarvester) GetInstanceID() (string, error) {
	metadata, err := gcp.getMetadata()
	if err != nil {
		return "", err
	}

	return metadata.Id, nil
}

// GetHostType will return the cloud instance type.
func (gcp *GCPHarvester) GetHostType() (string, error) {
	metadata, err := gcp.getMetadata()
	if err != nil {
		return "", err
	}

	return metadata.MachineType, nil
}

// GetAccountID returns the gcp project ID. It is fetched with its own request, separate from the
// instance metadata, so a failure here never affects cloud detection or the other instance fields.
func (gcp *GCPHarvester) GetAccountID() (string, error) {
	if gcp.projectID == "" || gcp.projectIDTimeout.HasExpired() {
		projectID, err := getGCPProjectID(gcp.projectEndpoint, gcp.disableKeepAlive)
		if err != nil {
			return "", err
		}

		gcp.projectID = projectID
	}

	return gcp.projectID, nil
}

// GetZone returns the cloud instance zone, e.g. us-central1-c.
func (gcp *GCPHarvester) GetZone() (string, error) {
	metadata, err := gcp.getMetadata()
	if err != nil {
		return "", err
	}

	return metadata.Zone, nil
}

// GetInstanceImageID returns the cloud instance image ID
func (gcp *GCPHarvester) GetInstanceImageID() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetCloudType returns the type of the cloud.
func (gcp *GCPHarvester) GetCloudType() Type {
	return TypeGCP
}

// GetCloudSource returns a string key which will be used as a HostSource (see host_aliases plugin).
func (gcp *GCPHarvester) GetCloudSource() string {
	return sysinfo.HOST_SOURCE_GCP_VM_ID
}

// GetInstanceDisplayName returns the cloud instance display name (not supported for GCP)
func (gcp *GCPHarvester) GetInstanceDisplayName() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetVMSize returns the cloud instance VM size (not supported for GCP).
func (gcp *GCPHarvester) GetVMSize() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetFaultDomain returns the cloud instance fault domain (not supported for GCP).
func (gcp *GCPHarvester) GetFaultDomain() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetHostname returns the cloud instance hostname (not supported for GCP).
func (gcp *GCPHarvester) GetHostname() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetFreeformTags returns the cloud instance freeform tags (not supported for GCP).
func (gcp *GCPHarvester) GetFreeformTags() (map[string]string, error) {
	return nil, ErrMethodNotImplemented
}

// GetPrivateIP returns the cloud instance private IP (not supported for GCP).
func (gcp *GCPHarvester) GetPrivateIP() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetVCNID returns the cloud instance's VCN ID (not supported for GCP).
func (gcp *GCPHarvester) GetVCNID() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetSubnetID returns the cloud instance's subnet ID (not supported for GCP).
func (gcp *GCPHarvester) GetSubnetID() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetLifecycleState returns the cloud instance's lifecycle state (not supported for GCP).
func (gcp *GCPHarvester) GetLifecycleState() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetVirtualizationType returns the cloud instance's virtualization type (not supported for GCP).
func (gcp *GCPHarvester) GetVirtualizationType() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetDedicatedVMHostID returns the cloud instance's dedicated VM host ID (not supported for GCP).
func (gcp *GCPHarvester) GetDedicatedVMHostID() (string, error) {
	return "", ErrMethodNotImplemented
}

// GetRegion will return the cloud instance region, derived from the zone (us-central1-c -> us-central1).
func (gcp *GCPHarvester) GetRegion() (string, error) {
	zone, err := gcp.GetZone()
	if err != nil {
		return "", err
	}

	if i := strings.LastIndex(zone, "-"); i > 0 {
		return zone[:i], nil
	}

	return zone, nil
}

// getMetadata returns the cached instance metadata, fetching it once per timeout interval for all getters.
func (gcp *GCPHarvester) getMetadata() (*gcpMetadata, error) {
	if gcp.metadata == nil || gcp.timeout.HasExpired() {
		metadata, err := getGCPMetadata(gcp.instanceEndpoint, gcp.disableKeepAlive)
		if err != nil {
			return nil, err
		}

		gcp.metadata = metadata
	}

	return gcp.metadata, nil
}

// Captures the fields we care about from the GCP metadata API.
type gcpMetadata struct {
	Zone        string
	Id          string
	MachineType string
}

// GetGCPMetadata is used to request instance metadata from GCP API.
// The unexported return type predates this file's changes; keeping it avoids breaking callers of this public package.
func GetGCPMetadata(disableKeepAlive bool) (*gcpMetadata, error) { //nolint:revive
	return getGCPMetadata(gcpEndpoint, disableKeepAlive)
}

func getGCPMetadata(endpoint string, disableKeepAlive bool) (*gcpMetadata, error) {
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("unable to prepare GCP metadata request: %w", err)
	}

	request.Header.Add("Metadata-Flavor", "Google")

	response, err := clientWithFastTimeout(disableKeepAlive).Do(request)
	if err != nil {
		return nil, fmt.Errorf("unable to fetch GCP metadata: %w", err)
	}

	defer func() { _ = response.Body.Close() }()

	return parseGCPMetaResponse(response)
}

// parseGCPMetaResponse is used to parse the value required from GCP response.
func parseGCPMetaResponse(response *http.Response) (result *gcpMetadata, err error) {
	if response.StatusCode != http.StatusOK {
		err = fmt.Errorf("GCP metadata request returned non-OK response: %d %s", response.StatusCode, response.Status)
		return
	}

	var responseBody []byte

	responseBody, err = io.ReadAll(io.LimitReader(response.Body, gcpMaxInstanceMetadataBytes))
	if err != nil {
		err = fmt.Errorf("unable to read GCP metadata response body: %w", err)

		return
	}

	// Intermediate representation of metadata before curating it
	tmpRep := struct {
		Zone        string      `json:"zone"`
		ID          json.Number `json:"id"`
		MachineType string      `json:"machineType"`
	}{}

	if err = json.Unmarshal(responseBody, &tmpRep); err != nil {
		err = fmt.Errorf("unable to unmarshal GCP metadata response body: %v", err)
		return
	}

	result = &gcpMetadata{
		Zone:        path.Base(tmpRep.Zone),
		Id:          "gcp-" + string(tmpRep.ID),
		MachineType: path.Base(tmpRep.MachineType),
	}

	return
}

// getGCPProjectID requests the project ID, which the metadata server returns as plain text.
func getGCPProjectID(endpoint string, disableKeepAlive bool) (string, error) {
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("unable to prepare GCP project ID request: %w", err)
	}

	request.Header.Add("Metadata-Flavor", "Google")

	response, err := clientWithFastTimeout(disableKeepAlive).Do(request)
	if err != nil {
		return "", fmt.Errorf("unable to fetch GCP project ID: %w", err)
	}

	defer func() { _ = response.Body.Close() }()

	return parseGCPProjectIDResponse(response)
}

func parseGCPProjectIDResponse(response *http.Response) (string, error) {
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: %s", errGCPProjectIDNonOK, response.Status)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, gcpMaxProjectIDBytes))
	if err != nil {
		return "", fmt.Errorf("unable to read GCP project ID response body: %w", err)
	}

	projectID := strings.TrimSpace(string(body))
	if projectID == "" {
		return "", errGCPEmptyProjectID
	}

	return projectID, nil
}
