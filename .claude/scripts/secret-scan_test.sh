#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# Self-test for secret-scan.sh. Fake keys are assembled at runtime so this file
# never contains a key-shaped string itself.
set -uo pipefail

cd "$(git rev-parse --show-toplevel)" || exit 1
SCAN=.claude/scripts/secret-scan.sh
# CI runners have no git identity; the throwaway repo below needs one to commit.
export GIT_AUTHOR_NAME=selftest GIT_AUTHOR_EMAIL=selftest@example.invalid
export GIT_COMMITTER_NAME=selftest GIT_COMMITTER_EMAIL=selftest@example.invalid
FAILS=0
H32="0123456789abcdef0123456789abcdef"

t() { # t <want exit> <path> <content>
  local rc=0
  printf '%s\n' "$3" | "$SCAN" --stdin "$2" >/dev/null 2>&1 || rc=$?
  if [ "$rc" != "$1" ]; then
    FAILS=$((FAILS + 1))
    printf 'FAIL want=%s got=%s  %s\n' "$1" "$rc" "$2"
  fi
}

# Must be caught.
t 1 pkg/config/x.go "key := \"NRAK-$(printf 'A%.0s' {1..27})\""
t 1 newrelic-infra.yml "license_key: ${H32}abcdNRAL"
t 1 newrelic-infra.yml "license_key: eu01xx${H32:0:30}NRAL"
t 1 build/env.sh "export NRIA_LICENSE_KEY=${H32}${H32:0:8}"
t 1 config.yml "licenseKey: \"${H32}1234\""
t 1 deploy.sh "AWS_ACCESS_KEY_ID=AKIA$(printf 'Q%.0s' {1..16})"
t 1 scripts/ci.sh "token=ghp_$(printf 'a%.0s' {1..36})"
t 1 pkg/x/key.pem "-----BEGIN RSA PRIVATE KEY""-----"
t 1 pkg/x/key.pem "-----BEGIN PRIVATE KEY""-----"

# Must pass.
t 0 pkg/integrations/v4/logs/cfg_test.go "outputBlockJP.LicenseKey = \"jpxxxx6789012345678901234567890123456789\""
t 0 newrelic-infra.yml "license_key: <YOUR_LICENSE_KEY>"
t 0 newrelic-infra.yml "license_key: \${NRIA_LICENSE_KEY}"
t 0 internal/httpapi/testdata/server-key.pem "-----BEGIN PRIVATE KEY""-----"
t 0 internal/agent/event_sender_test.go "var serverKey = \`-----BEGIN RSA PRIVATE KEY""-----"
t 0 pkg/config/x_test.go "key := \"NRAK-$(printf 'A%.0s' {1..27})\" // nr-secret-scan:allow fake"
t 0 pkg/x/y.go "commit := \"${H32}abcdef01\"" # a git SHA is not a key

# A key committed and then deleted is still in the pushed history.
REPO_T="$(mktemp -d)"
trap 'rm -rf "$REPO_T"' EXIT
ABS_SCAN="$PWD/$SCAN"
(
  cd "$REPO_T" && git init -q -b master && git commit -q --allow-empty -m base &&
    printf 'license_key: %sabcdNRAL\n' "$H32" >k.yml && git add k.yml && git commit -q -m add &&
    git rm -q k.yml && git commit -q -m remove
) || exit 1
rc=0; (cd "$REPO_T" && "$ABS_SCAN" --range HEAD~2..HEAD >/dev/null 2>&1) || rc=$?
[ "$rc" = 1 ] || { FAILS=$((FAILS + 1)); echo "FAIL want=1 got=$rc  key added then removed in history"; }

if [ "$FAILS" = 0 ]; then echo "secret-scan: all cases pass"; else exit 1; fi
