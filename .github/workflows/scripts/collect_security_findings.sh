#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# Collects open security findings for the security-autofix workflow into one JSON file:
#   - GitHub code scanning alerts on master (CodeQL, Trivy SARIF), HIGH/CRITICAL only
#   - Dependabot alerts, HIGH/CRITICAL only (needs a token that can read them)
#   - the failing log excerpt of the latest master run of security.yml and trivy.yml
# plus the open PRs the bot already created, so they are not fixed twice.
#
# Usage: collect_security_findings.sh <output.json>
# Requires: gh (GH_TOKEN set), jq. GITHUB_REPOSITORY is set by Actions.
# Sets the has_findings output when GITHUB_OUTPUT is available.
set -uo pipefail

OUT="${1:?usage: $0 <output.json>}"
REPO="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is not set}"
LABEL="security-autofix"
LOG_LINES=150

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

warn() { echo "::warning::$*"; }
die() { echo "::error::$*" >&2; exit 1; }

# Without these every source would fail and the run would report "no findings".
for tool in gh jq; do command -v "$tool" >/dev/null || die "$tool is not installed"; done

for f in code-scanning dependabot run-logs open-prs; do echo '[]' >"$TMP/$f.json"; done

# 1. Code scanning
if gh api --paginate "repos/$REPO/code-scanning/alerts?state=open&ref=refs/heads/master&per_page=100" >"$TMP/cs-raw.json" 2>"$TMP/cs.err"; then
  jq -s '[ .[][]
    | select((.rule.security_severity_level // "") | IN("critical", "high"))
    | { kind: "code-scanning", id: .number, tool: .tool.name, rule: .rule.id,
        severity: .rule.security_severity_level, description: .rule.description,
        message: .most_recent_instance.message.text, location: .most_recent_instance.location,
        url: .html_url } ]' "$TMP/cs-raw.json" >"$TMP/code-scanning.json"
else
  die "code scanning alerts unavailable: $(head -c 300 "$TMP/cs.err")"
fi

# 2. Dependabot (GITHUB_TOKEN cannot read these; the fallback token must)
if gh api --paginate "repos/$REPO/dependabot/alerts?state=open&severity=critical,high&per_page=100" >"$TMP/dep-raw.json" 2>"$TMP/dep.err"; then
  jq -s '[ .[][]
    | { kind: "dependabot", id: .number, package: .dependency.package.name,
        ecosystem: .dependency.package.ecosystem, manifest: .dependency.manifest_path,
        severity: .security_advisory.severity, ghsa: .security_advisory.ghsa_id,
        cve: .security_advisory.cve_id, summary: .security_advisory.summary,
        vulnerable_range: .security_vulnerability.vulnerable_version_range,
        first_patched: .security_vulnerability.first_patched_version.identifier,
        url: .html_url } ]' "$TMP/dep-raw.json" >"$TMP/dependabot.json"
else
  warn "Dependabot alerts unavailable (needs a token with Dependabot alert access): $(head -c 300 "$TMP/dep.err")"
fi

# 3. Latest failed master runs of the scan workflows
for wf in security.yml trivy.yml; do
  RUN="$(gh run list --repo "$REPO" --workflow "$wf" --branch master --limit 1 \
    --json databaseId,conclusion,url 2>/dev/null | jq -c '.[0] // empty')"
  [ -n "$RUN" ] || continue
  [ "$(jq -r .conclusion <<<"$RUN")" = failure ] || continue
  ID="$(jq -r .databaseId <<<"$RUN")"
  # Failed-step logs only, ANSI stripped, last lines (the scanner summary is at the end).
  EXCERPT="$(gh run view "$ID" --repo "$REPO" --log-failed 2>/dev/null |
    sed -E 's/\x1b\[[0-9;]*[A-Za-z]//g' | tail -n "$LOG_LINES")"
  jq --arg wf "$wf" --arg url "$(jq -r .url <<<"$RUN")" --arg log "$EXCERPT" \
    '. + [{kind: "run-log", id: $wf, workflow: $wf, url: $url, log_excerpt: $log}]' \
    "$TMP/run-logs.json" >"$TMP/run-logs.new" && mv "$TMP/run-logs.new" "$TMP/run-logs.json"
done

# 4. PRs the bot already has open. Required: without them the bot would open duplicates.
gh pr list --repo "$REPO" --state open --label "$LABEL" --limit 100 \
  --json number,title,headRefName,url >"$TMP/open-prs.raw" 2>"$TMP/prs.err" ||
  die "could not list open $LABEL PRs: $(head -c 300 "$TMP/prs.err")"
mv "$TMP/open-prs.raw" "$TMP/open-prs.json"

jq -n \
  --slurpfile cs "$TMP/code-scanning.json" --slurpfile dep "$TMP/dependabot.json" \
  --slurpfile logs "$TMP/run-logs.json" --slurpfile prs "$TMP/open-prs.json" \
  '{ findings: ($cs[0] + $dep[0] + $logs[0]), open_prs: $prs[0] }' >"$OUT"

COUNT="$(jq '.findings | length' "$OUT")"
echo "Collected $COUNT finding(s); $(jq '.open_prs | length' "$OUT") open $LABEL PR(s)."
if [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "has_findings=$([ "$COUNT" -gt 0 ] && echo true || echo false)" >>"$GITHUB_OUTPUT"
fi
