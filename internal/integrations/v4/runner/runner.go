// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package runner

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/newrelic/infrastructure-agent/internal/agent/instrumentation"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/constants"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/health"
	"github.com/newrelic/infrastructure-agent/pkg/config" //nolint:depguard
	"github.com/newrelic/infrastructure-agent/pkg/entity/host"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/cache"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/integration"
	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/when"
	"github.com/newrelic/infrastructure-agent/pkg/databind/pkg/data"
	"github.com/newrelic/infrastructure-agent/pkg/databind/pkg/databind"
	"github.com/newrelic/infrastructure-agent/pkg/helpers"
	"github.com/newrelic/infrastructure-agent/pkg/helpers/contexts"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/cmdrequest"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/cmdrequest/protocol"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/configrequest"
	cfgprotocol "github.com/newrelic/infrastructure-agent/pkg/integrations/configrequest/protocol"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/v4/emitter"
	"github.com/newrelic/infrastructure-agent/pkg/log"

	"github.com/sirupsen/logrus"
)

var (
	illog         = log.WithComponent("integrations.runner.Runner")
	heartBeatJSON = []byte("{}")
	//A Logrus line is expected to be a list of key-value pairs separated by an equal character. Keys can contain any
	//character, whereas values can have three different formats:
	//1- string: <quote>any character including escaped quotes \"<quote>
	//2- map: &{any character}
	//3- word: any character except spaces
	logrusRegexp = regexp.MustCompile(`([^\s]*?)=(".*?[^\\]"|&{.*?}|[^\s]*)`)
	sdkLogRegexp = regexp.MustCompile(`\[([^\]]*)\]\s*(.+)`)
)

// generic types to handle the stderr log parsing
type logFields map[string]interface{}
type logParser func(line string) (fields logFields)

// runner for a single integration entry
type runner struct {
	emitter        emitter.Emitter
	handleCmdReq   cmdrequest.HandleFn
	handleConfig   configrequest.HandleFn
	dSources       *databind.Sources
	log            log.Entry
	definition     integration.Definition
	handleErrors   func(context.Context, <-chan error) // by default, runner.logErrors. Replaceable for testing purposes
	stderrParser   []logParser
	lastStderr     stderrQueue
	healthCheck    sync.Once
	heartBeatFunc  func()
	heartBeatMutex sync.RWMutex
	cache          cache.Cache
	terminateQueue chan<- string
	idLookup       host.IDLookup
	recorder       *health.Recorder // nil when health isn't tracked for this runner
}

// Option customizes optional runner behaviour.
type Option func(*runner)

// WithHealthRegistry makes the runner record the integration health into registry, under the
// health key of its definition. A nil registry, or a definition without key, records nothing.
func WithHealthRegistry(registry *health.InMemoryRegistry) Option {
	return func(r *runner) {
		if r.definition.HealthKey != nil {
			r.recorder = health.NewRecorder(registry, *r.definition.HealthKey)
		}
	}
}

// NewRunner creates an integration runner instance.
// args: discoverySources, handleErrorsProvide and cmdReqHandle are optional (nils allowed).
func NewRunner(
	intDef integration.Definition,
	emitter emitter.Emitter,
	dSources *databind.Sources,
	handleErrorsProvide func() runnerErrorHandler,
	cmdReqHandle cmdrequest.HandleFn,
	configHandle configrequest.HandleFn,
	terminateQ chan<- string,
	idLookup host.IDLookup,
	opts ...Option,
) *runner {
	r := &runner{
		emitter:        emitter,
		handleCmdReq:   cmdReqHandle,
		handleConfig:   configHandle,
		dSources:       dSources,
		definition:     intDef,
		heartBeatFunc:  func() {},
		stderrParser:   []logParser{parseSDKFields, parseLogrusFields},
		lastStderr:     newStderrQueue(intDef.LogsQueueSize),
		terminateQueue: terminateQ,
		cache:          cache.CreateCache(),
		idLookup:       idLookup,
	}
	for _, opt := range opts {
		opt(r)
	}

	if handleErrorsProvide != nil {
		r.handleErrors = handleErrorsProvide()
	} else {
		r.handleErrors = r.logErrors
	}

	return r
}

func (r *runner) Run(ctx context.Context, pidWCh, exitCodeCh chan<- int) {
	r.log = illog.WithFields(LogFields(r.definition))
	defer r.killChildren()
	// no health writes once cancelled, as the config watcher may have deleted the record.
	r.recorder.BindContext(ctx)
	for {
		waitForNextExecution := time.After(r.definition.Interval)
		// each discovery-evaluation cycle is a round
		round := r.recorder.BeginRound()

		// only cmd-channel run-requests require exit-code, and they only trigger a single instance
		//var exitCodeCh chan int
		//if r.definition.RequiresEvent() {
		//	exitCodeCh = make(chan int, 1)
		//}

		discovery, info, err := r.applyDiscovery()
		if err != nil {
			obfuscatedErr := helpers.ObfuscateSensitiveDataFromError(err)
			r.log.WithError(obfuscatedErr).Error("can't fetch discovery items")
			round.Failed("", obfuscatedErr.Error())
		} else {
			if when.All(r.definition.WhenConditions...) {
				r.execute(ctx, round, discovery, info, pidWCh, exitCodeCh)
			} else {
				round.NeverExecuted()
				r.log.Debug("Integration conditions where not met, skipping execution")
			}
		}

		if r.definition.SingleRun() {
			r.log.Debug("Integration single run finished")
			return
		}

		select {
		case <-ctx.Done():
			r.log.Debug("Integration has been interrupted")
			return
		case <-waitForNextExecution:
		}
	}
}

func (r *runner) killChildren() {
	if c := r.cache; c != nil {
		cfgNames := c.ListConfigNames()
		for _, cfgName := range cfgNames {
			definitions := r.cache.GetDefinitions(cfgName)
			for _, d := range definitions {
				r.terminateQueue <- d.Hash()

				var cfgName string
				if d.CfgProtocol != nil {
					cfgName = d.CfgProtocol.ConfigName
				}
				r.log.
					WithField("child_name", d.Name).
					WithField("cfg_protocol_name", cfgName).
					Debug("Stopping child integration")
			}
		}
	}
}

func LogFields(def integration.Definition) logrus.Fields {
	fields := logrus.Fields{
		"integration_name": def.Name,
	}
	for k, v := range def.Labels {
		fields[k] = v
	}

	for k, v := range def.Tags {
		fields[k] = v
	}

	if def.CfgProtocol != nil {
		fields["cfg_protocol_name"] = def.CfgProtocol.ConfigName
		fields["parent_integration_name"] = def.CfgProtocol.ParentName
	}

	fields["runner_uid"] = def.Hash()[:10]

	return fields
}

// applies dSources and returns the discovered values, if any.
func (r *runner) applyDiscovery() (*databind.Values, databind.DiscovererInfo, error) {
	if r.dSources == nil {
		// nothing is discovered, but the integration can run (with the default configuration)
		return nil, databind.DiscovererInfo{}, nil
	}
	if v, err := databind.Fetch(r.dSources); err != nil {
		return nil, r.dSources.Info, err
	} else {
		return &v, r.dSources.Info, nil
	}
}

// set the heartBeatFunc to use.
// This function will make sure the heartBeatFunc isn't replaced while being executed by another go routine
func (r *runner) setHeartBeat(heartBeatFunc func()) {
	r.heartBeatMutex.Lock()
	defer r.heartBeatMutex.Unlock()
	r.heartBeatFunc = heartBeatFunc
}

// heartBeat triggers heartBeatFunc
// This functions makes sure we access heartBeatFunc in a thread-safe manner
func (r *runner) heartBeat() {
	r.heartBeatMutex.RLock()
	defer r.heartBeatMutex.RUnlock()
	r.heartBeatFunc()
}

// execute the integration and wait for all the possible instances (resulting of multiple dSources matches)
// to finish
// For long-time running integrations, avoids starting the next
// discover-execute cycle until all the parallel processes have ended
func (r *runner) execute(
	ctx context.Context, round health.Round, matches *databind.Values, discoveryInfo databind.DiscovererInfo,
	pidWCh, exitCodeCh chan<- int,
) {
	runCtx := ctx
	ctx, txn := instrumentation.SelfInstrumentation.StartTransaction(ctx, "integration.v4."+r.definition.Name)
	if hostname, ok := r.definition.ExecutorConfig.Environment["HOSTNAME"]; ok {
		txn.AddAttribute("integration_hostname", hostname)
	}
	if port, ok := r.definition.ExecutorConfig.Environment["PORT"]; ok {
		txn.AddAttribute("integration_port", port)
	}

	defer txn.End()
	def := r.definition

	// If timeout configuration is set, wraps current context in a heartbeat-enabled timeout context
	if def.TimeoutEnabled() {
		var act contexts.Actuator
		ctx, act = contexts.WithHeartBeat(ctx, def.Timeout, r.log)
		r.setHeartBeat(act.HeartBeat)
		defer act.HeartBeatStop()
	}

	// add hostID in the context to fetch and set in executor
	hostID, err := r.idLookup.AgentShortEntityName()

	if err == nil {
		ctx = contextWithHostID(ctx, hostID)
	} else {
		txn.NoticeError(err)
		r.log.WithError(err).Error("can't fetch host ID")
	}

	// Runs all the matching integration instances
	outputs, err := r.definition.Run(ctx, matches, discoveryInfo, pidWCh, exitCodeCh)
	if err != nil {
		txn.NoticeError(err)
		r.log.WithError(err).Error("can't start integration")
		round.Failed("", helpers.ObfuscateSensitiveDataFromError(err).Error())

		return
	}

	// discovery resolved to zero matches: nothing was executed
	if matches != nil && len(outputs) == 0 {
		round.NeverExecuted()

		return
	}

	finished := r.handleOutputs(ctx, round, outputs, matches, discoveryInfo)

	r.log.Debug("Waiting while the integration instances run.")
	r.waitForRound(ctx, runCtx, round, finished)
}

// handleOutputs reads the standard output, standard error and errors of every running instance in the background.
// The returned channel is closed once every process has ended and its output has been consumed, which ends the
// round.
func (r *runner) handleOutputs(
	ctx context.Context, round health.Round, outputs []integration.Output, matches *databind.Values,
	discoveryInfo databind.DiscovererInfo,
) <-chan struct{} {
	finished := make(chan struct{})
	wg := sync.WaitGroup{}
	wg.Add(len(outputs) * 3)

	for _, out := range outputs {
		identity := ""
		if matches != nil {
			identity = health.DiscoveryIdentity(string(discoveryInfo.Type), out.ExtraLabels)
		}

		go func() {
			defer wg.Done()

			r.handleLines(ctx, round, out.Receive.Stdout, out.ExtraLabels, out.EntityRewrite, identity)
		}()

		go func() {
			defer wg.Done()

			r.handleStderr(out.Receive.Stderr)
		}()

		go func() {
			defer wg.Done()

			r.handleErrors(ctx, r.recordExit(ctx, round, out.Receive.Errors, identity))
		}()
	}

	go func() {
		wg.Wait()
		round.EndRound()
		close(finished)
	}()

	return finished
}

// waitForRound returns when the round's processes have ended (finished is closed) or ctx is done. A timeout,
// unlike the runner being stopped (runCtx done), is recorded as the round's failure.
func (r *runner) waitForRound(ctx, runCtx context.Context, round health.Round, finished <-chan struct{}) {
	select {
	case <-ctx.Done():
		select {
		case <-finished:
			// the processes ended on their own as the timeout fired
			r.log.Debug("Integration instances finished their execution. Waiting until next interval.")

			return
		default:
		}

		if runCtx.Err() == nil {
			r.log.WithField("timeout", r.definition.Timeout).Debug("Integration timed out. Recording it as failed.")
			round.Failed("", "integration timed out after "+r.definition.Timeout.String())
		}

		r.log.Debug("Integration has been interrupted. Finishing.")
	case <-finished:
		r.log.Debug("Integration instances finished their execution. Waiting until next interval.")
	}
}

// recordExit records every process error as a health failure and forwards it, untouched, to the
// errors handler. stderr never writes health.
func (r *runner) recordExit(
	ctx context.Context, round health.Round, errs <-chan error, discoveryIdentity string,
) <-chan error {
	if r.recorder == nil {
		return errs
	}

	forwarded := make(chan error)
	go func() {
		defer close(forwarded)
		// keeps draining even if the handler stopped, so the executor is never blocked
		for err := range errs {
			if err == nil {
				continue
			}

			obfuscatedErr := helpers.ObfuscateSensitiveDataFromError(err)
			// after a timeout the kill error is not the cause: waitForRound records the timeout instead
			if ctx.Err() == nil {
				round.Failed(discoveryIdentity, obfuscatedErr.Error())
			} else {
				r.log.WithError(obfuscatedErr).Debug("Exit error after the integration was interrupted. Not recorded in health.")
			}

			select {
			case forwarded <- err:
			case <-ctx.Done():
			}
		}
	}()

	return forwarded
}

func (r *runner) handleStderr(stderr <-chan []byte) {
	for line := range stderr {
		r.lastStderr.Add(line)

		// obfuscated stderr
		obfuscatedLine := helpers.ObfuscateSensitiveDataFromString(string(line))
		var lineWasParsed bool

		for _, errParser := range r.stderrParser {
			fields := errParser(obfuscatedLine)

			if lvl, ok := fields["level"]; ok {
				// If a field already exists, like the time, logrus automatically adds the prefix "deps." to the
				// Duplicated keys
				logLine := r.log.WithFields(logrus.Fields(fields))
				logMessage := "integration log"

				lineWasParsed = true

				if r.log.IsDebugEnabled() {
					// If Debug is enabled the level is ignored.
					logLine.Debug(logMessage)

					break
				}

				lvl, ok := lvl.(string)
				if ok {
					switch strings.ToLower(lvl) {
					// We only want to respect Fatal and Error levels.
					case "info", "debug", "warn", "warning":
						logLine.Debug(logMessage)
					case "trace":
						logLine.Trace(logMessage)
					default:
						// This error log line has the filtered-by-default "integration-errors" component.
						// Unless included on the config, this log lines won't be logged by the agent.
						logLine.WithComponent(config.IntegrationsErrorsValue).Error(logMessage)
					}

					break
				}
			}
		}

		if !lineWasParsed {
			r.log.WithField("line", obfuscatedLine).Debug("Integration stderr (not parsed).")
		}
	}
}

// implementation of the "handleErrors" property
func (r *runner) logErrors(ctx context.Context, errs <-chan error) {
	for {
		select {
		case <-ctx.Done():
			// don't log errors if the context has been just cancelled
			return
		case err := <-errs:
			if err == nil {
				// channel closed: exiting
				return
			}
			flush := r.lastStderr.Flush()
			// err contains the exit code number
			r.log.WithError(err).WithField("stderr", helpers.ObfuscateSensitiveDataFromString(flush)).
				Warn("integration exited with error state")
		}
	}
}

//nolint:cyclop // complexity as before; only discoveryIdentity was added
func (r *runner) handleLines(
	ctx context.Context, round health.Round, stdout <-chan []byte, extraLabels data.Map,
	entityRewrite []data.EntityRewrite, discoveryIdentity string,
) {
	txn := instrumentation.TransactionFromContext(ctx)
	payloadSize := 0
	for line := range stdout {
		llog := r.log.WithFieldsF(func() logrus.Fields {
			return logrus.Fields{"payload": string(line)}
		})

		if isHeartBeat(line) {
			llog.Debug("Received heartbeat.")
			r.heartBeat()
			continue
		}

		if ok, ver := protocol.IsCommandRequest(line); ok {
			if r.handleCmdReq == nil {
				llog.Warn("received cmd request payload without a handler")
				continue
			}
			llog.WithField("version", ver).Debug("Received run request.")
			cr, err := protocol.DeserializeLine(line)
			if err != nil {
				llog.
					WithError(err).
					Warn("cannot deserialize integration run request payload")
				continue
			}

			round.DataReceived()
			r.handleCmdReq(cr, r.definition)
			continue
		}

		if cfgProtocolBuilder := cfgprotocol.GetConfigProtocolBuilder(line); cfgProtocolBuilder != nil {
			// obfuscate config protocol output
			obfuscatedllog := r.log.WithFieldsF(func() logrus.Fields {
				return logrus.Fields{"payload": helpers.ObfuscateSensitiveDataFromString(string(line))}
			})

			if r.handleConfig == nil {
				obfuscatedllog.Warn("received config protocol request payload without a handler")
				continue
			}
			cfgProtocol, err := cfgProtocolBuilder.Build()
			obfuscatedllog.WithField("version", cfgProtocol.Version()).Debug("Received config protocol request.")
			if err != nil {
				obfuscatedllog.
					WithError(err).
					Warn("cannot build config protocol")
				continue
			}

			// a config-protocol parent reports through the children it requests
			round.ConfigRequested()
			r.handleConfig(cfgProtocol, r.cache, r.definition)
			continue
		}

		payloadSize += len(line)
		err := r.emitter.Emit(r.definition, extraLabels, entityRewrite, line)
		if err != nil {
			// a failed emit isn't data, so a round with nothing else ends as "reporting empty data"
			llog.WithError(err).Warn("Cannot emit integration payload")
			r.recordInvalidOutput(round, err, line, discoveryIdentity)
		} else {
			r.heartBeat()
			round.DataReceived()
		}

		r.healthCheck.Do(func() {
			if err == nil {
				r.log.Info("Integration health check finished with success")
			} else {
				r.log.WithError(err).Warn("Integration health check finished with some errors")
			}
		})
	}

	txn.AddAttribute("payload_size", payloadSize)
}

// recordInvalidOutput notes the error of a line the emitter rejected because the integration's own output is at
// fault. An agent-side forwarding failure isn't the integration's health (CDD), and a blank line is noise.
func (r *runner) recordInvalidOutput(round health.Round, err error, line []byte, discoveryIdentity string) {
	if !errors.Is(err, emitter.ErrInvalidPayload) || len(bytes.TrimSpace(line)) == 0 {
		return
	}

	round.InvalidOutput(discoveryIdentity,
		emitter.ErrInvalidPayload.Error()+": "+helpers.ObfuscateSensitiveDataFromError(err).Error())
}

func contextWithHostID(ctx context.Context, hostID string) context.Context {
	return context.WithValue(ctx, constants.HostID, hostID)
}

func isHeartBeat(line []byte) bool {
	return bytes.Equal(bytes.Trim(line, " "), heartBeatJSON)
}

func parseLogrusFields(line string) (fields logFields) {
	matches := logrusRegexp.FindAllStringSubmatch(line, -1)
	fields = make(logFields, len(matches))

	for _, m := range matches {
		key, val := m[1], m[2]
		if strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`) {
			// remove both quotes from the string
			val = val[1 : len(val)-1]
		}
		fields[key] = val
	}

	return
}

func parseSDKFields(line string) logFields {
	matches := sdkLogRegexp.FindAllStringSubmatch(line, -1)
	if len(matches) == 0 {
		return nil
	}

	lvl, msg := matches[0][1], matches[0][2]

	level := strings.ToLower(lvl)
	if level == "err" {
		level = "error"
	}

	return logFields{
		"level": level,
		"msg":   msg,
	}
}
