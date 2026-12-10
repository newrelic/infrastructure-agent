#!/usr/bin/env bash
# Copyright 2026 New Relic Corporation. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
#
# Self-test for pre-tool-use.sh: .claude/hooks/pre-tool-use_test.sh
set -uo pipefail

cd "$(git rev-parse --show-toplevel)" || exit 1
export CLAUDE_PROJECT_DIR="$PWD"
# CI runners have no git identity; throwaway repos below need one to commit.
export GIT_AUTHOR_NAME=selftest GIT_AUTHOR_EMAIL=selftest@example.invalid
export GIT_COMMITTER_NAME=selftest GIT_COMMITTER_EMAIL=selftest@example.invalid
HOOK=.claude/hooks/pre-tool-use.sh
FAILS=0

t() { # t <want exit> <tool> <input field> <value>
  local rc=0
  jq -n --arg t "$2" --arg f "$3" --arg v "$4" --arg p "$PWD/pkg/x.yml" '{tool_name: $t, tool_input: ({($f): $v} + (if $f == "content" then {file_path: $p} else {} end))}' |
    "$HOOK" >/dev/null 2>&1 || rc=$?
  if [ "$rc" != "$1" ]; then
    FAILS=$((FAILS + 1))
    printf 'FAIL want=%s got=%s  %s: %s\n' "$1" "$rc" "$2" "$(head -1 <<<"$4")"
  fi
}

t 0 Bash command "make -C build/container/ build/base AGENT_VERSION=1.0.0"
t 2 Bash command "make -C build/container/ build/base-arm64 AGENT_VERSION=1.0.0"
t 2 Bash command "make -C build/container/ publish/base"
t 2 Bash command "DOCKER_PUBLISH=true make -C build/container/ build/base"
t 2 Bash command "bash -c \"DOCKER_PUBLISH=true make -C build/container/ build/base\""
t 2 Bash command "docker push newrelic/infrastructure:1"
t 2 Bash command "go get github.com/foo/bar"
t 0 Bash command "cd x && go mod download" # harmless: go build fetches modules anyway
t 0 Bash command "go test ./pkg/..."
t 0 Bash command "git push -u origin feat/master-fix"
t 2 Bash command "git push origin HEAD:master"
t 2 Bash command "git push origin master"
t 2 Bash command "git push --force origin feat/x"
t 0 Bash command "git push --force-with-lease origin feat/x"
t 0 Bash command "gh pr view 12"
t 2 Edit file_path "$PWD/vendor/github.com/x/y.go"
t 2 Write file_path "$PWD/internal/agent/mocks/AgentContext.go"
t 0 Edit file_path "$PWD/pkg/config/config.go"
t 0 Read file_path "$PWD/vendor/x.go"
# Heredoc bodies are prose, not commands.
t 0 Bash command $'git commit -q -F - <<\'EOF\'\nblock go get, docker push, and git push --force to master\nEOF\ngit log -1'
# ...but commands after the heredoc are still checked.
t 2 Bash command $'cat <<EOF > /tmp/x\nhello\nEOF\ngo get foo'
# A conventional title inside the body doesn't satisfy the --title check.
t 2 Bash command $'gh pr create --title \'bad title\' --body "$(cat <<\'BODY\'\nfix: x\nBODY\n)"'

# Review findings: bypasses that must block.
t 2 Bash command "gh pr new --draft --title 'fix: x'"
t 2 Bash command "gh api repos/newrelic/infrastructure-agent/pulls -X POST -f title=x"
t 2 Bash command $'bash <<\'EOF\'\ngo get foo\nEOF'
t 2 Bash command $'cat <<<foo\ngo get foo'
t 2 Bash command $'echo $((1<<n))\ngo get foo'
t 2 Bash command "git push -fu origin feat/x"
t 2 Bash command "git push origin +feat/x"
t 2 Bash command "git push origin HEAD:refs/heads/master"
t 2 Bash command "DOCKER_PUBLISH=\"true\" make -C build/container/ build/base"
t 2 Bash command "DOCKER_PUBLISH='true' make -C build/container/ build/base"
t 2 Bash command "docker buildx build --output type=registry ."
# Review findings: false positives that must pass.
t 0 Bash command "git push origin feat/x && git log main"
t 0 Bash command "git push origin feat/x; rm -f /tmp/a"
t 0 Bash command "gh pr create --help"
t 0 Bash command "ls build/publish/"
t 0 Bash command "git push --follow-tags origin feat/x"

# Secrets in edits (fake keys assembled at runtime so this file stays clean).
t 2 Write content "$(printf 'license_key: %s%sNRAL' 0123456789abcdef0123456789abcdef abcd)"
t 0 Write content "license_key: <YOUR_LICENSE_KEY>"
# A Write that creates new directories is still checked.
t 2 Write file_path "$PWD/vendor/new/dir/x.go"

# Heredoc stripping: "x.sh" in a tee target is not a shell, so the body is still prose.
t 0 Bash command $'tee notes.sh <<\'EOF\'\ndo not go get\nEOF'

# Without jq the hook fails closed instead of silently allowing everything.
rc=0; echo '{}' | env PATH=/nonexistent /bin/bash "$HOOK" >/dev/null 2>&1 || rc=$?
[ "$rc" = 2 ] || { FAILS=$((FAILS + 1)); echo "FAIL want=2 got=$rc  missing jq"; }

# Cases that need repo state: a throwaway repo on master, passed as the tool's cwd.
REPO_T="$(mktemp -d)"
trap 'rm -rf "$REPO_T"' EXIT
git -C "$REPO_T" init -q -b master && git -C "$REPO_T" commit -q --allow-empty -m init ||
  { echo "FAIL could not create the throwaway repo"; exit 1; }
tcd() { # tcd <want exit> <cwd> <command> [block message substring]
  local rc=0 out
  out="$(jq -n --arg c "$3" --arg d "$2" '{tool_name: "Bash", cwd: $d, tool_input: {command: $c}}' |
    "$HOOK" 2>&1 >/dev/null)" || rc=$?
  if [ "$rc" != "$1" ] || [[ "$out" != *"${4:-}"* ]]; then
    FAILS=$((FAILS + 1)); printf 'FAIL want=%s got=%s want msg=%q  (cwd %s) %s\n  %s\n' "$1" "$rc" "${4:-}" "$2" "$3" "$out"
  fi
}
tc() { tcd "$1" "$REPO_T" "$2" "${3:-}"; } # tc <want exit> <command> [message], cwd = the throwaway repo
ONMASTER="you are on master"
NOSTAMP="passing on the current commit"
NOREPO="$(mktemp -d)"
trap 'rm -rf "$REPO_T" "$NOREPO"' EXIT
# Regex checks still apply from a directory that isn't a repo.
tcd 2 "$NOREPO" "cd $REPO_T && git push --force origin feat/x"
tcd 2 "$NOREPO" "cd $REPO_T && git push origin master"
# `cd` and `git -C` are followed to the repo the command touches (on master here).
tcd 2 "$NOREPO" "cd $REPO_T && git push -u origin HEAD" "$ONMASTER"
tcd 2 "$NOREPO" "git -C $REPO_T push -u origin HEAD" "$ONMASTER"
# Global options before the subcommand don't hide it.
tc 2 "git --no-pager push --force origin feat/x"
tc 2 "git -c push.default=current push"
tc 2 "git push -u origin HEAD" "$ONMASTER" # pushes master
tc 2 "git push" "$ONMASTER"
tc 0 "git push -u origin feat/x"
# Space-separated long options, quoted -C paths, and subshells don't hide the push.
tc 2 "git --git-dir .git push --force origin feat/x"
mkdir -p "$NOREPO/a b" && git -C "$NOREPO/a b" init -q -b master &&
  git -C "$NOREPO/a b" commit -q --allow-empty -m init
tcd 2 "$NOREPO" "git -C \"$NOREPO/a b\" push -u origin HEAD" "$ONMASTER"
tcd 2 "$NOREPO" "cd '$NOREPO/a b' && git push -u origin HEAD" "$ONMASTER"
tcd 2 "$NOREPO" "cd \"$NOREPO/a b\" && git push -u origin HEAD" "$ONMASTER"
tcd 2 "$NOREPO" "(cd $REPO_T && git push -u origin HEAD)" "$ONMASTER"
# The PR gate checks the stamp of the repo the command runs in, after any cd.
echo "$(git -C "$REPO_T" rev-parse HEAD) origin/master affected now" >"$REPO_T/.git/claude-pr-check"
tc 0 "gh pr create --title 'fix: x'"
tcd 0 "$NOREPO" "cd $REPO_T && gh pr create --title 'fix: x'"
tcd 2 "$NOREPO" "gh pr create --title 'fix: x'" "find the repository" # no repo: block, don't skip
tcd 2 "$NOREPO" "cd '$NOREPO/a b' && gh pr create --title 'fix: x'" "$NOSTAMP" # that repo has no stamp
tcd 2 "$REPO_T" "cd '$NOREPO/a b' && gh pr create --title 'fix: x'" "$NOSTAMP" # not the cwd's stamp
printf 'license_key: %s%sNRAL\n' 0123456789abcdef0123456789abcdef abcd >"$REPO_T/untracked.yml"
tc 0 "git commit -q -m x"         # untracked file is not part of a plain commit
tc 2 "git add -A && git commit -q -m x"
tc 2 "git commit -qam x && git add untracked.yml" # -a with an add in the same command
git -C "$REPO_T" add untracked.yml
tc 2 "git commit -q -m x"         # now staged
tc 2 "git -c user.name=x commit -q -m x"
tcd 2 "$NOREPO" "git -C $REPO_T commit -q -m x"
tc 2 "git commit -C HEAD"         # commit's own -C (reuse message) isn't git's global -C

if [ "$FAILS" = 0 ]; then echo "pre-tool-use: all cases pass"; else exit 1; fi
