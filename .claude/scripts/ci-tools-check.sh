#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# Recommends CI tool updates: Go (go.mod, build/Dockerfile), the GOTOOLS pins in
# Makefile.Common, and GitHub Actions used in .github/. Never fails; prints one
# RECOMMEND line per outdated item. Results are cached for 24h.
#
# usage: .claude/scripts/ci-tools-check.sh [--refresh]
set -uo pipefail

cd "$(git rev-parse --show-toplevel)" || exit 0
CACHE="$(git rev-parse --git-common-dir)/claude-ci-tools-check"

mtime() { stat -f %m "$1" 2>/dev/null || stat -c %Y "$1" 2>/dev/null || echo 0; }
if [ "${1:-}" != "--refresh" ] && [ -f "$CACHE" ] && [ $(( $(date +%s) - $(mtime "$CACHE") )) -lt 86400 ]; then
  cat "$CACHE"
  exit 0
fi

latest_release() { # owner/repo -> latest release tag, only if it looks like a version
  local tag
  tag="$(gh api "repos/$1/releases/latest" --jq .tag_name 2>/dev/null)" ||
    tag="$(curl -fsS --max-time 10 "https://api.github.com/repos/$1/releases/latest" 2>/dev/null | jq -r '.tag_name // empty')" ||
    tag=""
  [[ "$tag" =~ ^v?[0-9]+(\.[0-9]+)*$ ]] && echo "$tag"
  return 0
}
is_newer() { # is_newer <latest> <current>: true if latest > current (versions without leading v)
  [ -n "$1" ] && [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" = "$1" ]
}
recommend() { printf 'RECOMMEND  %-44s %-22s %s\n' "$1" "$2" "$3"; }

check() {
  # Go toolchain.
  local gomod latest_go docker_go
  gomod="$(sed -n 's/^go \([0-9.]*\)$/\1/p' go.mod)"
  latest_go="$(curl -fsS --max-time 10 'https://go.dev/dl/?mode=json' 2>/dev/null | jq -r '.[0].version // empty' | sed 's/^go//')"
  is_newer "$latest_go" "$gomod" && recommend "Go (go.mod)" "$gomod -> $latest_go" "go.mod, build/Dockerfile"
  docker_go="$(sed -n 's/^ARG GO_VERSION=\(.*\)$/\1/p' build/Dockerfile)"
  [ -n "$docker_go" ] && [ "$docker_go" != "$gomod" ] && \
    recommend "Go (build/Dockerfile)" "$docker_go != $gomod" "build/Dockerfile ARG GO_VERSION should match go.mod"

  # Tools pinned in Makefile.Common.
  local mod ver repo latest
  while read -r mod ver; do
    case "$mod" in
      github.com/*) repo="$(cut -d/ -f2,3 <<<"$mod")" ;;
      go.elastic.co/*) repo="elastic/${mod#go.elastic.co/}" ;;
      *) continue ;;
    esac
    latest="$(latest_release "$repo")"
    is_newer "${latest#v}" "${ver#v}" && recommend "$repo" "$ver -> $latest" "Makefile.Common GOTOOLS"
  done < <(sed -n 's/^GOTOOLS += " *\([^@]*\)@\([^"]*\)"$/\1 \2/p' Makefile.Common)

  # Local golangci-lint vs the CI pin (different versions report different issues).
  local pinned installed
  pinned="$(sed -n 's/.*golangci-lint@v\([0-9.]*\).*/\1/p' Makefile.Common | head -1)"
  installed="$(golangci-lint version 2>/dev/null | sed -n 's/.*version \([0-9.]*\).*/\1/p')"
  [ -n "$installed" ] && [ -n "$pinned" ] && [ "$installed" != "$pinned" ] && \
    recommend "local golangci-lint" "$installed != CI $pinned" "align local install or bump the pin"

  # GitHub Actions: compare each pinned version tag with the latest release.
  local action ref files
  while read -r action ref; do
    files="$(grep -rlE "uses: *$action(/[^@ ]*)?@$ref" .github | sed 's#.*/##' | sort -u)"
    files="$(printf '%s\n' "$files" | grep -c .) files: $(printf '%s\n' "$files" | head -3 | paste -sd, -)$(
      [ "$(printf '%s\n' "$files" | grep -c .)" -gt 3 ] && echo ', ...')"
    case "$ref" in
      main|master) recommend "$action@$ref" "unpinned branch" "pin a release tag or SHA: $files"; continue ;;
    esac
    [[ "$ref" =~ ^v?[0-9]+(\.[0-9]+)*$ ]] || continue # SHA pins are deliberate
    latest="$(latest_release "$action")"
    [ -n "$latest" ] || continue
    if [[ "$ref" =~ ^v?[0-9]+$ ]]; then # major-only pin: compare majors
      latest="$(sed -E 's/^v?([0-9]+).*/v\1/' <<<"$latest")"
    fi
    is_newer "${latest#v}" "${ref#v}" && recommend "$action" "$ref -> $latest" "$files"
  done < <(grep -rhoE 'uses: *[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[A-Za-z0-9_./-]+)?@[A-Za-z0-9_.-]+' .github 2>/dev/null |
    sed -E 's/uses: *//; s#^([^/]+/[^/@]+)[^@]*@#\1 #' | sort -u)
}

OUT="$(check)"
if [ -z "$OUT" ] && ! { gh api rate_limit >/dev/null 2>&1 || curl -fsS --max-time 5 https://api.github.com/rate_limit >/dev/null 2>&1; }; then
  echo "CI tools: check skipped, GitHub API unreachable (not cached)."
  exit 0
fi
[ -n "$OUT" ] || OUT="CI tools: no updates recommended."
printf '%s\n' "$OUT" | tee "$CACHE"
