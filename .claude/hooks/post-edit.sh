#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# PostToolUse on Edit/Write: format Go files the way CI and golangci-lint expect,
# and tell Claude (exit 2) when a Go file has no license header.
set -uo pipefail

FILE="$(jq -r '.tool_input.file_path // ""')"
case "$FILE" in
  *.go) ;;
  *) exit 0 ;;
esac
case "$FILE" in
  */vendor/*) exit 0 ;;
esac
[ -f "$FILE" ] || exit 0

gofmt -s -w "$FILE"
command -v gofumpt >/dev/null && gofumpt -w "$FILE"
command -v goimports >/dev/null && goimports -w "$FILE"

# Only new files: a few tracked files predate the header rule; don't push unrelated edits to them.
if ! git -C "$(dirname "$FILE")" ls-files --error-unmatch "$FILE" >/dev/null 2>&1 &&
   ! head -5 "$FILE" | grep -q 'SPDX-License-Identifier: Apache-2.0'; then
  echo "$FILE is missing the license header. Add as the first two lines:" >&2
  echo "// Copyright $(date +%Y) New Relic Corporation. All rights reserved." >&2
  echo "// SPDX-License-Identifier: Apache-2.0" >&2
  exit 2
fi
exit 0
