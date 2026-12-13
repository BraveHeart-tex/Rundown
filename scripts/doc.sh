#!/usr/bin/env bash
# Reads a Markdown doc one section at a time, so agents never load the whole file.
# With only <file> it prints the headings. With <section> it prints the one section whose
# heading contains that text (case-insensitive), with its subsections. Headings inside
# code fences are ignored. Several matches list the candidates and exit 1; none exits 1.
set -euo pipefail

usage='Usage: scripts/doc.sh <file> [<section heading text>]'
[ $# -ge 1 ] && [ $# -le 2 ] || { echo "$usage" >&2; exit 2; }

doc=$1
[ -f "$doc" ] || { echo "No such doc: $doc" >&2; exit 2; }
body=$(<"$doc")

# Headings outside fenced code blocks, as "<line>\t<level>\t<heading>".
headings=$(awk '/^(```|~~~)/ {fence = !fence; next}
	!fence && /^#+ / {match($0, /^#+/); print NR "\t" RLENGTH "\t" $0}' <<<"$body")

if [ $# -eq 1 ]; then
	cut -f3 <<<"$headings"
	exit 0
fi

matches=$(awk -F'\t' -v want="$2" 'index(tolower($3), tolower(want))' <<<"$headings")
count=$(grep -c . <<<"$matches" || true)
if [ "$count" -eq 0 ]; then
	echo "No section of $doc matches \"$2\". Run scripts/doc.sh $doc for the headings." >&2
	exit 1
fi
if [ "$count" -gt 1 ]; then
	echo "\"$2\" matches $count sections of $doc; pass more of one heading:" >&2
	cut -f3 <<<"$matches" >&2
	exit 1
fi

start=$(cut -f1 <<<"$matches")
level=$(cut -f2 <<<"$matches")
end=$(awk -F'\t' -v s="$start" -v l="$level" '$1 > s && $2 <= l {print $1 - 1; exit}' <<<"$headings")
sed -n "${start},${end:-\$}p" <<<"$body"
