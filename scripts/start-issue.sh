#!/usr/bin/env bash
# Starts work on an issue (docs/tickets.md#selecting-work). Refuses a closed issue or one
# with an open blocker, writing nothing. Otherwise prints JSON: the issue with its body,
# labels and comments, its parent, sub-issues and blockers, and the review baseline `base`.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}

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
		  else empty end
	end' <<<"$issue")

if [ -n "$refusal" ]; then
	echo "Not starting: $refusal" >&2
	exit 1
fi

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
