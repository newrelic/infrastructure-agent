---
name: container-build
description: Build infrastructure agent Docker images locally (base, forwarder, k8s-events-forwarder; amd64/arm64/arm; FIPS). Never publishes. Use for /container-build or when asked to build a container image.
---

# Build container images (local only)

**Never publish.** Several targets in `build/container/Makefile` push to Docker Hub, and the pre-tool-use hook blocks them:

- `publish/*`
- the per-arch helpers `build/base-<arch>`, `build/forwarder-<arch>`, `build/k8s-events-forwarder-<arch>`, and `build/*/<arch>`. These **export `DOCKER_PUBLISH=true`** despite their names.
- `DOCKER_PUBLISH=true`, `docker push`, `docker manifest push`, `buildx --push`

## Steps

1. Build the agent binary for the image's arch:
   ```bash
   make dist-for-os GOOS=linux GOARCH=amd64     # or GOARCH=arm64 / arm
   ```
2. Build the image (loads into the local Docker daemon):
   ```bash
   make -C build/container/ build/base AGENT_VERSION=0.0.0-dev
   make -C build/container/ clean build/base USE_BUILDX=true DOCKER_ARCH=arm64 AGENT_VERSION=0.0.0-dev
   make -C build/container/ build/forwarder AGENT_VERSION=0.0.0-dev
   make -C build/container/ build/k8s-events-forwarder AGENT_VERSION=0.0.0-dev
   make -C build/container/ build/base FIPS=-fips AGENT_VERSION=0.0.0-dev   # FIPS: amd64/arm64 only
   ```
3. Lint the Dockerfile: `make -C build/container/ lint`.

`build/base` also downloads the embedded integrations (network). `clean` resets `build/container/workspace/`.

Images: `newrelic/infrastructure` (base), `newrelic/infrastructure-core`, `newrelic/nri-forwarder`, `newrelic/k8s-events-forwarder`, each with a `-fips` variant.

**Windows images** have no local make target. They are built in CI (`.github/workflows/component_docker_build_windows.yml`) on Windows runners.
