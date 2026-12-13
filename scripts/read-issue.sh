#!/usr/bin/env bash
# Read-only context shared by triage and implementation. No project/issue writes.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}
[ $# -eq 1 ] || { echo 'Usage: scripts/issue-context.sh <issue number or URL>' >&2; exit 2; }

issue=$(gh issue view "$1" \
	--json number,title,url,state,body,labels,comments,parent,subIssues,blockedBy,blocking)
blockers='[]'
while IFS= read -r blocker; do
	if [ "$(jq -r .state <<<"$blocker")" = CLOSED ]; then
		history=$(gh issue view "$(jq -r .number <<<"$blocker")" --json url,comments)
		blocker=$(jq --argjson history "$history" '
			# Explicit marker for new evidence; recognize the existing closing format.
			def evidence: (.body | contains("<!-- rundown:evidence -->")) or
				((.body | test("^Implemented in ")) and
				 (.body | test("Acceptance evidence")) and
				 (.body | test("/commit/[0-9a-f]{7,40}")));
			. + {historyUrl: $history.url, comments: $history.comments,
				evidenceUrl: ([$history.comments[] | select(evidence) | .url | select(type == "string" and length > 0)] | last)}
		' <<<"$blocker")
	fi
	blockers=$(jq --argjson blocker "$blocker" '. + [$blocker]' <<<"$blockers")
done < <(jq -c '.blockedBy.nodes[]?' <<<"$issue")

jq --argjson blockers "$blockers" '
	def rel: {number, state};
	{
		issue: {number, title, url, state, body,
			labels: [.labels[].name],
			comments: [.comments[] | {author: .author.login, createdAt, url, body}]},
		parent: (if .parent then .parent | rel else null end),
		subIssues: [.subIssues.nodes[]? | rel],
		blockedBy: $blockers,
		openDependents: [.blocking.nodes[]? | select(.state == "OPEN") | {number, title, state, url}]
	}' <<<"$issue"
