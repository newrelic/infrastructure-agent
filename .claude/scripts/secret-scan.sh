#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# Finds New Relic license/API keys and other credentials in added lines.
# Prints "path:line: kind" for each hit, never the secret itself. Exit 1 on hits.
#
# usage:
#   secret-scan.sh --staged             the index (what a plain `git commit` records)
#   secret-scan.sh --worktree           staged + unstaged changes and untracked text files under 1 MB
#   secret-scan.sh --range <a>..<b>     every commit in the range, so a key added and later removed
#                                       is still found (it stays in the pushed history)
#   secret-scan.sh --stdin <path>       content on stdin, labelled <path> (for editor hooks)
#
# A line containing "nr-secret-scan:allow" is skipped (for deliberate fake fixtures).
set -uo pipefail
TAB="$(printf '\t')"

cd "$(git rev-parse --show-toplevel)" || exit 2

# kind<TAB>regex (grep -E). License keys: 40 chars ending in NRAL; region-prefixed keys too.
# read -d '' instead of $(cat <<EOF): bash 3.2 mis-parses the quotes in a heredoc inside $( ).
IFS= read -r -d '' PATTERNS <<'EOF'
New Relic user/admin/insights/browser key	NR(AK|AA|II|IQ|JS|SA)-[A-Za-z0-9]{20,}
New Relic license key	(^|[^A-Za-z0-9])[A-Za-z0-9]{36}NRAL([^A-Za-z0-9]|$)
license key assignment	[Ll][Ii][Cc][Ee][Nn][Ss][Ee][_ -]?[Kk][Ee][Yy]["']?[[:space:]]*[:=][[:space:]]*["']?[A-Za-z0-9]{32,}
AWS access key	(^|[^A-Z0-9])(AKIA|ASIA)[0-9A-Z]{16}([^A-Z0-9]|$)
GitHub token	(gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{60,})
Slack token	xox[baprs]-[A-Za-z0-9-]{10,}
private key	-----BEGIN ([A-Z]+ )*PRIVATE KEY-----
EOF

added_lines() { # -> "path<TAB>line<TAB>text" for each added line
  case "$1" in
    --staged) git diff -U0 --no-color --cached | diff_to_lines ;;
    --worktree)
      git diff -U0 --no-color HEAD | diff_to_lines
      # Bounded so the hook stays inside its timeout: skip binaries and files over 1 MB.
      git ls-files --others --exclude-standard -z | while IFS= read -r -d '' f; do
        [ -f "$f" ] && [ "$(wc -c <"$f")" -le 1048576 ] && grep -Iq . "$f" &&
          awk -v p="$f" '{ print p "\t" NR "\t" $0 }' "$f"
      done
      ;;
    --range) git log -p -U0 --no-color --format= "${2:?--range needs <a>..<b>}" | diff_to_lines ;;
    --stdin) awk -v p="$2" '{ print p "\t" NR "\t" $0 }' ;;
    *) echo "usage: secret-scan.sh --staged | --worktree | --range <a>..<b> | --stdin <path>" >&2; exit 2 ;;
  esac
}

diff_to_lines() {
  awk '
    /^\+\+\+ / { path = substr($0, 7); next }   # "+++ b/<path>"
    /^@@/ { split($3, a, ","); line = substr(a[1], 2) + 0; next }
    /^\+/ { print path "\t" line "\t" substr($0, 2); line++; next }
  '
}

LINES="$(added_lines "$@" | grep -v 'nr-secret-scan:allow')"
[ -n "$LINES" ] || exit 0

HITS=""
while IFS=$'\t' read -r kind re; do
  [ -n "$re" ] || continue # an empty regex would match every line
  MATCHES="$(printf '%s\n' "$LINES" | grep -E -- "$re")"
  [ -n "$MATCHES" ] || continue
  case "$kind" in
    "private key") # TLS fixtures for tests are expected; anywhere else is a leak.
      MATCHES="$(printf '%s\n' "$MATCHES" | grep -v -E "^([^$TAB]*/)?(testdata|test)/|^[^$TAB]*_test\.go$TAB")" ;;
    "license key assignment") # obvious placeholders, e.g. jpxxxx6789..., <YOUR_KEY>
      MATCHES="$(printf '%s\n' "$MATCHES" | grep -v -E 'xxxx|XXXX|0{32}|1234567890123')" ;;
  esac
  [ -n "$MATCHES" ] || continue
  HITS="$HITS$(printf '%s\n' "$MATCHES" | awk -F'\t' -v k="$kind" '{ print $1 ":" $2 ": " k }')"$'\n'
done <<<"$PATTERNS"

[ -n "$(printf '%s' "$HITS" | tr -d '\n')" ] || exit 0
printf '%s' "$HITS" | grep . | sort -u
cat <<'MSG' >&2
Possible secrets found (values not shown). Never commit license keys, API keys, or credentials:
use environment variables (NRIA_LICENSE_KEY) or placeholders like <YOUR_LICENSE_KEY>.
If a hit is a deliberate fake for a test, add "nr-secret-scan:allow" in a comment on that line.
If a real key was already committed or pushed, rotate it: removing it from history is not enough.
MSG
exit 1
