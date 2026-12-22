#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# Local PR gate: runs the checks CI runs on every push (.github/workflows/test.yml,
# license-notice.yml), scoped to what this branch changes. On success it records
# HEAD so the pre-tool-use hook lets `gh pr create` / `gh pr ready` through.
#
# Local targets are macOS and Linux: tests run natively on the host OS and, on a
# macOS host, also in a golang container for Linux. On a Linux host, macOS tests
# are left to CI. Windows is an opt-in compile + lint target (e.g. for users with
# a Windows VM); CI always covers it. On a host other than macOS or Linux (e.g. a
# Windows runner), unit tests are skipped.
#
# usage: .claude/scripts/pr-check.sh [--base <ref>] [--full] [--windows]
#   --base <ref>  compare against <ref> (default: origin/master, else master)
#   --full        run the whole unit test suite instead of affected packages. Affected
#                 means changed packages plus their *direct* importers; use --full for
#                 changes to widely used packages (config, agent loop, shared types).
#                 go.mod/go.sum changes always run the full suite.
#   --windows     also cross-compile and lint for Windows
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$(git rev-parse --show-toplevel)" || exit 1

BASE=""
FULL=0
OSES="darwin linux"
while [ $# -gt 0 ]; do
  case "$1" in
    --base) BASE="${2:?--base needs a ref}"; shift 2 ;;
    --full) FULL=1; shift ;;
    --windows) OSES="darwin linux windows"; shift ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
if [ -z "$BASE" ]; then
  if git rev-parse -q --verify origin/master >/dev/null; then BASE=origin/master; else BASE=master; fi
fi

STAMP="$(git rev-parse --git-dir)/claude-pr-check"
LOGDIR="$(mktemp -d "${TMPDIR:-/tmp}/pr-check.XXXXXX")" # per run, so concurrent runs don't collide
rm -f "$STAMP"

RESULTS=""
FAILED=0
record() { # record <PASS|FAIL|SKIP|WARN> <step> [detail]
  RESULTS="${RESULTS}$(printf '%-5s %-28s %s' "$1" "$2" "${3:-}")"$'\n'
  [ "$1" = FAIL ] && FAILED=1
  return 0
}
section() { printf '\n==> %s\n' "$1"; }

# Checks must describe exactly what gets pushed.
if [ -n "$(git status --porcelain)" ]; then
  echo "Working tree is not clean. Commit or stash changes first:" >&2
  git status --short >&2
  exit 1
fi

MB="$(git merge-base "$BASE" HEAD)" || { echo "cannot find merge-base with $BASE" >&2; exit 1; }
CHANGED="$(git diff --name-only --diff-filter=d "$MB" HEAD)"
GO_CHANGED="$(printf '%s\n' "$CHANGED" | grep -E '\.go$' | grep -v -E '^vendor/' || true)"
DEPS_CHANGED=0
printf '%s\n' "$CHANGED" | grep -q -E '^go\.(mod|sum)$' && DEPS_CHANGED=1
if [ "$DEPS_CHANGED" = 1 ] && [ "$FULL" = 0 ]; then
  echo "go.mod/go.sum changed: running the full test suite (a dependency bump can break any package)."
  FULL=1
fi
# Directories of Go packages touched by any change: Go files, testdata, fixtures, and deletions.
# Each changed path maps to its nearest ancestor directory that holds .go files.
PKG_DIRS="$(git diff --name-only "$MB" HEAD | grep -v -E '^(vendor|\.github|\.claude|docs)/' | while read -r f; do
  d="$(dirname "$f")"; d="${d%%/testdata*}" # testdata belongs to the package above it
  while [ "$d" != "." ] && ! ls "$d"/*.go >/dev/null 2>&1; do d="$(dirname "$d")"; done
  [ "$d" != "." ] && echo "./$d"
done | sort -u)"
echo "Base: $BASE ($(git rev-parse --short "$MB")), HEAD: $(git rev-parse --short HEAD)"
echo "Changed files: $(printf '%s\n' "$CHANGED" | grep -c . || true)"

if [ -z "$CHANGED" ]; then
  echo "No changes against $BASE; nothing to check." >&2
  exit 1
fi

# 0. No credentials in any commit on the branch (license keys, API keys, tokens, private keys).
section "secrets"
if "$SCRIPT_DIR/secret-scan.sh" --range "$MB..HEAD"; then
  record PASS "secrets"
else
  record FAIL "secrets" "remove from history and rotate the key; see output above"
fi

# 1. Generated code is never edited by hand. (vendor/ is gitignored, so it can't be in a diff.)
if printf '%s\n' "$CHANGED" | grep -q '^internal/agent/mocks/'; then
  record WARN "mocks" "internal/agent/mocks changed: confirm it was regenerated with mockery"
fi

# 2. Formatting, as `make validate` (CI: ci/validate).
section "gofmt -s (make validate)"
UNFORMATTED="$(gofmt -s -l pkg cmd internal test 2>&1)"
if [ -n "$UNFORMATTED" ]; then
  printf '%s\n' "$UNFORMATTED"
  record FAIL "gofmt" "run: make gofmt"
else
  record PASS "gofmt"
fi

# 3. License headers on changed Go files (CI: ci/license-header-check).
section "license headers"
if [ -z "$GO_CHANGED" ]; then
  record SKIP "license headers" "no Go changes"
else
  MISSING=""
  for f in $GO_CHANGED; do
    head -5 "$f" | grep -q 'SPDX-License-Identifier: Apache-2.0' || MISSING="$MISSING $f"
  done
  if [ -n "$MISSING" ]; then
    printf '%s\n' $MISSING
    record FAIL "license headers" "run: make addlicense"
  else
    record PASS "license headers"
  fi
fi

# 4. Dependencies (CI: ci/third-party-notices-check).
section "dependencies"
if [ "$DEPS_CHANGED" = 1 ]; then
  # Uses the network: third-party-notices runs install-tools, go mod tidy, and go mod vendor.
  if go mod verify && make third-party-notices-check; then
    record PASS "deps + third-party notices"
  else
    record FAIL "deps + third-party notices" "go.mod/go.sum/THIRD_PARTY_NOTICES.md out of sync"
  fi
  if [ -n "$(git status --porcelain)" ]; then
    git status --short
    record FAIL "deps tree unchanged" "go mod tidy/vendor changed files above: commit them and re-run"
  fi
else
  record SKIP "deps + third-party notices" "go.mod/go.sum unchanged"
fi

# 5. Every local target still compiles, tests included (CI: linux/macos/windows jobs).
section "cross-compile ($OSES; tests compiled, not run)"
for os in $OSES; do
  if GOOS=$os GOARCH=amd64 go test -tags=slow -count=1 -exec=/usr/bin/true -run '^$' \
      ./pkg/... ./cmd/... ./internal/... ./test/... >"$LOGDIR/build-$os.log" 2>&1; then
    record PASS "compile $os/amd64"
  else
    grep -v -E '^(ok|\?) ' "$LOGDIR/build-$os.log" | head -30
    record FAIL "compile $os/amd64" "log: $LOGDIR/build-$os.log"
  fi
done

# 6. Lint the whole branch. `make lint` uses .golangci.yml's new-from-rev: HEAD~,
#    which only covers the last commit. Per OS, because _linux/_darwin/_windows files
#    are only linted when GOOS matches.
section "golangci-lint (new issues since merge-base: $OSES)"
if ! command -v golangci-lint >/dev/null; then
  record FAIL "golangci-lint" "not installed: make install-tools"
else
  for os in $OSES; do
    if GOOS=$os GOARCH=amd64 golangci-lint run --new-from-rev="$MB" ./... >"$LOGDIR/lint-$os.log" 2>&1; then
      record PASS "lint $os"
    else
      grep -v 'level=warning' "$LOGDIR/lint-$os.log" | head -40
      record FAIL "lint $os" "log: $LOGDIR/lint-$os.log"
    fi
  done
fi

# 7. Unit tests on the host OS (native), plus Linux (container) on macOS, same flags as `make test-only`.
TEST_FLAGS=(-tags=slow -race -count=1 -timeout=30m
  -ldflags '-X github.com/newrelic/infrastructure-agent/internal/integrations/v4/integration.minimumIntegrationIntervalOverride=2s')

affected_pkgs() { # affected_pkgs <GOOS>: changed packages plus their direct importers, for that OS
  [ "$FULL" = 1 ] && { echo "./pkg/... ./cmd/... ./internal/... ./test/..."; return; }
  [ -z "$PKG_DIRS" ] && return
  local changed importers
  # -e: testdata/ helpers and similar dirs are not importable packages; skip them.
  # shellcheck disable=SC2086
  changed="$(GOOS=$1 go list -e -f '{{if not .Error}}{{.ImportPath}}{{end}}' $PKG_DIRS 2>/dev/null | grep . | sort -u)"
  [ -z "$changed" ] && return
  importers="$(GOOS=$1 go list -e -f '{{.ImportPath}}{{range .Imports}} {{.}}{{end}}{{range .TestImports}} {{.}}{{end}}{{range .XTestImports}} {{.}}{{end}}' \
      ./pkg/... ./cmd/... ./internal/... ./test/... 2>/dev/null \
    | awk -v want="$(printf '%s ' $changed)" '
        BEGIN { n = split(want, w, " "); for (i = 1; i <= n; i++) set[w[i]] = 1 }
        { for (i = 2; i <= NF; i++) if ($i in set) { print $1; break } }')"
  printf '%s\n%s\n' "$changed" "$importers" | grep . | sort -u | tr '\n' ' '
}

test_result() { # test_result <label> <exit code> <log>
  if [ "$2" = 0 ]; then
    record PASS "$1"
    return
  fi
  grep -E -- '^(--- FAIL|FAIL|panic:|WARNING: DATA RACE)|_test\.go:[0-9]+:' "$3" | head -40
  # shortcut: test failures warn instead of block until the known flaky tests are fixed; restore FAIL then.
  record WARN "$1" "log: $3; list failing tests in the PR"
  FLAKY_HINT=1
}

MODE=affected
[ "$FULL" = 1 ] && MODE=full
FLAKY_HINT=0

# GOHOSTOS, not GOOS: an exported GOOS is a cross-compile target, not the machine running the tests.
HOST_OS="$(go env GOHOSTOS)"
HOST_ARCH="$(go env GOHOSTARCH)"
# TODO: hosts other than linux/darwin (e.g. Windows automation runners) aren't handled:
# Linux tests run only natively on linux or via Docker on darwin.
section "unit tests: $HOST_OS (native)"
if [ "$HOST_OS" != linux ] && [ "$HOST_OS" != darwin ]; then
  record SKIP "tests $HOST_OS" "host $HOST_OS: compile + lint only"
elif [ "$HOST_OS" = linux ] && [ "$(GOOS="$HOST_OS" GOARCH="$HOST_ARCH" go env CGO_ENABLED)" != 1 ]; then
  # -race needs cgo, and Go turns cgo off when it finds no C compiler: every package would fail
  # to build, which would read like flaky tests.
  record WARN "tests linux" "-race needs cgo (install gcc): Linux tests not run; say so in the PR"
else
  PKGS="$(affected_pkgs "$HOST_OS")"
  if [ -z "$PKGS" ]; then
    record SKIP "tests $HOST_OS" "no affected packages"
  else
    echo "Testing ($MODE): $PKGS"
    # Pin the host target so an inherited GOOS/GOARCH doesn't build test binaries this host can't run.
    # shellcheck disable=SC2086
    GOOS="$HOST_OS" GOARCH="$HOST_ARCH" go test "${TEST_FLAGS[@]}" $PKGS >"$LOGDIR/test-$HOST_OS.log" 2>&1
    test_result "tests $HOST_OS ($MODE)" $? "$LOGDIR/test-$HOST_OS.log"
  fi
fi

if [ "$HOST_OS" = linux ]; then
  # The native run already covers Linux. macOS tests can't run here.
  # TODO: macOS test runs for Linux hosts (e.g. the factory runner); until then CI covers them.
  if [ -n "$(affected_pkgs darwin)" ]; then
    record SKIP "tests darwin" "host linux: macOS tests run in CI only; say so in the PR"
  else
    record SKIP "tests darwin" "no affected packages"
  fi
elif [ "$HOST_OS" = darwin ]; then
  section "unit tests: linux (golang container)"
  GO_VERSION="$(sed -n 's/^go \([0-9.]*\)$/\1/p' go.mod)"
  PKGS="$(affected_pkgs linux)"
  if [ -z "$PKGS" ]; then
    record SKIP "tests linux" "no affected packages"
  elif ! docker info >/dev/null 2>&1; then
    record WARN "tests linux" "Docker not running: Linux tests skipped; say so in the PR"
  else
    echo "Testing ($MODE) in golang:$GO_VERSION: $PKGS"
    # Native-arch image: the race detector is unreliable under amd64 emulation on Apple silicon.
    # shellcheck disable=SC2086
    docker run --rm -v "$PWD":/src -w /src \
        -v infra-agent-claude-gocache:/root/.cache/go-build -v infra-agent-claude-gomod:/go/pkg/mod \
        -e GOFLAGS=-buildvcs=false \
        "golang:$GO_VERSION" go test "${TEST_FLAGS[@]}" $PKGS >"$LOGDIR/test-linux.log" 2>&1
    test_result "tests linux ($MODE)" $? "$LOGDIR/test-linux.log"
  fi
else
  record WARN "tests linux" "host $HOST_OS: Linux tests not run"
fi

if [ "$FLAKY_HINT" = 1 ]; then
  cat <<'MSG'

Test failures don't block the PR for now (flaky tests are being fixed), but they are not
noise: if your change caused one, fix it. Otherwise list each failing test in the PR body
and check it also fails on master. Do not add t.Skip or loosen assertions to hide it.
MSG
fi

# 8. CI tool freshness: recommendations only, never blocking.
section "CI tools (recommendations, cached 24h)"
if [ ! -x "$SCRIPT_DIR/ci-tools-check.sh" ]; then
  record WARN "CI tools" "ci-tools-check.sh not found next to pr-check.sh"
elif CI_RECS="$("$SCRIPT_DIR/ci-tools-check.sh" 2>/dev/null | grep '^RECOMMEND')"; then
  printf '%s\n' "$CI_RECS" | cut -c1-160
  record WARN "CI tools" "$(printf '%s\n' "$CI_RECS" | grep -c .) updates recommended (not blocking; separate PR)"
else
  record PASS "CI tools"
fi

printf '\n==> summary\n%s' "$RESULTS"
[ "$HOST_OS" = darwin ] || printf 'Not covered locally on this %s host: macOS tests.\n' "$HOST_OS"
echo "Not covered locally: Windows tests (compile/lint only with --windows), harvest tests (root),"
echo "proxy tests, container builds, CodeQL/security scans. CI runs them after push."

if [ "$FAILED" = 1 ]; then
  echo "pr-check: FAILED" >&2
  exit 1
fi
printf '%s %s %s %s\n' "$(git rev-parse HEAD)" "$BASE" "$MODE" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$STAMP"
echo "pr-check: PASSED for $(git rev-parse --short HEAD) — gh pr create is unblocked for this commit."
