// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package helpers

import (
	"context"
	"os"
	"runtime"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/pkg/errors"
)

const (
	linuxDockerSocket   = "/var/run/docker.sock"
	windowsDockerSocket = "//./pipe/docker_engine"
)

var (
	ErrNoDockerd = errors.New("no active docker instance found")
)

type Docker interface {
	Initialize(apiVersion string) error
	Containers() ([]container.Summary, error)
	ContainerTop(containerID string) (titles []string, processes [][]string, err error)
}

// DockerClient keeps the Docker calls it needs as funcs instead of a *client.Client field. A
// client type reachable from an interface value makes the linker keep all of its methods.
type DockerClient struct {
	containerList func(ctx context.Context) ([]container.Summary, error)
	containerTop  func(ctx context.Context, containerID string) ([]string, [][]string, error)
}

func (dc *DockerClient) Initialize(apiVersion string) (err error) {
	if !IsDockerRunning() {
		return ErrNoDockerd
	}

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return errors.Wrap(err, "failed to initialize docker client")
	}

	dc.containerList = func(ctx context.Context) ([]container.Summary, error) {
		//nolint:exhaustruct // zero-value options is the intended default
		result, err := cli.ContainerList(ctx, client.ContainerListOptions{})
		if err != nil {
			return nil, err //nolint:wrapcheck // passthrough from docker client
		}

		return result.Items, nil
	}
	dc.containerTop = func(ctx context.Context, containerID string) ([]string, [][]string, error) {
		//nolint:exhaustruct // zero-value options is the intended default
		body, err := cli.ContainerTop(ctx, containerID, client.ContainerTopOptions{})
		if err != nil {
			return nil, nil, err //nolint:wrapcheck // passthrough from docker client
		}

		return body.Titles, body.Processes, nil
	}

	return nil
}

func (dc *DockerClient) Containers() ([]container.Summary, error) {
	return dc.containerList(context.Background())
}

func (dc *DockerClient) ContainerTop(containerID string) (titles []string, processes [][]string, err error) {
	return dc.containerTop(context.Background(), containerID)
}

func IsDockerRunning() bool {
	if runtime.GOOS == "windows" {
		_, err := os.Stat(windowsDockerSocket)
		return err == nil
	}

	dockerSock, err := os.Stat(linuxDockerSocket)
	if err != nil {
		return false
	}

	if dockerSock.Mode()&os.ModeSocket == 0 {
		return false
	}

	return true
}
