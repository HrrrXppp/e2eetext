#!/usr/bin/env bash
# Containerizes the "main cycle thread" role CLAUDE.md defines: fetch the
# repo, run `claude -p` against the ticket-processing prompt, sleep, repeat.
#
# Any arguments passed to `docker run <image> ...` are exec'd directly
# instead of starting the loop, so ad hoc commands work for smoke-testing
# the image without needing any of the runtime env vars below (e.g.
# `docker run --rm <image> claude --version`). The loop below only runs
# when the container is started with no command, which is how
# docker-compose.yml runs it.
#
# `docker run <image> interactive` is the one exception: it runs the same
# setup the loop uses (env var checks, git config, clone/fetch,
# workspace-trust seeding) and then execs an interactive `claude` session
# in place of the unattended `claude -p` loop, so a human can drive the
# ticket-processing prompt -- or anything else -- by hand in the same
# environment the automated cycles run in. Needs a tty/stdin attached
# (`docker run -it` or `docker compose run`, both of which allocate one by
# default).
set -euo pipefail

if [ "$#" -gt 0 ] && [ "$1" != "interactive" ]; then
	exec "$@"
fi

: "${GITHUB_TOKEN:?GITHUB_TOKEN is required}"
: "${CLAUDE_CODE_OAUTH_TOKEN:?CLAUDE_CODE_OAUTH_TOKEN (or ANTHROPIC_API_KEY) is required}"
: "${GIT_AUTHOR_EMAIL:?GIT_AUTHOR_EMAIL is required}"
: "${REPO_URL:=https://github.com/HrrrXppp/e2eetext.git}"
: "${CYCLE_INTERVAL_SECONDS:=300}"
# dontAsk relies on the committed .claude/settings.json allowlist rather than
# a blanket bypass, so the container never has to guess about a command that
# isn't in that list. `bypassPermissions`/`--dangerously-skip-permissions` is
# an explicit opt-in escape hatch (CLAUDE_PERMISSION_MODE=bypassPermissions)
# for when the allowlist proves too narrow for a new ticket shape -- it is
# never the default.
: "${CLAUDE_PERMISSION_MODE:=dontAsk}"

git config --global user.name "${GIT_AUTHOR_NAME:-Claude (automated)}"
git config --global user.email "$GIT_AUTHOR_EMAIL"
git config --global credential.helper '!f() { echo "username=x-access-token"; echo "password=$GITHUB_TOKEN"; }; f'

[ -d /workspace/e2eetext/.git ] || git clone "$REPO_URL" /workspace/e2eetext
cd /workspace/e2eetext

# Claude Code gates a project's committed permissions.allow entries behind a
# one-time interactive "trust this workspace" dialog, recorded per-path in
# ~/.claude.json. `claude -p ... --permission-mode dontAsk` runs fully
# non-interactively, so that dialog is never shown -- pre-accept it here for
# this exact clone path so the allowlist in .claude/settings.json actually
# takes effect. Runs once per container start; cheap and idempotent, and
# independent of the claude-runner-state volume so it doesn't matter whether
# ~/.claude.json already exists or what else it holds.
node -e '
	const fs = require("fs");
	const path = process.env.HOME + "/.claude.json";
	const config = fs.existsSync(path) ? JSON.parse(fs.readFileSync(path, "utf8")) : {};
	config.projects ||= {};
	config.projects["/workspace/e2eetext"] ||= {};
	config.projects["/workspace/e2eetext"].hasTrustDialogAccepted = true;
	fs.writeFileSync(path, JSON.stringify(config, null, 2));
'

if [ "$#" -gt 0 ]; then
	# Only "interactive" reaches here (the passthrough exec above handles
	# every other case) -- consume it and hand off to an interactive claude
	# session instead of the loop below.
	shift
	exec claude "$@"
fi

# /workspace is a disposable mirror of origin/main, not a place for durable
# work -- dispatched agents do their real editing in isolated git worktrees
# per CLAUDE.md, so this checkout should always be clean between cycles. If
# it ever isn't (a killed cycle, a stray write outside a worktree), discard
# the drift rather than crash-looping forever on a checkout conflict.
sync_repo() {
	if ! git diff --quiet || ! git diff --cached --quiet || [ -n "$(git clean -nd)" ]; then
		echo "[$(date -Is)] warning: discarding unexpected local changes in /workspace/e2eetext" >&2
		git status --porcelain >&2
	fi
	git reset --hard HEAD
	git clean -fd
	git fetch origin --prune
	git checkout main
	git reset --hard origin/main
}

# Each dispatched per-ticket agent gets its own worktree under
# .claude/worktrees/ (the worktree.bgIsolation setting in .claude/settings.json)
# and nothing ever removes it afterwards -- `git clean` refuses to descend
# into a nested worktree ("Skipping repository ..."), so they accumulate
# forever. Once a ticket's branch is gone from origin (merged and
# auto-deleted, or closed and deleted by hand), its worktree has nothing
# left to do; remove it. `sync_repo`'s `--prune` fetch above keeps the
# local origin/* tracking refs this check relies on up to date.
prune_stale_worktrees() {
	local wt_path branch
	while IFS= read -r wt_path; do
		[ -n "$wt_path" ] || continue
		case "$wt_path" in
			*/.claude/worktrees/*) ;;
			*) continue ;; # never touch the main checkout itself
		esac
		branch=$(git -C "$wt_path" symbolic-ref --quiet --short HEAD || true)
		if [ -z "$branch" ]; then
			continue # detached HEAD, e.g. a worktree still being set up -- leave it
		fi
		if git show-ref --quiet --verify "refs/remotes/origin/$branch"; then
			continue # branch still open on origin
		fi
		# Only prune when nothing can be lost: the branch must have been pushed
		# (its upstream is now [gone], or its tip is already contained in
		# origin/main) -- a never-pushed branch also lacks an origin ref, but
		# its local commits exist nowhere else -- and the worktree must be clean.
		if [ "$(git for-each-ref --format='%(upstream:track)' "refs/heads/$branch")" != "[gone]" ] \
			&& ! git merge-base --is-ancestor "refs/heads/$branch" origin/main; then
			continue
		fi
		if [ -n "$(git -C "$wt_path" status --porcelain)" ]; then
			continue
		fi
		echo "[$(date -Is)] removing worktree for closed ticket branch $branch: $wt_path" >&2
		git worktree remove "$wt_path" || continue
		git branch -D "$branch" 2>/dev/null || true
	done < <(git worktree list --porcelain | awk '/^worktree /{print $2}')
	git worktree prune
}

sync_repo
prune_stale_worktrees

while true; do
	echo "[$(date -Is)] starting cycle"
	sync_repo
	prune_stale_worktrees
	claude -p "Run the GitHub issue/PR ticket-processing cycle described in CLAUDE.md." \
		--permission-mode "$CLAUDE_PERMISSION_MODE" \
		--output-format text \
		|| echo "[$(date -Is)] cycle failed, will retry next interval" >&2
	echo "[$(date -Is)] cycle done, sleeping ${CYCLE_INTERVAL_SECONDS}s"
	sleep "$CYCLE_INTERVAL_SECONDS"
done
