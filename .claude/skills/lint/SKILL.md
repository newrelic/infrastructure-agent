---
name: lint
description: Format and lint infrastructure agent Go code the way CI does (gofmt -s, gofumpt, goimports, golangci-lint v2, license headers). Use for /lint or before committing Go changes.
---

# Format and lint

| Check | Command | CI job |
|---|---|---|
| Format | `make gofmt` (fix) · `make validate` (check) | `ci/validate` |
| Lint | see below | `make lint` on Linux, macOS, Windows |
| License header | `make checklicense` · fix with `make addlicense` | `ci/license-header-check` |
| Third-party notices | `make third-party-notices-check` (only if go.mod changed) | `ci/third-party-notices-check` |

The post-edit hook already runs `gofmt -s` (plus `gofumpt` and `goimports` if installed) on each Go file you edit, and flags a missing license header.

## Lint the whole branch, not just the last commit

`.golangci.yml` sets `new-from-rev: HEAD~`, so `make lint` only reports issues from the **last commit**. For a branch:

```bash
MB=$(git merge-base origin/master HEAD)
for os in darwin linux; do GOOS=$os GOARCH=amd64 golangci-lint run --new-from-rev=$MB ./...; done
```

Running per OS matters: `_linux.go` and `_darwin.go` files are only linted when GOOS matches. Add `windows` to the loop when you touched `_windows.go` files (CI lints all three).

## Rules that commonly fail

- `lll` 120 chars; `funlen` 100 lines; `govet shadow`.
- `wrapcheck`: wrap errors from other packages: `fmt.Errorf("load config: %w", err)`.
- `err113`: no dynamic `errors.New` in returns; define sentinel errors.
- `goimports`: standard library imports in their own group, separate from the rest.
- `//nolint` must name the linter and say why: `//nolint:gosec // path is from trusted config`.

## Versions

CI installs golangci-lint at the version pinned in `Makefile.Common` (`make install-tools`, needs network). A different local version can report different issues; `/ci-tools` reports the mismatch. Don't run `go get` to install tools.

Style the linters don't catch (naming, errors, goroutine lifetimes, platform variants) is in the `infra-go-style` skill.

Don't "fix" pre-existing issues in files you didn't change; keep the diff on topic.
