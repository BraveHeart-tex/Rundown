#!/usr/bin/env bash
# Behavioral tests for scripts/publish-tickets.sh against a fake gh that stores issues as
# files. Run through `make check`.
set -uo pipefail

scripts=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0
unset $(git rev-parse --local-env-vars)
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
git init -q -b main "$tmp/repo"
cd "$tmp/repo" || exit 1
git commit -q --allow-empty -m 'chore: reviewed'
reviewed=$(git rev-parse HEAD)
git commit -q --allow-empty -m 'chore: main advanced'
git update-ref refs/remotes/origin/main HEAD
review_start=2026-12-13T00:00:00Z

mkdir "$tmp/bin"
ln -s "$scripts/test/fake-gh-issues" "$tmp/bin/gh"
unset GH_REPO
export PATH="$tmp/bin:$PATH" FAKE_GH_DIR="$tmp/gh"

fail() {
	echo "FAIL: $1" >&2
	failures=$((failures + 1))
}

run() {
	if [ $# -eq 1 ] && [ -f "$1" ]; then
		jq --arg s "$reviewed" --arg t "$review_start" '. + {reviewedSHA:$s,reviewStartedAt:$t}' "$1" >"$tmp/manifest"
		mv "$tmp/manifest" "$1"
	fi
	"$scripts/publish-tickets.sh" "$@" >"$tmp/out" 2>"$tmp/err"
	code=$?
}

expect_code() {
	[ "$code" -eq "$1" ] || fail "$2: exit $code, want $1 ($(cat "$tmp/err"))"
}

expect_err() {
	grep -qF -- "$1" "$tmp/err" || fail "$2: stderr lacks '$1': $(cat "$tmp/err")"
}

# pinned <name>: every gh call so far targeted BraveHeart-tex/Rundown.
pinned() {
	! grep -vxF BraveHeart-tex/Rundown "$FAKE_GH_DIR/repo.log" >/dev/null || fail "$1: gh call not pinned to the repo"
}

no_writes() {
	! grep -qE '^issue (create|edit)' "$FAKE_GH_DIR/calls.log" 2>/dev/null || fail "$1: wrote to GitHub"
}

# creates prints how many issues the fake created; numbering starts after 3.
creates() {
	echo $(($(cat "$FAKE_GH_DIR/last") - 3))
}

# issue_json <n> <jq filter>: asserts the filter holds for fake issue <n>.
expect_issue() {
	jq -e "$2" "$FAKE_GH_DIR/issues/$1.json" >/dev/null || fail "$3: $(cat "$FAKE_GH_DIR/issues/$1.json")"
}

# ticket <out-of-scope ref>: a lint-clean ticket body.
ticket() {
	printf '%s\n' '## What to build' '' 'Report usage.' '' '## Ownership' '' '- Owns: usage' \
		"- Out of scope: comparisons ($1)" '' '## Size' '' 'Commands 0 · Sources 1 · Proofs 1' '' \
		'## Acceptance criteria' '' '- [ ] Usage is reported - Evidence: overview test'
}

parent_body() {
	printf '%s\n' '## What to build' '' 'Usage.' '' '## Ownership' '' '- Reader: {{reader}}' \
		'- Report: {{report}}' '' '## Breakdown' '' '- Layers: {{reader}}, {{report}}' '' \
		'## Acceptance criteria' '' '- [ ] Every sub-issue is closed'
}

# fresh <parent json>: a breakdown dir with a parent and two tickets, report blocked by
# reader and by existing issue 3.
fresh() {
	rm -rf "$tmp/b" "$FAKE_GH_DIR"
	mkdir -p "$tmp/b" "$FAKE_GH_DIR/issues"
	echo 3 >"$FAKE_GH_DIR/last"
	parent_body >"$tmp/b/parent.md"
	ticket '{{report}}' >"$tmp/b/reader.md"
	ticket '{{parent}}' >"$tmp/b/report.md"
	jq -n --argjson p "$1" '{label: "ready-for-agent", parent: $p, tickets: [
		{key: "reader", title: "Read usage", body: "reader.md"},
		{key: "report", title: "Report usage", body: "report.md", blockedBy: ["reader", 3]}
	]}' >"$tmp/b/breakdown.json"
}

new_parent='{"key": "parent", "title": "Usage", "body": "parent.md", "parent": 1}'

# Failed finalization must leave every staged entry unready, including on resume.
fresh "$new_parent"
FAKE_GH_FAIL='^issue edit 5 --body-file' run "$tmp/b/breakdown.json"
expect_code 1 'failed finalization stops publication'
for n in 4 5 6; do
	expect_issue "$n" 'all(.labels[]; .name != "ready-for-agent")' 'drafts remain unready'
done
git commit -q --allow-empty -m 'chore: advance during resume'
git update-ref refs/remotes/origin/main HEAD
run "$tmp/b/breakdown.json"
expect_code 0 'finalization resumes'
expect_issue 5 ".body | contains(\"$reviewed\")" 'resume retains reviewed snapshot'
# All final body read-backs precede the first readiness write.
awk '/^issue view .*--json body$/ {last=NR} /^issue edit .*--add-label ready-for-agent/ && !first {first=NR}
 END {exit !(first > last && last > 0)}' "$FAKE_GH_DIR/calls.log" || fail 'readiness follows all final read-backs'

fresh "$new_parent"
run "$tmp/b/breakdown.json"
expect_code 0 'publishes a new parent and tickets'
[ "$(cat "$tmp/out")" = '{"parent":4,"reader":5,"report":6}' ] || fail "prints key numbers: $(cat "$tmp/out")"
expect_issue 4 '.parent.number == 1 and (.body | contains("- Reader: #5") and contains("#5, #6"))' \
	'parent links its own parent and gets real numbers'
expect_issue 5 '.parent.number == 4 and .blockedBy.nodes == [] and (.body | contains("(#6)"))
	and .labels == [{name: "ready-for-agent"}]' 'reader is a labelled sub-issue with real numbers'
expect_issue 6 '.parent.number == 4 and ([.blockedBy.nodes[].number] | sort) == [3, 5]
	and (.body | contains("(#4)"))' 'report is blocked by its key and number blockers'
grep -q '^issue create.*Read usage' "$FAKE_GH_DIR/calls.log" && ! grep -q '{{' "$FAKE_GH_DIR"/issues/*.json ||
	fail 'no placeholder reaches GitHub'
pinned 'publish'

: >"$FAKE_GH_DIR/calls.log"
run "$tmp/b/breakdown.json"
expect_code 0 'a rerun after success succeeds'
no_writes 'a rerun after success'

fresh '{"key": "parent", "number": 2, "body": "parent.md"}'
jq -n '{number: 2, title: "Old", body: "old", labels: [], parent: null, blockedBy: {nodes: []}}' \
	>"$FAKE_GH_DIR/issues/2.json"
run "$tmp/b/breakdown.json"
expect_code 0 'publishes under an existing parent'
[ "$(creates)" -eq 2 ] || fail "an existing parent is not created: $(creates) creates"
expect_issue 2 '.body | contains("- Reader: #4")' 'an existing parent body gets real numbers'
expect_issue 4 '.parent.number == 2' 'tickets link to an existing parent'

# Existing ready entries are demoted before relation/body edits, then restored.
fresh '{"key":"parent","number":2}'
jq -n '{number:2,body:"keep",labels:[{name:"ready-for-agent"}],parent:null,blockedBy:{nodes:[]}}' >"$FAKE_GH_DIR/issues/2.json"
FAKE_GH_FAIL='^issue edit 4 --body-file' run "$tmp/b/breakdown.json"
expect_code 1 'existing ready issue is staged on failed publication'
expect_issue 2 '.labels == []' 'existing ready parent remains staged after failure'
run "$tmp/b/breakdown.json"
expect_code 0 'existing staged readiness resumes'
expect_issue 2 'any(.labels[]; .name == "ready-for-agent")' 'existing readiness restored after finalization'

# An existing ticket split under an existing parent: its body is replaced with a new
# sibling's number, its labels swapped, and the new sibling is blocked by it.
fresh '{"key": "parent", "number": 2}'
jq -n '{number: 2, title: "Milestone", body: "keep", labels: [], parent: null, blockedBy: {nodes: []}}' \
	>"$FAKE_GH_DIR/issues/2.json"
jq -n '{number: 3, title: "Old", body: "old", labels: [{name: "needs-triage"}, {name: "enhancement"}],
	parent: {number: 2}, blockedBy: {nodes: []}}' >"$FAKE_GH_DIR/issues/3.json"
ticket '{{report}}' >"$tmp/b/reader.md"
jq '.tickets = [
	{key: "reader", number: 3, body: "reader.md", removeLabels: ["needs-triage"]},
	{key: "report", title: "Report usage", body: "report.md", blockedBy: ["reader"], labels: ["priority: P2"]}
]' "$tmp/b/breakdown.json" >"$tmp/b/m" && mv "$tmp/b/m" "$tmp/b/breakdown.json"
run "$tmp/b/breakdown.json"
expect_code 0 'publishes an existing ticket beside a new one'
[ "$(cat "$tmp/out")" = '{"parent":2,"reader":3,"report":4}' ] || fail "existing ticket keys: $(cat "$tmp/out")"
[ "$(creates)" -eq 1 ] || fail "an existing ticket is not created: $(creates) creates"
expect_issue 2 '.body == "keep" and .labels == []' 'an existing parent without body or labels is untouched'
expect_issue 3 '.title == "Old" and (.body | contains("(#4)"))
	and ([.labels[].name] | sort) == ["enhancement", "ready-for-agent"]' \
	'an existing ticket gets its body, the breakdown label and loses removed labels'
expect_issue 4 '.parent.number == 2 and [.blockedBy.nodes[].number] == [3]
	and ([.labels[].name] | sort) == ["priority: P2", "ready-for-agent"]' \
	'a new ticket gets its own labels and is blocked by the existing one'
: >"$FAKE_GH_DIR/calls.log"
run "$tmp/b/breakdown.json"
no_writes 'a rerun after publishing an existing ticket'

fresh "$new_parent"
jq '.tickets[0] = {key: "reader", number: 0, labels: ["x"], removeLabels: ["x", "ready-for-agent"]}
	| .tickets[1].labels = "y"' "$tmp/b/breakdown.json" >"$tmp/b/m" && mv "$tmp/b/m" "$tmp/b/breakdown.json"
run "$tmp/b/breakdown.json"
expect_code 1 'invalid numbers and labels refuse'
expect_err 'reader has a number that is not a positive integer' 'a bad number refuses'
expect_err 'reader both adds and removes label x' 'a contradictory label refuses'
expect_err 'ticket reader removes the breakdown label ready-for-agent' 'removing the breakdown label refuses'
expect_err 'report.labels must be a list of label names' 'a non-list label field refuses'
no_writes 'invalid numbers and labels'

fresh "$new_parent"
FAKE_GH_FAIL='^issue create.*Report usage' run "$tmp/b/breakdown.json"
expect_code 1 'a failed create stops the run'
expect_err 'rerun: scripts/publish-tickets.sh' 'a failed create names the rerun'
run "$tmp/b/breakdown.json"
expect_code 0 'a rerun resumes after a failed create'
[ "$(creates)" -eq 3 ] || fail "a rerun creates no key twice: $(creates) creates"
expect_issue 5 '.body | contains("(#6)")' 'a resumed run fills numbers created later'

fresh "$new_parent"
ticket 'none' | sed '/^## Size/,/^$/d' >"$tmp/b/reader.md"
run "$tmp/b/breakdown.json"
expect_code 1 'a body failing ticket-lint refuses'
expect_err 'Missing section: ## Size' 'a body failing ticket-lint refuses'
no_writes 'a body failing ticket-lint'

fresh "$new_parent"
echo '{{nobody}}' >>"$tmp/b/reader.md"
run "$tmp/b/breakdown.json"
expect_code 1 'an unknown placeholder refuses'
expect_err 'unknown key {{nobody}}' 'an unknown placeholder refuses'
no_writes 'an unknown placeholder'

fresh "$new_parent"
echo 'See #{{report}}.' >>"$tmp/b/reader.md"
run "$tmp/b/breakdown.json"
expect_code 1 'a hashed placeholder refuses'
expect_err 'reader.md writes #{{key}}' 'a hashed placeholder refuses'
no_writes 'a hashed placeholder'

fresh "$new_parent"
jq '.tickets |= reverse' "$tmp/b/breakdown.json" >"$tmp/b/m" && mv "$tmp/b/m" "$tmp/b/breakdown.json"
run "$tmp/b/breakdown.json"
expect_code 1 'a forward blocker refuses'
expect_err 'blocked by reader, which must be an earlier ticket' 'a forward blocker refuses'
no_writes 'a forward blocker'

run
expect_code 2 'the manifest is required'

if [ "$failures" -gt 0 ]; then
	echo "$failures publish-tickets test(s) failed" >&2
	exit 1
fi
echo 'ok  scripts/test/publish-tickets.sh'
