---
name: test
description: Run infrastructure agent tests with the same flags CI uses (race detector, slow tag, integration interval override). Use for /test or when running, debugging, or adding Go tests in this repo.
---

# Run tests

Always pass the flags from `build/build.mk`, or some tests (integration intervals) behave differently from CI:

```bash
GOFLAGS_TEST=(-race -count=1 -tags=slow \
  -ldflags '-X github.com/newrelic/infrastructure-agent/internal/integrations/v4/integration.minimumIntegrationIntervalOverride=2s')

go test "${GOFLAGS_TEST[@]}" ./internal/integrations/v4/runner/...      # one package tree
go test "${GOFLAGS_TEST[@]}" -run 'TestName/subtest_name' ./internal/integrations/v4/runner/   # one test
```

- **Whole suite**: `make test-only` (30m timeout). `make test` also runs `go mod tidy && go mod vendor` first.
- **Changed packages and their direct importers**: `.claude/scripts/pr-check.sh` does this and more. Use `--full` for widely used packages (config, agent loop, shared types); go.mod changes always run the full suite.
- **Linux** (from macOS, needs Docker; native arch so `-race` works):
  ```bash
  docker run --rm -v "$PWD":/src -w /src -v infra-agent-claude-gocache:/root/.cache/go-build \
    -e GOFLAGS=-buildvcs=false golang:$(sed -n 's/^go //p' go.mod) go test "${GOFLAGS_TEST[@]}" ./test/cfgprotocol/...
  ```

## Flaky and racy tests are bugs

pr-check reports test failures as WARN for now, while the known flaky tests are fixed; they are still bugs. Reproduce it with `-count=20 -race -run '<Test>'`, find the root cause (data race, sleeps or timing assumptions, shared global state, port or file collisions), and fix it, in this branch or in a separate PR merged first. Never re-run until green, `t.Skip`, raise timeouts, or loosen assertions to get past it.

## Local targets: macOS and Linux

Windows is not a default local target. If the user has a Windows VM (e.g. Parallels), they can run `*_windows_test.go` there; otherwise CI covers it.

| Suite | Why | Where it runs |
|---|---|---|
| `test/cfgprotocol` | `//go:build linux \|\| windows` | Linux container (above), CI |
| Harvest tests (`make linux/harvest-tests`) | need root on Linux | CI harvest job |
| `*_windows_test.go` | Windows only | CI Windows job, or a Windows VM; `pr-check.sh --windows` compiles them |
| Proxy tests (`make proxy-test`) | Docker + secrets | CI |
| `make databind-test` | Docker; CI marks it continue-on-error | CI |

Say which of these apply to your change and that they ran only in CI.

## Writing tests

Follow CLAUDE.md: table-driven, `t.Run` subtests, `stretchr/testify` (`require` for preconditions, `assert` for checks). Put shared fixtures in `internal/testhelpers/`. A bug fix gets a test that fails without the fix.
