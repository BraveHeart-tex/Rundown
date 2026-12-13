#!/usr/bin/env bash
# Ships clean linear issue work to main (docs/tickets.md#shipping). Rebases when
# main advances, checks the pinned commit, and retries one genuine stale lease.
set -euo pipefail

refuse() {
	echo "Not shipping: $1" >&2
	exit 1
}

[ $# -eq 0 ] || { echo 'Usage: scripts/ship-issue.sh' >&2; exit 2; }
[ -z "$(git status --porcelain)" ] || refuse 'commit or stash every change first.'

for operation in rebase-merge rebase-apply MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD; do
	[ ! -e "$(git rev-parse --git-path "$operation")" ] || refuse 'finish the active git operation first.'
done

git fetch -q origin '+refs/heads/main:refs/remotes/origin/main'
base=$(git rev-parse refs/remotes/origin/main)

prepare_commit() {
	commit=$(git rev-parse HEAD)
	[ "$base" != "$commit" ] || refuse 'HEAD is already origin/main.'
	git merge-base --is-ancestor "$commit" "$base" &&
		refuse 'issue work is already integrated in origin/main.'
	fork=$(git merge-base --all "$base" "$commit") || refuse 'unrelated history.'
	[ "$(printf '%s\n' "$fork" | wc -l | tr -d ' ')" = 1 ] || refuse 'ambiguous merge base.'
	[ -z "$(git rev-list --merges "$fork..$commit")" ] || refuse 'issue history must be linear.'
	patches=$(git cherry "$base" "$commit" "$fork")
	if grep -q '^-' <<<"$patches"; then
		refuse 'issue work is already integrated in origin/main (equivalent patch).'
	fi
	if [ "$fork" != "$base" ]; then
		git symbolic-ref -q HEAD >/dev/null || refuse 'rebase requires a branch.'
		if ! git -c rebase.autoStash=false -c rebase.updateRefs=false -c rebase.autoSquash=false \
			rebase --no-rebase-merges --reapply-cherry-picks --empty=stop --onto "$base" "$fork"; then
			echo 'Rebase failed; conflicting paths:' >&2
			git diff --name-only --diff-filter=U >&2
			git rebase --abort || refuse 'could not abort rebase; inspect the repository.'
			refuse 'rebase failed; original branch state restored.'
		fi
		commit=$(git rev-parse HEAD)
	fi
}

push_log=$(mktemp)
trap 'rm -f "$push_log"' EXIT
for attempt in 1 2; do
	prepare_commit
	make check
	[ "$(git rev-parse HEAD)" = "$commit" ] || refuse 'HEAD changed during make check.'
	[ -z "$(git status --porcelain)" ] || refuse 'make check left changes in the tree.'
	if LC_ALL=C git push --porcelain --force-with-lease="refs/heads/main:$base" \
		origin "$commit:refs/heads/main" >"$push_log" 2>&1; then
		cat "$push_log"
		echo "Shipped $(git rev-parse --short "$commit") to main."
		exit 0
	else
		push_status=$?
		cat "$push_log" >&2
	fi
	# Hook/auth/transport failures are not evidence of a lease race.
	if [ "$attempt" -eq 2 ] || ! grep -qF '[rejected] (stale info)' "$push_log"; then
		exit "$push_status"
	fi
	previous_base=$base
	git fetch -q origin '+refs/heads/main:refs/remotes/origin/main'
	base=$(git rev-parse refs/remotes/origin/main)
	[ "$base" != "$previous_base" ] || refuse 'rejected lease, but main did not advance.'
	git merge-base --is-ancestor "$previous_base" "$base" || refuse 'main was rewritten, not advanced.'
	echo 'Main advanced; rebasing and rerunning make check once.' >&2
done
