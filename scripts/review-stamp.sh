#!/usr/bin/env bash
# Shared writer helpers. Values describe the approved review, never the write time.
validate_review() {
	[[ $1 =~ ^[0-9a-f]{40}$ ]] && jq -en --arg t "$2" \
		'$t | fromdateiso8601 | strftime("%Y-%m-%dT%H:%M:%SZ") == $t' >/dev/null 2>&1
}

stamp_body() {
	# Drop only our old single-line stamp when replacing a previously stamped body.
	sed '/^<!-- rundown:review .* -->$/d' "$1" | sed -e '${/^$/d;}'
	printf '\n<!-- rundown:review %s -->\n' "$(jq -cn --arg s "$2" --arg t "$3" '{reviewedSHA:$s,reviewStartedAt:$t}')"
}

# Remove readiness before changing an approved body or dependencies, and verify it.
stage_issue() {
	local n=$1 l view
	view=$(gh issue view "$n" --json labels) || return 1
	for l in ready-for-agent ready-for-human; do
		if jq -e --arg l "$l" 'any(.labels[]?; .name == $l)' <<<"$view" >/dev/null; then
			gh issue edit "$n" --remove-label "$l" >/dev/null || return 1
		fi
	done
	gh issue view "$n" --json labels | jq -e \
		'all(.labels[]?; .name != "ready-for-agent" and .name != "ready-for-human")' >/dev/null
}
