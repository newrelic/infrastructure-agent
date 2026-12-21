---
name: pr
description: Validate and open a pull request for the infrastructure agent. Runs the local PR gate (.claude/scripts/pr-check.sh), pushes the branch, and opens a draft PR against master with a conventional-commit title. Use for /pr or whenever asked to open, create, or submit a PR.
---

# Open a PR

The `gh pr create` / `gh pr ready` commands are blocked by a hook until `pr-check.sh` has passed on the current HEAD with a clean tree. Don't try to get around it.

## Steps

1. **Branch**: never work on `master`. If on it, create `<type>/<short-topic>` first.
2. **Commit everything**: `git status` must be clean. Commit subjects follow Conventional Commits (`feat:`, `fix(scope):`, `chore(deps):` …), matching `git log master`. Write the message with `git commit -F - <<'EOF'` (a heredoc), not `-m`: the guard hook ignores heredoc bodies but reads `-m` text as part of the command.
3. **Run the gate** as its own command (not chained with `gh pr create`):
   ```bash
   .claude/scripts/pr-check.sh            # affected packages
   .claude/scripts/pr-check.sh --full     # whole suite: use for config, agent loop, or cross-cutting changes
   .claude/scripts/pr-check.sh --windows  # also compile + lint for Windows (when you touched *_windows.go)
   ```
   It tests natively on the host OS, plus Linux in a golang container on macOS hosts (needs Docker). Fix every FAIL, commit, re-run.
   - **Test failures are WARN for now** (known flaky tests are being fixed). Fix any your change caused. List the others in the PR body, noting whether they also fail on master. Never add `t.Skip` or loosen assertions to hide them.
   - **WARN lines**: explain Linux tests skipped (Docker not running) in the PR body. `CI tools` recommendations don't block; mention them to the user and suggest a separate `ci:` / `chore(deps):` PR (see /ci-tools). Don't bump CI in an unrelated PR.
4. **Review**: run the `infra-reviewer` agent on the branch and fix its findings (commit, then re-run step 3). Code follows the `infra-go-style` skill.
5. **Push**: `git push -u origin HEAD` (`--force-with-lease` only after a rebase; never bare `--force`, never to master).
6. **Open as draft**: the title becomes the squash-merge commit, so it must be a conventional commit:
   ```bash
   gh pr create --draft --base master --title "fix(health): drop stale records on reload" --body "$(cat <<'BODY'
   ## Summary
   - <what changed and why>

   ## Validation
   - `.claude/scripts/pr-check.sh` passed on <short sha> (<affected|full>)
   - Not run locally: <Windows runtime / harvest / proxy / containers, as applicable>

   ## Risk
   - <platforms affected, config or behaviour changes, anything reviewers should focus on>

   🤖 Generated with [Claude Code](https://claude.com/claude-code)
   BODY
   )"
   ```
7. **Watch CI**: `gh pr checks --watch`. CI also runs what the gate cannot: Windows runtime tests, harvest tests, proxy tests, container and packaging builds, CodeQL, and security scans. Fix failures with new commits; re-run the gate before pushing.

Don't mark the PR ready or request review until CI is green. `gh pr ready` is gated the same way.
