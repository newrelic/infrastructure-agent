// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package cloud

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"path"
	"strings"

	"github.com/newrelic/infrastructure-agent/pkg/sysinfo"
)

const (
	// gcpEndpoint is the URL used for requesting GCP metadata (instance and project).
	gcpEndpoint = "http://metadata.google.internal/computeMetadata/v1/?recursive=true"
)

// GCPHarvester is used to fetch data from GCP API.
type GCPHarvester struct {
	timeout          *Timeout // Interval for re-fetching the data.
	disableKeepAlive bool
	metadata         *gcpMetadata // Cache of the last metadata response.
}

// NewGCPHarvester return a new GCPHarvester instance.
func NewGCPHarvester(disableKeepAlive bool) *GCPHarvester {
	return &GCPHarvester{
		timeout:          NewTimeout(600),
		disableKeepAlive: disableKeepAlive,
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

// GetAccountID returns the gcp project ID.
func (gcp *GCPHarvester) GetAccountID() (string, error) {
	metadata, err := gcp.getMetadata()
	if err != nil {
		return "", err
	}

	return metadata.ProjectID, nil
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

// getMetadata returns the cached metadata, fetching it once per timeout interval for all getters.
func (gcp *GCPHarvester) getMetadata() (*gcpMetadata, error) {
	if gcp.metadata == nil || gcp.timeout.HasExpired() {
		metadata, err := GetGCPMetadata(gcp.disableKeepAlive)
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
	ProjectID   string
}

// GetGCPMetadata is used to request metadata from GCP API.
func GetGCPMetadata(disableKeepAlive bool) (result *gcpMetadata, err error) {
	var request *http.Request

	if request, err = http.NewRequest(http.MethodGet, gcpEndpoint, nil); err != nil {
		err = fmt.Errorf("unable to prepare GCP metadata request: %v", request)
		return
	}
	request.Header.Add("Metadata-Flavor", "Google")

	var response *http.Response
	if response, err = clientWithFastTimeout(disableKeepAlive).Do(request); err != nil {
		err = fmt.Errorf("unable to fetch GCP metadata: %s", err)
		return
	}
	defer response.Body.Close()

	return parseGCPMetaResponse(response)
}

// parseGCPMetaResponse is used to parse the value required from GCP response.
func parseGCPMetaResponse(response *http.Response) (result *gcpMetadata, err error) {
	if response.StatusCode != http.StatusOK {
		err = fmt.Errorf("GCP metadata request returned non-OK response: %d %s", response.StatusCode, response.Status)
		return
	}

	var responseBody []byte
	if responseBody, err = ioutil.ReadAll(response.Body); err != nil {
		err = fmt.Errorf("unable to read GCP metadata response body: %v", err)
		return
	}

	// Intermediate representation of metadata before curating it
	tmpRep := struct {
		Instance struct {
			Zone        string      `json:"zone"`
			ID          json.Number `json:"id"`
			MachineType string      `json:"machineType"`
		} `json:"instance"`
		Project struct {
			ProjectID string `json:"projectId"`
		} `json:"project"`
	}{}

	if err = json.Unmarshal(responseBody, &tmpRep); err != nil {
		err = fmt.Errorf("unable to unmarshal GCP metadata response body: %v", err)
		return
	}

	result = &gcpMetadata{
		Zone:        path.Base(tmpRep.Instance.Zone),
		Id:          "gcp-" + string(tmpRep.Instance.ID),
		MachineType: path.Base(tmpRep.Instance.MachineType),
		ProjectID:   tmpRep.Project.ProjectID,
	}

	return
}
