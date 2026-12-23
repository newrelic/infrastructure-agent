// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
//go:build linux
// +build linux

// File Monitor Plugin
// Watches for changes to files in the interesting directories
package linux

import (
	"bufio"
	"errors"
	"fmt"
	"github.com/fsnotify/fsnotify"
	"github.com/newrelic/infrastructure-agent/internal/agent/types"
	"github.com/newrelic/infrastructure-agent/pkg/entity"
	"github.com/newrelic/infrastructure-agent/pkg/log"
	"github.com/newrelic/infrastructure-agent/pkg/plugins/ids"
	"github.com/sirupsen/logrus"
	"sort"
	"strings"
	"time"

	"github.com/newrelic/infrastructure-agent/internal/agent"
	"github.com/newrelic/infrastructure-agent/pkg/config"
	"github.com/newrelic/infrastructure-agent/pkg/helpers"
)

var rpmlog = log.WithPlugin("Rpm")

// Paths
const (
	RpmPath = "/bin/rpm"
)

type rpmPlugin struct {
	agent.PluginCommon
	frequency    time.Duration
	erroredLines map[string]struct{}
}

type RpmItem struct {
	Name         string `json:"id"`
	Version      string `json:"version"`
	Release      string `json:"release"`
	Architecture string `json:"architecture"`
	InstallTime  string `json:"installed_epoch"`
	EpochTag     string `json:"epoch_tag"`
}

func (p RpmItem) SortKey() string {
	return p.Name
}

var pluginId = ids.PluginID{"packages", "rpm"}

func NewRpmPlugin(ctx agent.AgentContext) agent.Plugin {
	cfg := ctx.Config()
	return &rpmPlugin{
		PluginCommon: agent.PluginCommon{ID: pluginId, Context: ctx},
		frequency: config.ValidateConfigFrequencySetting(
			cfg.RpmRefreshSec,
			config.FREQ_MINIMUM_INVENTORY_SAMPLE_RATE,
			config.FREQ_PLUGIN_PACKAGE_MGRS_UPDATES,
			cfg.DisableAllPlugins,
		) * time.Second,
		erroredLines: make(map[string]struct{}),
	}
}

func (p *rpmPlugin) fetchPackageInfo() (packages types.PluginInventoryDataset, err error) {
	output, err := helpers.RunCommand(RpmPath, "", "-qa", "--queryformat=%{NAME} %{VERSION} %{RELEASE} %{ARCH} %{INSTALLTIME} %{EPOCH}\n")
	if err != nil {
		return nil, err
	}
	return p.parsePackageInfo(output)
}

func (p *rpmPlugin) parsePackageInfo(output string) (packages types.PluginInventoryDataset, err error) {
	// Get output and sort it alphabetically to ensure consistent ordering
	var outputLines []string
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		outputLines = append(outputLines, scanner.Text())
	}
	sort.Strings(outputLines)

	nameDuplicateTracker := make(map[string]int)
	for _, outputLine := range outputLines {
		parts := strings.Fields(outputLine)
		if len(parts) < 6 {
			if _, exists := p.erroredLines[outputLine]; !exists {
				p.erroredLines[outputLine] = struct{}{}
				rpmlog.WithField("outputLine", outputLine).Warn("cannot parse rpm query line")
			}
			continue
		}

		// If we've hit this package name before, append -1, -2, etc to handle duplicates.
		name := parts[0]
		nameCount, _ := nameDuplicateTracker[name]
		nameDuplicateTracker[name] = nameCount + 1
		if nameCount > 0 {
			name = fmt.Sprintf("%v-%v", name, nameCount)
		}

		epoch := parts[5]
		if strings.Contains(epoch, "none") {
			epoch = "none"
		}

		RpmItem := RpmItem{
			Name:         name,
			Version:      parts[1],
			Release:      parts[2],
			Architecture: parts[3],
			InstallTime:  parts[4],
			EpochTag:     epoch,
		}

		packages = append(packages, RpmItem)
	}

	return
}

// rpmDBTriggerFiles returns the rpm database files whose writes signal a package change,
// in order of preference. Which one exists depends on the rpm version and backend.
func rpmDBTriggerFiles() []string {
	return []string{
		"/var/lib/rpm/Installtid",   // bdb backend, e.g. rpm 4.11 on Amazon Linux 2
		"/var/lib/rpm/rpmdb.sqlite", // sqlite backend, has no Installtid, e.g. rpm 4.16 on Rocky 9
		"/var/lib/rpm/Packages.db",  // ndb backend, e.g. rpm 4.20 on SLES 16.0
	}
}

// addFirstWatchableFile adds the first file that the watcher accepts and returns it.
// If none can be watched, the returned error holds the failure of every file tried.
func addFirstWatchableFile(watcher *fsnotify.Watcher, candidates []string) (string, error) {
	var errs []error

	for _, file := range candidates {
		err := watcher.Add(file)
		if err == nil {
			return file, nil
		}

		errs = append(errs, fmt.Errorf("watching %s: %w", file, err))
	}

	return "", errors.Join(errs...)
}

// Run is the main processing loop that drives the logic for the plugin
func (p *rpmPlugin) Run() {
	if p.frequency <= config.FREQ_DISABLE_SAMPLING {
		rpmlog.Debug("Disabled.")
		return
	}

	// Subscribe to filesystem events are care about
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		rpmlog.WithError(err).Error("can't instantiate rpm watcher")
		p.Unregister()
		return
	}

	// Listening writes to a RPM database file used on packages modifications
	watchedFile, err := addFirstWatchableFile(watcher, rpmDBTriggerFiles())
	if err != nil {
		rpmlog.WithError(err).Error("can't setup trigger file watcher for rpm")
		p.Unregister()

		return
	}

	rpmlog.WithField("file", watchedFile).Debug("watching rpm database file")

	counter := 1
	ticker := time.NewTicker(1)
	for {
		select {
		case event, ok := <-watcher.Events:
			if ok {
				if event.Op&fsnotify.Write == fsnotify.Write {
					counter = counter + 1
					if counter > 1 {
						rpmlog.WithFields(logrus.Fields{
							"frequency": p.frequency,
							"counter":   counter,
						}).Debug("rpm plugin oversampling.")
					}
				}
			} else {
				rpmlog.Debug("rpm lock watcher closed.")
				return
			}
		case <-ticker.C:
			ticker.Stop()
			ticker = time.NewTicker(p.frequency)
			if counter > 0 {
				data, err := p.fetchPackageInfo()
				if err != nil {
					rpmlog.WithError(err).Error("fetching rpm data")
				} else {
					p.EmitInventory(data, entity.NewFromNameWithoutID(p.Context.EntityKey()))
				}
				counter = 0
			}
		}
	}
}
