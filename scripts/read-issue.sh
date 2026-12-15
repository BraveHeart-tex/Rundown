#!/usr/bin/env bash
# Read-only context shared by triage and implementation. No project/issue writes.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}
[ $# -eq 1 ] || { echo 'Usage: scripts/read-issue.sh <issue number or URL>' >&2; exit 2; }

issue=$(gh issue view "$1" \
	--json number,title,url,state,body,labels,comments,parent,subIssues,blockedBy,blocking)
# A stamp is advisory. Legacy/malformed stamps and inaccessible history stay readable.
source "$(dirname "$0")/review-stamp.sh"
stamp=$(jq -r '.body' <<<"$issue" | sed -n 's/^<!-- rundown:review \(.*\) -->$/\1/p' |
	jq -sc 'if length == 1 and (.[0] | type) == "object" then .[0] else {} end' 2>/dev/null) || stamp='{}'
reviewed=$(jq -r '.reviewedSHA // empty' <<<"$stamp")
review_start=$(jq -r '.reviewStartedAt // empty' <<<"$stamp")
comparison=unknown reason=unstamped current= changed='[]'
later=null
# Pin one fetched main for both advisory review and recovery hints.
fetched_main=
if git fetch --quiet origin main 2>/dev/null; then
	fetched_main=$(git rev-parse --verify 'FETCH_HEAD^{commit}' 2>/dev/null) || fetched_main=
fi
if validate_review "$reviewed" "$review_start"; then
	# Include the instant review began: timestamp resolution can hide concurrent events.
	later=$(jq -c --arg t "$review_start" '[.comments[]? | select(.createdAt >= $t) |
		{author: .author.login, createdAt, url, body}]' <<<"$issue")
	reason=unavailable-or-diverged-history
	if [ -n "$fetched_main" ]; then
		current=$fetched_main
		if [ -n "$current" ] && git cat-file -e "$reviewed^{commit}" 2>/dev/null &&
			git merge-base --is-ancestor "$reviewed" "$current" 2>/dev/null; then
			# Intersect citation tokens with tracked names in either tree. --no-renames
			# exposes both sides of a rename, including a now-deleted cited old name.
			if paths=$(git diff --no-renames --name-only "$reviewed" "$current" -- 2>/dev/null); then
				changed=$(jq -cn --arg paths "$paths" --arg body "$(jq -r .body <<<"$issue")" '
					[$body | scan("[-A-Za-z0-9_.]+(?:/[-A-Za-z0-9_.]+)*")] as $cited |
					[$paths | split("\n")[] | select(length > 0) | select(. as $p | any($cited[]; . == $p or . == ("./" + $p) or endswith("/" + $p)))] | unique')
				comparison=clean reason=
				[ "$changed" = '[]' ] || comparison=changed
			fi
		fi
	fi
fi
review=$(jq -cn --arg s "$reviewed" --arg t "$review_start" --arg c "$current" \
	--arg status "$comparison" --arg reason "$reason" --argjson paths "$changed" --argjson later "$later" '
	{reviewedSHA: (if $s == "" then null else $s end),
	 reviewStartedAt: (if $t == "" then null else $t end),
	 currentMainSHA: (if $c == "" then null else $c end), comparison:$status,
	 reason: (if $reason == "" then null else $reason end), changedCitedPaths:$paths, laterComments:$later}')

# Remote issue-scoped subjects are recovery clues, never completion evidence.
remote_status=unavailable remote_commits='[]'
if [ -n "$fetched_main" ]; then
	if remote_log=$(git log "$fetched_main" --format='%H%x09%s' 2>/dev/null); then
		remote_status=available
		remote_commits=$(jq -cn --arg log "$remote_log" --arg n "$(jq -r .number <<<"$issue")" '
			[$log | split("\n")[] | select(length > 0) |
			 capture("^(?<sha>[0-9a-f]+)\t(?<subject>.*)$") |
			 select(.subject | test("^(feat|fix|docs|test|refactor|build|chore)\\(#" + $n + "\\): .+"))]')
	fi
fi
remote=$(jq -cn --arg status "$remote_status" --argjson commits "$remote_commits" \
	'{status:$status, commits:$commits}')

blockers='[]'
while IFS= read -r blocker; do
	if [ "$(jq -r .state <<<"$blocker")" = CLOSED ]; then
		history=$(gh issue view "$(jq -r .number <<<"$blocker")" --json url,comments)
		blocker=$(jq --argjson history "$history" '
			# Explicit marker for new evidence; recognize the existing closing formats.
			def evidence: (.body | contains("<!-- rundown:evidence -->")) or
				(.body | test("^Shipped in [0-9a-f]{7,40}\\b")) or
				((.body | test("^Implemented in ")) and
				 (.body | test("Acceptance evidence")) and
				 (.body | test("/commit/[0-9a-f]{7,40}")));
			. + {historyUrl: $history.url,
				evidenceUrl: ([$history.comments[] | select(evidence) | .url | select(type == "string" and length > 0)] | last)}
			# The whole history is worth printing only when nothing in it is identified.
			| if .evidenceUrl == null then . + {comments: [$history.comments[] |
				{author: .author.login, createdAt, url, body}]} else . end
		' <<<"$blocker")
	fi
	blockers=$(jq --argjson blocker "$blocker" '. + [$blocker]' <<<"$blockers")
done < <(jq -c '.blockedBy.nodes[]?' <<<"$issue")

jq --argjson remote "$remote" --argjson review "$review" --argjson blockers "$blockers" '
	def rel: {number, state};
	{
		review: $review,
		remoteCommits: $remote,
		issue: {number, title, url, state, body,
			labels: [.labels[].name],
			comments: [.comments[] | {author: .author.login, createdAt, url, body}]},
		parent: (if .parent then .parent | rel else null end),
		subIssues: [.subIssues.nodes[]? | rel],
		blockedBy: $blockers,
		openDependents: [.blocking.nodes[]? | select(.state == "OPEN") | {number, title, state, url}]
	}' <<<"$issue"
