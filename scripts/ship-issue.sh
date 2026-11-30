#!/usr/bin/env bash
# Ships the checked-out commit straight to main (docs/tickets.md#shipping). Refuses a dirty
# tree, nothing to ship, or a commit that does not descend from origin/main. Runs
# `make check` on the commit, then pushes it with a lease pinned to the fetched
# origin/main, so a concurrent push makes this one fail instead of being overwritten.
set -euo pipefail

refuse() {
	echo "Not shipping: $1" >&2
	exit 1
}

[ $# -eq 0 ] || { echo 'Usage: scripts/ship-issue.sh' >&2; exit 2; }
[ -z "$(git status --porcelain)" ] || refuse 'commit or stash every change first.'

git fetch -q origin '+refs/heads/main:refs/remotes/origin/main'
base=$(git rev-parse refs/remotes/origin/main)
commit=$(git rev-parse HEAD)

[ "$base" != "$commit" ] || refuse 'HEAD is already origin/main.'
git merge-base --is-ancestor "$base" "$commit" ||
	refuse 'rebase onto origin/main (git rebase origin/main) and run this again.'

make check
git push --force-with-lease="refs/heads/main:$base" origin "$commit:refs/heads/main"
echo "Shipped $(git rev-parse --short "$commit") to main."
