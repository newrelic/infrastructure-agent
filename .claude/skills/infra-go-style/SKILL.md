---
name: infra-go-style
description: Go coding standards for the infrastructure agent, based on Google's Go Style Guide with this repo's overrides (testify, lint limits, component logger, platform files). Use when writing or reviewing Go code in this repo.
---

# Go style for infrastructure-agent

Base: [Google Go Style Guide](https://google.github.io/styleguide/go/) (Guide, Decisions, Best Practices).
**Precedence**: `.golangci.yml` and this repo's conventions (below) beat Google's guide. Google's guide beats personal taste. When existing code in the package does something consistently, match it; the guide itself ranks local consistency.

Priority when rules pull apart: Clarity → Simplicity → Concision → Maintainability → Consistency.

## Repo overrides of Google's guide

| Topic | Google says | This repo does |
|---|---|---|
| Test assertions | avoid assertion libraries; `cmp.Diff` | **`stretchr/testify`** (`require` for preconditions, `assert` for checks); `go-cmp` is not used |
| Line length | no hard limit | **120 chars** (`lll`) |
| Function length | no hard limit | **100 lines** (`funlen`) |
| Logging | n/a | `var xlog = log.WithComponent("Name")`; never `fmt.Println`. Add fields with `WithField` / `WithError` |
| Package names | no `util`, `common`, `helper` | Existing ones (e.g. `common`) stay; don't rename them in unrelated changes. Don't create new ones |
| Globals | avoid | `gochecknoglobals` is on; a new package-level logger needs `//nolint:gochecknoglobals` |
| Mocks | n/a | `internal/agent/mocks/` is mockery-generated (/mock skill); other doubles are hand-written |
| License header | n/a | every file; current year for new files, keep the year on old ones |

## Google rules that apply as written

**Naming**
- MixedCaps; initialisms keep one case: `URL`, `ID`, `entityID`, `ServeHTTP`.
- Don't repeat the package name: `health.NewRegistry`, not `health.NewHealthRegistry`.
- No `Get` prefix on getters. Receivers are 1–2 letters, the same on every method, never `this`/`self`.
- Name length follows scope: short names in small scopes, descriptive in large ones.

**Errors**
- Error strings are lowercase with no trailing punctuation.
- Wrap with `%w` at the end: `fmt.Errorf("load integration config %q: %w", path, err)`. Enforced for cross-package errors by `wrapcheck`.
- Sentinel errors are package-level `var ErrX = errors.New(...)` (`err113`). Check with `errors.Is` / `errors.As`, never by string.
- Handle or return every error. `_ =` only with a comment saying why, e.g. `defer func() { _ = resp.Body.Close() }()`.
- Indent the error path and return early; no `else` after `return`. No `panic` for ordinary errors.

**Functions and types**
- `ctx context.Context` is the first parameter. Don't store it in structs, except where the type's lifetime is the context's.
- Define interfaces where they're consumed, and only when there are two implementations or a test needs one. Return concrete types.
- Make zero values useful. Use `var x T` for zero values. Nil slices are fine.
- Every goroutine has a clear owner and exit: started with a context or done channel, waited with a `WaitGroup` or errgroup. No fire-and-forget goroutines in the agent loop.
- Guard shared state with a mutex next to the fields it protects, and document which fields it covers.

**Comments**
- Every exported name has a doc comment: a full sentence starting with the name.
- Comments explain why. Don't restate the code.

**Tests**
- Table-driven with `t.Run(tc.name, ...)` when cases share logic.
- Failure messages say what was tested with what input: `assert.Equal(t, want, got, "Parse(%q)", in)`.
- Helpers call `t.Helper()`. Use `t.Cleanup` over `defer` in helpers.
- No `time.Sleep` for synchronisation; use channels, `assert.Eventually`, or injected clocks. Sleeps are the main source of flaky tests here.

## Platform-specific code

- Use filename suffixes (`_linux.go`, `_darwin.go`, `_windows.go`, `_windows_amd64.go`) and `//go:build` lines that match them.
- When you change a function that has platform variants, update **every** variant, or make the difference explicit.
- Shared types go in an untagged file. A variant that's intentionally missing gets a stub with a comment.
- Check the result with `pr-check.sh` (macOS and Linux; add `--windows` when you touched Windows files).
