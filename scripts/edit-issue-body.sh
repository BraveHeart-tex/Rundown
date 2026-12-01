#!/usr/bin/env bash
# Replaces an issue body (docs/agents/issue-tracker.md#edit-a-body): lints the file with
# scripts/ticket-lint.sh (--parent for a parent body), writes it with gh, then reads the
# body back and compares it exactly, ignoring the one trailing newline gh adds.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}

usage='Usage: scripts/edit-issue-body.sh <n> <body-file> [--parent]'
[ $# -ge 2 ] && [ $# -le 3 ] || { echo "$usage" >&2; exit 2; }
n=$1
file=$2
lint=()
if [ $# -eq 3 ]; then
	[ "$3" = --parent ] || { echo "$usage" >&2; exit 2; }
	lint=(--parent)
fi
[[ $n =~ ^[0-9]+$ ]] && [ -f "$file" ] || { echo "$usage" >&2; exit 2; }

scripts=$(cd "$(dirname "$0")" && pwd)
"$scripts/ticket-lint.sh" ${lint[@]+"${lint[@]}"} "$file" >&2 || {
	echo "Not editing #$n: $file fails ticket-lint." >&2
	exit 1
}

gh issue edit "$n" --body-file "$file" >/dev/null || { echo "Could not edit #$n." >&2; exit 1; }
gh issue view "$n" --json body | jq -e --rawfile want "$file" \
	'.body | rtrimstr("\n") == ($want | rtrimstr("\n"))' >/dev/null || {
	echo "#$n body differs from $file after the edit." >&2
	exit 1
}
echo "#$n body updated"
