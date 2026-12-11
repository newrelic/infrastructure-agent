// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// shared by the health tests.
const (
	testCommandDiscovery = "command"
	testPodName          = "podName"
	testRedisName        = "redis"
	testNamespace        = "prod"
	testPodRedis0        = "redis-0"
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
			testCommandDiscovery,
			map[string]string{testPodName: testPodRedis0, "namespaceName": testNamespace, "image": testRedisName},
			"[pod=redis-0 namespace=prod] ",
		},
		{
			"kubernetes alternative namespace key",
			testCommandDiscovery,
			map[string]string{testPodName: testPodRedis0, "namespace": "staging"},
			"[pod=redis-0 namespace=staging] ",
		},
		{
			"kubernetes keys flattened with a prefix",
			testCommandDiscovery,
			map[string]string{"k8s.podName": "redis-0", "k8s.namespaceName": "prod"},
			"[pod=redis-0 namespace=prod] ",
		},
		{
			"docker container name",
			"docker",
			map[string]string{"containerName": testRedisName, "containerId": "abc"},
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

func TestDiscoveryIdentity_obfuscatesSecrets(t *testing.T) {
	t.Parallel()

	identity := DiscoveryIdentity("fargate", map[string]string{
		"image":          testRedisName,
		"label.password": "s3cr3t-value",
		"command":        "redis-server --requirepass hunter2",
	})

	assert.NotContains(t, identity, "s3cr3t-value")
	assert.NotContains(t, identity, "hunter2")
	assert.True(t, strings.HasPrefix(identity, "[") && strings.HasSuffix(identity, "] "), identity)
}

func TestDiscoveryIdentity_keepsObjectNamesThatLookSensitive(t *testing.T) {
	t.Parallel()

	kubernetes := DiscoveryIdentity(testCommandDiscovery, map[string]string{
		annotationPodName: "redis-auth", annotationNamespace: "keycloak",
	})
	assert.Equal(t, "[pod=redis-auth namespace=keycloak] ", kubernetes)

	docker := DiscoveryIdentity(dockerDiscoveryType, map[string]string{annotationContainerName: "cert-manager"})
	assert.Equal(t, "[container=cert-manager] ", docker)
}

func TestDiscoveryIdentity_isLengthCapped(t *testing.T) {
	t.Parallel()

	identity := DiscoveryIdentity("fargate", map[string]string{"labels": strings.Repeat("x", 5000)})

	assert.LessOrEqual(t, len([]rune(identity)), maxIdentityRunes+len("[...] "))
	assert.True(t, strings.HasSuffix(identity, "...] "), identity)
}
