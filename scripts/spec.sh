#!/usr/bin/env bash
# Reads the MVP spec (issue #1) one section at a time, so agents never load the whole body.
# With no argument it prints the headings. With <section> it prints the one section whose
# heading contains that text (case-insensitive), with its subsections. Several matches list
# the candidates and exit 1; none exits 1.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}

usage='Usage: scripts/spec.sh [<section heading text>]'
[ $# -le 1 ] || { echo "$usage" >&2; exit 2; }

body=$(gh issue view 1 --json body | jq -r .body)

# Headings outside fenced code blocks, as "<line>\t<level>\t<heading>".
headings=$(awk '/^(```|~~~)/ {fence = !fence; next}
	!fence && /^#+ / {match($0, /^#+/); print NR "\t" RLENGTH "\t" $0}' <<<"$body")

if [ $# -eq 0 ]; then
	cut -f3 <<<"$headings"
	exit 0
fi

matches=$(awk -F'\t' -v want="$1" 'index(tolower($3), tolower(want))' <<<"$headings")
count=$(grep -c . <<<"$matches" || true)
if [ "$count" -eq 0 ]; then
	echo "No spec section matches \"$1\". Run scripts/spec.sh for the headings." >&2
	exit 1
fi
if [ "$count" -gt 1 ]; then
	echo "\"$1\" matches $count spec sections; pass more of one heading:" >&2
	cut -f3 <<<"$matches" >&2
	exit 1
fi

start=$(cut -f1 <<<"$matches")
level=$(cut -f2 <<<"$matches")
end=$(awk -F'\t' -v s="$start" -v l="$level" '$1 > s && $2 <= l {print $1 - 1; exit}' <<<"$headings")
sed -n "${start},${end:-\$}p" <<<"$body"
