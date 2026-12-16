// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"fmt"
	"sort"
	"strings"

	"github.com/newrelic/infrastructure-agent/pkg/helpers"
)

const (
	dockerDiscoveryType = "docker"

	// maxIdentityRunes caps the identity, as non Kubernetes/Docker backends can return many labels.
	maxIdentityRunes = 200

	// Annotation keys set by the discovery backends on each match.
	annotationContainerName = "containerName"
	annotationPodName       = "podName"
	// Kubernetes discovery (nri-discovery-kubernetes) has used both spellings.
	annotationNamespaceName = "namespaceName"
	annotationNamespace     = "namespace"
)

// DiscoveryIdentity returns the prefix identifying which discovered target
// produced an error: pod and namespace for Kubernetes, container name for
// Docker, and the raw annotations for any other backend. It is empty for
// entries that don't use discovery. The result is length-capped, as it ends up
// in the health record.
func DiscoveryIdentity(discoveryType string, annotations map[string]string) string {
	description := describeTarget(discoveryType, annotations)
	if description == "" {
		return ""
	}

	if runes := []rune(description); len(runes) > maxIdentityRunes {
		description = string(runes[:maxIdentityRunes]) + "..."
	}

	return "[" + description + "] "
}

// describeTarget returns the identity without brackets.
func describeTarget(discoveryType string, annotations map[string]string) string {
	if len(annotations) == 0 {
		return ""
	}

	// Not gated on discoveryType: nri-discovery-kubernetes runs through the generic "command" discoverer, so the
	// podName annotation is the only signal.
	if pod := lookup(annotations, annotationPodName); pod != "" {
		namespace := firstNonEmpty(annotations, annotationNamespaceName, annotationNamespace)

		return fmt.Sprintf("pod=%s namespace=%s", pod, namespace)
	}

	if name := annotations[annotationContainerName]; name != "" && discoveryType == dockerDiscoveryType {
		return "container=" + name
	}

	pairs := make([]string, 0, len(annotations))
	for key, value := range annotations {
		pairs = append(pairs, key+"="+value)
	}

	sort.Strings(pairs)

	// Only raw annotations can carry secrets. Pod, namespace and container names are object names, and the
	// obfuscator would hide the token after any name containing "auth", "key", "cert"... (e.g. pod "redis-auth").
	return helpers.ObfuscateSensitiveDataFromString(strings.Join(pairs, " "))
}

func firstNonEmpty(values map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := lookup(values, key); value != "" {
			return value
		}
	}

	return ""
}

// lookup finds key, or a dotted variant such as "k8s.<key>": nested annotations are flattened with dots.
func lookup(values map[string]string, key string) string {
	if value := values[key]; value != "" {
		return value
	}

	for name, value := range values {
		if strings.HasSuffix(name, "."+key) && value != "" {
			return value
		}
	}

	return ""
}
