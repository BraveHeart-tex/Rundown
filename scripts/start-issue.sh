#!/usr/bin/env bash
# Starts work on an issue (docs/tickets.md#selecting-work). Requires an open, unblocked,
# ready-for-agent leaf with no conflicting triage label and a passing leaf lint, writing
# nothing on refusal. Otherwise sets the issue's Status on the Rundown
# project to In Progress, adding it to the project if missing, and reads that back. Then
# prints JSON: the issue's number, title and URL, the review drift since triage, and the
# review baseline `base`. The full context comes from read-issue.sh.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}
project=5 owner=${GH_REPO%%/*} status='In Progress'

if [ $# -ne 1 ]; then
	echo 'Usage: scripts/start-issue.sh <issue number or URL>' >&2
	exit 2
fi

context=$("$(dirname "$0")/read-issue.sh" "$1")

refusal=$(jq -r '
	.issue as $issue |
	if $issue.state != "OPEN" then "#\($issue.number) is \($issue.state | ascii_downcase)."
	else [.blockedBy[]? | select(.state == "OPEN") | "#\(.number)"] as $open
		| if ($open | length) > 0 then "#\($issue.number) has open blockers: \($open | join(", "))."
		  elif ([.subIssues[]?] | length) > 0 then "#\($issue.number) is a parent with sub-issues."
		  else [$issue.labels[] | select(. == "needs-triage" or . == "needs-info"
			or . == "ready-for-human" or . == "wontfix")] as $conflicts
			| if ($conflicts | length) > 0 then
				"#\($issue.number) has conflicting triage labels: \($conflicts | join(", "))."
			  elif ([$issue.labels[]] | index("ready-for-agent")) == null then
				"#\($issue.number) needs ready-for-agent."
			  else empty end
		  end
	end' <<<"$context")

if [ -n "$refusal" ]; then
	echo "Not starting: $refusal" >&2
	exit 1
fi

number=$(jq -r .issue.number <<<"$context")
body=$(mktemp)
trap 'rm -f "$body"' EXIT
jq -r .issue.body <<<"$context" >"$body"
if ! "$(dirname "$0")/ticket-lint.sh" "$body"; then
	echo "Not starting: #$number leaf lint failed." >&2
	exit 1
fi

item=$(gh project item-add "$project" --owner "$owner" --url "$(jq -r .issue.url <<<"$context")" \
	--format json | jq -r .id)
read -r project_id project_title < <(gh project view "$project" --owner "$owner" \
	--format json | jq -r '"\(.id) \(.title)"') || true
read -r field option < <(gh project field-list "$project" --owner "$owner" --format json |
	jq -r --arg s "$status" '.fields[] | select(.name == "Status")
		| "\(.id) \(.options[] | select(.name == $s) | .id)"') || true
if [ -z "${option:-}" ]; then
	echo "Not starting: project $project has no Status option \"$status\"." >&2
	exit 1
fi
gh project item-edit --id "$item" --project-id "$project_id" \
	--field-id "$field" --single-select-option-id "$option" >/dev/null

gh issue view "$number" --json projectItems |
	jq -e --arg t "$project_title" --arg s "$status" \
		'any(.projectItems[]; .title == $t and .status.name == $s)' >/dev/null || {
	echo "Read-back failed for #$number: Status on $project_title is not $status." >&2
	exit 1
}

jq --arg base "$(git rev-parse HEAD)" '{
	issue: (.issue | {number, title, url}),
	review: (.review | .laterComments |= (if . then map({author, createdAt, url}) else . end)),
	base: $base
}' <<<"$context"
