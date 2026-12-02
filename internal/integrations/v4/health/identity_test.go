// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDiscoveryIdentity(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		discoveryType string
		annotations   map[string]string
		expected      string
	}{
		{"no discovery", "", nil, ""},
		{"empty annotations", "docker", map[string]string{}, ""},
		{
			"kubernetes pod and namespace",
			"command",
			map[string]string{"podName": "redis-0", "namespaceName": "prod", "image": "redis"},
			"[pod=redis-0 namespace=prod] ",
		},
		{
			"kubernetes alternative namespace key",
			"command",
			map[string]string{"podName": "redis-0", "namespace": "staging"},
			"[pod=redis-0 namespace=staging] ",
		},
		{
			"kubernetes keys flattened with a prefix",
			"command",
			map[string]string{"k8s.podName": "redis-0", "k8s.namespaceName": "prod"},
			"[pod=redis-0 namespace=prod] ",
		},
		{
			"docker container name",
			"docker",
			map[string]string{"containerName": "redis", "containerId": "abc"},
			"[container=redis] ",
		},
		{
			"other backend: raw variables, sorted",
			"fargate",
			map[string]string{"b": "2", "a": "1"},
			"[a=1 b=2] ",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, DiscoveryIdentity(testCase.discoveryType, testCase.annotations))
		})
	}
}
