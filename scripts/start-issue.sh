#!/usr/bin/env bash
# Starts work on an issue (docs/tickets.md#selecting-work). Requires an open, unblocked,
# ready-for-agent leaf with no conflicting triage label and a passing leaf lint, writing
# nothing on refusal. Otherwise sets the issue's Status on the Rundown
# project to In Progress, adding it to the project if missing, and reads that back. Then
# prints JSON: the issue with its body, labels and comments, its parent, sub-issues and
# blockers, and the review baseline `base`.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}
project=5 owner=${GH_REPO%%/*} status='In Progress'

if [ $# -ne 1 ]; then
	echo 'Usage: scripts/start-issue.sh <issue number or URL>' >&2
	exit 2
fi

issue=$(gh issue view "$1" \
	--json number,title,url,body,state,labels,comments,parent,subIssues,blockedBy)

refusal=$(jq -r '
	if .state != "OPEN" then "#\(.number) is \(.state | ascii_downcase)."
	else [.blockedBy.nodes[]? | select(.state == "OPEN") | "#\(.number)"] as $open
		| if ($open | length) > 0 then "#\(.number) has open blockers: \($open | join(", "))."
		  elif ([.subIssues.nodes[]?] | length) > 0 then "#\(.number) is a parent with sub-issues."
		  else [.labels[].name | select(. == "needs-triage" or . == "needs-info"
			or . == "ready-for-human" or . == "wontfix")] as $conflicts
			| if ($conflicts | length) > 0 then
				"#\(.number) has conflicting triage labels: \($conflicts | join(", "))."
			  elif ([.labels[].name] | index("ready-for-agent")) == null then
				"#\(.number) needs ready-for-agent."
			  else empty end
		  end
	end' <<<"$issue")

if [ -n "$refusal" ]; then
	echo "Not starting: $refusal" >&2
	exit 1
fi

number=$(jq -r .number <<<"$issue")
body=$(mktemp)
trap 'rm -f "$body"' EXIT
jq -r .body <<<"$issue" >"$body"
if ! "$(dirname "$0")/ticket-lint.sh" "$body"; then
	echo "Not starting: #$number leaf lint failed." >&2
	exit 1
fi

item=$(gh project item-add "$project" --owner "$owner" --url "$(jq -r .url <<<"$issue")" \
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

jq --arg base "$(git rev-parse HEAD)" '
	def rel: {number, state};
	{
		issue: {
			number, title, url, body,
			labels: [.labels[].name],
			comments: [.comments[] | {author: .author.login, createdAt, body}]
		},
		parent: (if .parent then .parent | rel else null end),
		subIssues: [.subIssues.nodes[]? | rel],
		blockedBy: [.blockedBy.nodes[]? | rel],
		base: $base
	}' <<<"$issue"
