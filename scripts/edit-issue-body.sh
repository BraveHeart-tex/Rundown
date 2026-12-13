#!/usr/bin/env bash
# Replaces an issue body (docs/agents/issue-tracker.md#edit-a-body): lints the file with
# scripts/ticket-lint.sh (--parent for a parent body), writes it with gh, then reads the
# body back and compares it exactly, ignoring the one trailing newline gh adds.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}

usage='Usage: scripts/edit-issue-body.sh <n> <body-file> [--parent] --reviewed-sha <full-sha> --review-start <UTC-time>'
[ $# -ge 2 ] || { echo "$usage" >&2; exit 2; }
n=$1 file=$2
shift 2
lint=() reviewed= review_start=
while [ $# -gt 0 ]; do
	case $1 in
	--parent) lint=(--parent); shift ;;
	--reviewed-sha|--review-start)
		[ $# -ge 2 ] || { echo "$usage" >&2; exit 2; }
		if [ "$1" = --reviewed-sha ]; then reviewed=$2; else review_start=$2; fi
		shift 2 ;;
	*) echo "$usage" >&2; exit 2 ;;
	esac
done
scripts=$(cd "$(dirname "$0")" && pwd)
source "$scripts/review-stamp.sh"
[[ $n =~ ^[0-9]+$ ]] && [ -f "$file" ] && validate_review "$reviewed" "$review_start" || {
	echo "$usage" >&2; exit 2;
}
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
stamp_body "$file" "$reviewed" "$review_start" >"$tmp"
file=$tmp
"$scripts/ticket-lint.sh" ${lint[@]+"${lint[@]}"} "$file" >&2 || {
	echo "Not editing #$n: $file fails ticket-lint." >&2
	exit 1
}

ready=$(gh issue view "$n" --json labels | jq -r '.labels[]? | .name | select(. == "ready-for-agent" or . == "ready-for-human")')
stage_issue "$n" || { echo "Could not stage #$n." >&2; exit 1; }
gh issue edit "$n" --body-file "$file" >/dev/null || { echo "Could not edit #$n." >&2; exit 1; }
gh issue view "$n" --json body | jq -e --rawfile want "$file" \
	'.body | rtrimstr("\n") == ($want | rtrimstr("\n"))' >/dev/null || {
	echo "#$n body differs from $file after the edit." >&2
	exit 1
}
for l in $ready; do
	gh issue edit "$n" --add-label "$l" >/dev/null
	gh issue view "$n" --json labels | jq -e --arg l "$l" 'any(.labels[]; .name == $l)' >/dev/null
done
echo "#$n body updated"
