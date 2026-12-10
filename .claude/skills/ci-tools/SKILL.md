---
name: ci-tools
description: Check whether the infrastructure agent's CI tooling is out of date (Go version, golangci-lint and other GOTOOLS pins, GitHub Actions versions) and recommend updates. Use for /ci-tools, when pr-check prints CI tools warnings, or when asked whether CI should be updated.
---

# CI tool freshness

```bash
.claude/scripts/ci-tools-check.sh            # cached for 24h; pr-check.sh runs this too
.claude/scripts/ci-tools-check.sh --refresh  # force a fresh check
```

It checks, without changing anything:
- Go: the `go.mod` version against the latest release; `build/Dockerfile` `GO_VERSION` should match `go.mod`.
- The `GOTOOLS` pins in `Makefile.Common` (golangci-lint, addlicense, go-licence-detector), and the local golangci-lint against the pin.
- Every `uses: owner/repo@vN` in `.github/` against the latest release, plus actions pinned to a branch (`@main`/`@master`). SHA pins are treated as deliberate.

## Turning output into a recommendation

Group the findings for the user, most valuable first:
1. **Security and deprecation**: branch-pinned actions, and majors several versions behind (e.g. `actions/checkout@v2`, which runs on a deprecated Node runtime).
2. **Lint and toolchain drift**: the golangci-lint pin and Go patch releases. Bumping golangci-lint can surface new findings; run `pr-check.sh --full` on the bump branch.
3. **Everything else**.

Recommend one `ci:` or `chore(deps):` PR per group. Never bump CI inside an unrelated feature PR. Check each action's release notes for breaking input changes before bumping a major. Renovate (`.github/renovate.json5`) may already have a PR open; check `gh pr list --search renovate` first.
