#!/usr/bin/env bash
# Closes an issue (docs/tickets.md#closing), the counterpart to start-issue.sh. Refuses,
# writing nothing: a closed issue, a body without acceptance-criteria boxes, or an evidence
# file citing no commit on origin/main. Then ticks every box under "## Acceptance criteria",
# posts the evidence comment and closes the issue as completed, reading each write back.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}

usage='Usage: scripts/finish-issue.sh <issue number or URL> --evidence <file>'
[ $# -eq 3 ] && [ "$2" = --evidence ] || { echo "$usage" >&2; exit 2; }
ref=$1 evidence=$3

refuse() {
	echo "Not finishing: $1" >&2
	exit 1
}

# Prints the Acceptance criteria section's box lines.
criteria() {
	awk '/^## /{inside = ($0 ~ /^## Acceptance criteria[[:space:]]*$/)}
		inside && /^[[:space:]]*- \[[ xX]\]/' 
}

[ -f "$evidence" ] || refuse "no evidence file at $evidence."

issue=$(gh issue view "$ref" --json number,state,body)
number=$(jq -r .number <<<"$issue")
[ "$(jq -r .state <<<"$issue")" = OPEN ] || refuse "#$number is not open."

body=$(jq -r .body <<<"$issue")
[ -n "$(criteria <<<"$body")" ] || refuse "#$number has no acceptance-criteria boxes."

git fetch -q origin '+refs/heads/main:refs/remotes/origin/main'
cited=
for sha in $(grep -oE '\b[0-9a-f]{7,40}\b' "$evidence" | sort -u); do
	if git cat-file -e "$sha^{commit}" 2>/dev/null &&
		git merge-base --is-ancestor "$sha" refs/remotes/origin/main; then
		cited=$sha
		break
	fi
done
[ -n "$cited" ] || refuse "$evidence cites no commit on origin/main."

ticked=$(mktemp)
trap 'rm -f "$ticked"' EXIT
awk '/^## /{inside = ($0 ~ /^## Acceptance criteria[[:space:]]*$/)}
	inside && /^[[:space:]]*- \[ \]/ {sub(/- \[ \]/, "- [x]")}
	{print}' <<<"$body" >"$ticked"

if ! cmp -s "$ticked" <(printf '%s\n' "$body"); then
	gh issue edit "$number" --body-file "$ticked" >/dev/null
fi
gh issue comment "$number" --body-file "$evidence" >/dev/null
gh issue close "$number" --reason completed >/dev/null

after=$(gh issue view "$number" --json state,body,comments)
problems=()
criteria <<<"$(jq -r .body <<<"$after")" | grep -q -- '- \[ \]' &&
	problems+=('unticked acceptance-criteria boxes remain')
[ "$(jq -r .state <<<"$after")" = CLOSED ] || problems+=('the issue is not closed')
jq -e --rawfile e "$evidence" \
	'any(.comments[]; (.body | rtrimstr("\n")) == ($e | rtrimstr("\n")))' \
	<<<"$after" >/dev/null || problems+=('the evidence comment is missing')

if [ ${#problems[@]} -gt 0 ]; then
	printf 'Read-back failed for #%s:\n' "$number" >&2
	printf -- '- %s\n' "${problems[@]}" >&2
	exit 1
fi
echo "Closed #$number with evidence citing $cited."
