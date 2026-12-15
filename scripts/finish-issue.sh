#!/usr/bin/env bash
# Retryable closing with identical evidence; verifies completed closes without writes.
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

issue=$(gh issue view "$ref" --json number,state,stateReason,body,comments)
number=$(jq -r .number <<<"$issue")

body=$(jq -r .body <<<"$issue")
[ -n "$(criteria <<<"$body")" ] || refuse "#$number has no acceptance-criteria boxes."

git fetch -q origin '+refs/heads/main:refs/remotes/origin/main'
# Only a commit scoped to this issue shows it shipped; evidence also cites baselines.
cited=
for sha in $(grep -oE '\b[0-9a-f]{7,40}\b' "$evidence" | sort -u); do
	if git cat-file -e "$sha^{commit}" 2>/dev/null &&
		git merge-base --is-ancestor "$sha" refs/remotes/origin/main &&
		git log -1 --format=%s "$sha" |
		grep -qE "^(feat|fix|docs|test|refactor|build|chore)\\(#$number\\): "; then
		cited=${cited:+$cited, }$sha
	fi
done
[ -n "$cited" ] || refuse "$evidence cites no commit on origin/main scoped (#$number)."

# The same evidence survives a previous criteria edit or an ambiguous comment response.
has_evidence() {
	jq -e --rawfile e "$evidence" \
		'any(.comments[]; (.body | rtrimstr("\n")) == ($e | rtrimstr("\n")))' \
		<<<"$1" >/dev/null
}

verify_closed() {
	local snapshot=$1
	[ "$(jq -r .state <<<"$snapshot")" = CLOSED ] &&
		[ "$(jq -r .stateReason <<<"$snapshot")" = COMPLETED ] &&
		[ -n "$(criteria <<<"$(jq -r .body <<<"$snapshot")")" ] &&
		! criteria <<<"$(jq -r .body <<<"$snapshot")" | grep -q -- '- \[ \]' &&
		has_evidence "$snapshot"
}

if [ "$(jq -r .state <<<"$issue")" = CLOSED ]; then
	verify_closed "$issue" || refuse "#$number prior closure is unverified (completed reason, ticked criteria and matching evidence required)."
	echo "Verified #$number already closed with evidence citing $cited."
	exit 0
fi
[ "$(jq -r .state <<<"$issue")" = OPEN ] || refuse "#$number is not open."

ticked=$(mktemp)
trap 'rm -f "$ticked"' EXIT
awk '/^## /{inside = ($0 ~ /^## Acceptance criteria[[:space:]]*$/)}
	inside && /^[[:space:]]*- \[ \]/ {sub(/- \[ \]/, "- [x]")}
	{print}' <<<"$body" >"$ticked"

if ! cmp -s "$ticked" <(printf '%s\n' "$body"); then
	gh issue edit "$number" --body-file "$ticked" >/dev/null
	issue=$(gh issue view "$number" --json state,stateReason,body,comments)
	[ "$(jq -r .body <<<"$issue")" = "$(cat "$ticked")" ] ||
		refuse "#$number criteria write did not read back."
fi
if ! has_evidence "$issue"; then
	gh issue comment "$number" --body-file "$evidence" >/dev/null
	issue=$(gh issue view "$number" --json state,stateReason,body,comments)
	has_evidence "$issue" || refuse "#$number evidence comment did not read back."
fi
gh issue close "$number" --reason completed >/dev/null

after=$(gh issue view "$number" --json state,stateReason,body,comments)
verify_closed "$after" || refuse "#$number closing read-back failed (completed reason, ticked criteria and matching evidence required)."
echo "Closed #$number with evidence citing $cited."
