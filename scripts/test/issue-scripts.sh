#!/usr/bin/env bash
# Behavioral tests for scripts/{start,ship,finish}-issue.sh against a fake gh and a
# throwaway git repository with a bare origin, and for scripts/spec.sh against a sample
# spec. Run through `make check`.
set -uo pipefail

scripts=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0

mkdir "$tmp/bin"
ln -s "$scripts/test/fake-gh" "$tmp/bin/gh"
unset GH_REPO
# A git hook exports GIT_DIR, GIT_INDEX_FILE and similar; inherited, they would point the
# throwaway repositories below at the real one, and ship tests would push to its origin.
unset $(git rev-parse --local-env-vars)
export PATH="$tmp/bin:$PATH" FAKE_GH_DIR="$tmp/gh"
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com

fail() {
	echo "FAIL: $1" >&2
	failures=$((failures + 1))
}

# Runs a script, capturing stdout, stderr and the exit code.
run() {
	"$@" >"$tmp/out" 2>"$tmp/err"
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
	! grep -qE '^(issue (edit|comment|close)|project item-(add|edit))' "$FAKE_GH_DIR/calls.log" 2>/dev/null ||
		fail "$1: wrote to GitHub"
}

# A fresh origin with one commit on main and a clone in $tmp/work; `make check` passes
# unless CHECK_FAILS is set when it runs.
fresh_repo() {
	rm -rf "$tmp/origin.git" "$tmp/work" "$FAKE_GH_DIR"
	mkdir -p "$FAKE_GH_DIR"
	git init -q --bare -b main "$tmp/origin.git"
	git clone -q "$tmp/origin.git" "$tmp/work" 2>/dev/null
	cd "$tmp/work" || exit 1
	printf 'check:\n\t@test -z "$$CHECK_FAILS"\n' >Makefile
	git add Makefile && git commit -qm 'chore: init' && git push -q origin HEAD:main
}

# Writes the fake issue: issue <state> <body> [blocker-state] [project-items-json].
issue() {
	jq -n --arg s "$1" --arg b "$2" --arg blocker "${3:-}" '{
		number: 7, title: "Do it", url: "https://example.com/7", state: $s, body: $b,
		labels: [{name: "ready-for-agent"}], comments: [],
		parent: {number: 1, state: "OPEN", title: "Spec"},
		subIssues: {nodes: []},
		blockedBy: {nodes: (if $blocker == "" then [] else [{number: 2, state: $blocker}] end)},
		projectItems: $items
	}' --argjson items "${4:-[]}" >"$FAKE_GH_DIR/issue.json"
}

body=$'## What to build\n\n- [ ] not a criterion\n\n## Acceptance criteria\n\n- [ ] One - Evidence: a test\n- [x] Two - Evidence: a test\n\n## Notes\n\n- [ ] keep'

# A legacy leaf has no triage metadata, but meets the leaf template.
start_body=$'## What to build\n\nStart safely.\n\n## Ownership\n\n- Owns: start preflight\n- Out of scope: none\n\n## Size\n\nCommands 0 · Sources 0 · Proofs 4\n\n## Acceptance criteria\n\n- [ ] Refuse unsafe starts - Evidence: fake-gh start cases'

# Context: open dependents only, evidence survives a later unrelated comment,
# legacy blockers retain their history, and the whole read makes no writes.
fresh_repo
issue OPEN "$start_body" CLOSED
jq '.blocking = {nodes: [{number: 8, state: "OPEN", title: "Consumer", url: "https://example.com/8"},
    {number: 9, state: "CLOSED", title: "Done", url: "https://example.com/9"}]}
    | .blockedBy.nodes += [{number: 3, state: "CLOSED"}, {number: 4, state: "CLOSED"}]' \
    "$FAKE_GH_DIR/issue.json" >"$tmp/issue.json"
mv "$tmp/issue.json" "$FAKE_GH_DIR/issue.json"
cat >"$FAKE_GH_DIR/issue-2.json" <<'JSON'
{"number":2,"state":"CLOSED","url":"https://example.com/2","comments":[
 {"url":"https://example.com/2#issuecomment-1","body":"Implemented in [abcdef0](https://example.com/commit/abcdef0).\n\nAcceptance evidence: tested."},
 {"url":"https://example.com/2#issuecomment-2","body":"Unrelated follow-up about evidence."}]}
JSON
cat >"$FAKE_GH_DIR/issue-3.json" <<'JSON'
{"number":3,"state":"CLOSED","url":"https://example.com/3","comments":[
 {"url":"https://example.com/3#issuecomment-3","body":"Legacy discussion"}]}
JSON
cat >"$FAKE_GH_DIR/issue-4.json" <<'JSON'
{"number":4,"state":"CLOSED","url":"https://example.com/4","comments":[
 {"url":"https://example.com/4#issuecomment-4","body":"<!-- rundown:evidence -->\nTested on main."},
 {"url":"https://example.com/4#issuecomment-5","body":"A later ordinary comment"}]}
JSON
run "$scripts/read-issue.sh" 7
expect_code 0 'context reads an issue'
jq -e '.openDependents == [{number:8, title:"Consumer", state:"OPEN", url:"https://example.com/8"}]' \
    "$tmp/out" >/dev/null || fail 'context lists only open numbered dependents'
jq -e '.blockedBy[0].evidenceUrl == "https://example.com/2#issuecomment-1"' \
    "$tmp/out" >/dev/null || fail 'context identifies evidence before an unrelated comment'
jq -e '.blockedBy[1] | .number == 3 and .evidenceUrl == null
    and .historyUrl == "https://example.com/3" and .comments[0].body == "Legacy discussion"' \
    "$tmp/out" >/dev/null || fail 'context retains legacy blocker history without evidence'
jq -e '.blockedBy[2].evidenceUrl == "https://example.com/4#issuecomment-4"' \
    "$tmp/out" >/dev/null || fail 'context recognizes marked evidence'
[ -s "$FAKE_GH_DIR/calls.log" ] || fail 'context made no observable reads'
no_writes 'context is read-only'
! grep -vE '^issue view ' "$FAKE_GH_DIR/calls.log" >/dev/null || fail 'context uses only reads'
pinned 'context'

# start-issue.sh
fresh_repo
issue CLOSED "$body"
run "$scripts/start-issue.sh" 7
expect_code 1 'start refuses a closed issue'
expect_err '#7 is closed.' 'start refuses a closed issue'

issue OPEN "$body" OPEN
run "$scripts/start-issue.sh" 7
expect_code 1 'start refuses an open blocker'
expect_err '#7 has open blockers: #2.' 'start refuses an open blocker'
no_writes 'start refusals'

# Reviewed snapshots compare cited tracked paths against remote main, not local dirt.
fresh_repo
mkdir docs
for f in changed deleted renamed clean; do echo old >"docs/$f.md"; done
git add docs && git commit -qm 'docs: baseline' && git push -q origin HEAD:main
reviewed=$(git rev-parse HEAD)
stamp="<!-- rundown:review {\"reviewedSHA\":\"$reviewed\",\"reviewStartedAt\":\"2026-12-13T00:00:00Z\"} -->"
issue OPEN "$start_body
Cites: [changed](docs/changed.md#section), \`docs/deleted.md\`, docs/renamed.md, docs/clean.md.
$stamp"
jq '.comments = [
 {createdAt:"2026-12-12T23:59:59Z",url:"before",body:"old",author:{login:"t"}},
 {createdAt:"2026-12-13T00:00:00Z",url:"at",body:"during review",author:{login:"t"}},
 {createdAt:"2026-12-13T00:00:01Z",url:"after",body:"new requirement",author:{login:"t"}}]' \
 "$FAKE_GH_DIR/issue.json" >"$tmp/i"
mv "$tmp/i" "$FAKE_GH_DIR/issue.json"
echo new >docs/changed.md
rm docs/deleted.md
git mv docs/renamed.md docs/moved.md
echo uncited >owner.txt
git add -A && git commit -qm 'docs: advance main' && git push -q origin HEAD:main
echo local-dirt >docs/clean.md
run "$scripts/read-issue.sh" 7
expect_code 0 'read reports advisory drift'
jq -e '.review.comparison == "changed" and .review.changedCitedPaths ==
 ["docs/changed.md","docs/deleted.md","docs/renamed.md"]' "$tmp/out" >/dev/null || fail 'changed deleted and renamed citations reported with clean control'
jq -e '[.review.laterComments[].url] == ["at","after"]' "$tmp/out" >/dev/null || fail 'review-start cutoff includes concurrent and later discussion'
no_writes 'drift read'
# A clean comparison is distinct from unknown; uncited source changes are not a flag.
issue OPEN "$start_body
Cites docs/clean.md.
$stamp"
run "$scripts/read-issue.sh" 7
jq -e '.review.comparison == "clean" and .review.changedCitedPaths == []' "$tmp/out" >/dev/null || fail 'clean cited paths despite uncited source change'
issue OPEN "$start_body"
run "$scripts/read-issue.sh" 7
jq -e '.review.comparison == "unknown" and .review.reason == "unstamped"' "$tmp/out" >/dev/null || fail 'legacy baseline unknown'
issue OPEN "$start_body
${stamp/$reviewed/0000000000000000000000000000000000000000}"
run "$scripts/read-issue.sh" 7
jq -e '.review.comparison == "unknown"' "$tmp/out" >/dev/null || fail 'missing snapshot unknown'
issue OPEN "$start_body
<!-- rundown:review invalid-json -->"
run "$scripts/read-issue.sh" 7
expect_code 0 'malformed stamp remains readable'
jq -e '.review.comparison == "unknown"' "$tmp/out" >/dev/null || fail 'malformed stamp unknown'
git checkout -q --orphan unrelated
git rm -qrf .
echo unrelated >other
git add other && git commit -qm 'chore: unrelated' && git push -q --force origin HEAD:main
issue OPEN "$start_body
$stamp"
run "$scripts/read-issue.sh" 7
jq -e '.review.comparison == "unknown" and .review.reason == "unavailable-or-diverged-history"' "$tmp/out" >/dev/null || fail 'diverged history unknown'
git remote set-url origin "$tmp/missing-origin"
run "$scripts/read-issue.sh" 7
expect_code 0 'unavailable remote remains advisory'
jq -e '.review.comparison == "unknown"' "$tmp/out" >/dev/null || fail 'unavailable remote unknown'

# Readiness is mandatory, even when other labels are present. Every conflicting
# triage role is refused both alone and alongside ready-for-agent.
for labels in '[]' '["priority: P1"]' \
	'["needs-triage"]' '["needs-info"]' '["ready-for-human"]' '["wontfix"]' \
	'["ready-for-agent","needs-triage"]' '["ready-for-agent","needs-info"]' \
	'["ready-for-agent","ready-for-human"]' '["ready-for-agent","wontfix"]'; do
	fresh_repo
	issue OPEN "$start_body"
	jq --argjson labels "$labels" '.labels = [$labels[] | {name: .}]' \
		"$FAKE_GH_DIR/issue.json" >"$tmp/issue.json"
	mv "$tmp/issue.json" "$FAKE_GH_DIR/issue.json"
	run "$scripts/start-issue.sh" 7
	expect_code 1 "start refuses unready labels $labels"
	expect_err 'Not starting:' "start explains unready labels $labels"
	[ ! -s "$tmp/out" ] || fail "start prints success JSON for unready labels $labels"
	no_writes "start refuses unready labels $labels"
done

# A ready label cannot bypass the leaf template, size or proof requirements.
for invalid_body in "$body" "${start_body/Proofs 4/Proofs 7}" \
	"${start_body/ - Evidence: fake-gh start cases/}"; do
	fresh_repo
	issue OPEN "$invalid_body"
	run "$scripts/start-issue.sh" 7
	expect_code 1 'start refuses an invalid ready leaf'
	expect_err 'leaf lint failed' 'start explains invalid ready leaf'
	[ ! -s "$tmp/out" ] || fail 'start prints success JSON for an invalid ready leaf'
	no_writes 'start refuses an invalid ready leaf'
done

# Even closed children make this a parent, rather than an implementable leaf.
for child_state in OPEN CLOSED; do
	fresh_repo
	issue OPEN "$start_body"
	jq --arg state "$child_state" '.subIssues.nodes = [{number: 8, state: $state}]' \
		"$FAKE_GH_DIR/issue.json" >"$tmp/issue.json"
	mv "$tmp/issue.json" "$FAKE_GH_DIR/issue.json"
	run "$scripts/start-issue.sh" 7
	expect_code 1 'start refuses a parent'
	expect_err '#7 is a parent' 'start explains parent refusal'
	no_writes 'start refuses a parent'
done

fresh_repo
issue OPEN "$start_body" CLOSED
jq '.comments = [{author: {login: "maintainer"}, createdAt: "2026-12-13T00:00:00Z", url: "https://example.com/7#issuecomment-1", body: "Go ahead"}]' \
	"$FAKE_GH_DIR/issue.json" >"$tmp/issue.json"
mv "$tmp/issue.json" "$FAKE_GH_DIR/issue.json"
run "$scripts/start-issue.sh" 7
expect_code 0 'start prints an open issue'
jq -e --arg body "$start_body" --arg base "$(git rev-parse HEAD)" '.base == $base and .issue.number == 7
	and .issue.body == $body and .issue.labels == ["ready-for-agent"]
	and .issue.comments == [{author: "maintainer", createdAt: "2026-12-13T00:00:00Z", url: "https://example.com/7#issuecomment-1", body: "Go ahead"}]
	and .parent == {number: 1, state: "OPEN"} and .subIssues == []
	and .blockedBy[0].number == 2 and .blockedBy[0].state == "CLOSED"
	and .openDependents == []' "$tmp/out" >/dev/null ||
	fail "start prints issue JSON: $(cat "$tmp/out")"
jq -e '.projectItems == [{title: "Rundown", status: {name: "In Progress"}}]' \
	"$FAKE_GH_DIR/issue.json" >/dev/null ||
	fail "start adds the issue to the project as In Progress: $(jq -c .projectItems "$FAKE_GH_DIR/issue.json")"
! grep -qE '^issue (edit|comment|close)' "$FAKE_GH_DIR/calls.log" || fail 'start wrote to the issue'
pinned 'start'

issue OPEN "$start_body" '' '[{"title": "Rundown", "status": {"name": "Todo"}}]'
run "$scripts/start-issue.sh" 7
expect_code 0 'start moves a Todo item'
jq -e '.projectItems == [{title: "Rundown", status: {name: "In Progress"}}]' \
	"$FAKE_GH_DIR/issue.json" >/dev/null ||
	fail "start moves a Todo item to In Progress: $(jq -c .projectItems "$FAKE_GH_DIR/issue.json")"

issue OPEN "$start_body"
FAKE_GH_SKIP_STATUS=1 run "$scripts/start-issue.sh" 7
expect_code 1 'start rejects a failed project status read-back'
expect_err 'Read-back failed for #7' 'start rejects a failed project status read-back'
[ ! -s "$tmp/out" ] || fail 'start prints success JSON after a failed read-back'

# ship-issue.sh
fresh_repo
echo change >file && git add file && git commit -qm 'feat(#7): change'
echo dirty >file
run "$scripts/ship-issue.sh"
expect_code 1 'ship refuses a dirty tree'
expect_err 'commit or stash' 'ship refuses a dirty tree'
git checkout -q file

CHECK_FAILS=1 run "$scripts/ship-issue.sh"
expect_code 2 'ship stops when make check fails'
[ "$(git rev-parse origin/main)" != "$(git rev-parse HEAD)" ] ||
	fail 'ship pushed despite a failing make check'

run "$scripts/ship-issue.sh"
expect_code 0 'ship pushes a descendant of origin/main'
[ "$(git -C "$tmp/origin.git" rev-parse main)" = "$(git rev-parse HEAD)" ] ||
	fail 'ship did not move origin main to HEAD'

run "$scripts/ship-issue.sh"
expect_code 1 'ship refuses nothing to ship'

git clone -q "$tmp/origin.git" "$tmp/other" 2>/dev/null
(cd "$tmp/other" && echo up >up && git add up && git commit -qm 'feat(#8): up' && git push -q origin HEAD:main)
rm -rf "$tmp/other"
echo more >>file && git commit -qam 'feat(#7): more'
run "$scripts/ship-issue.sh"
expect_code 1 'ship refuses a commit behind origin/main'
expect_err 'rebase onto origin/main' 'ship refuses a commit behind origin/main'

# finish-issue.sh
fresh_repo
shipped=$(git rev-parse --short HEAD)
printf 'Commit %s\n\n- One: test\n' "$shipped" >"$tmp/evidence.md"

issue CLOSED "$body"
run "$scripts/finish-issue.sh" 7 --evidence "$tmp/evidence.md"
expect_code 1 'finish refuses a closed issue'
no_writes 'finish refuses a closed issue'

issue OPEN $'## What to build\n\nNo boxes.'
run "$scripts/finish-issue.sh" 7 --evidence "$tmp/evidence.md"
expect_code 1 'finish refuses a body without criteria'
expect_err 'no acceptance-criteria boxes' 'finish refuses a body without criteria'

issue OPEN "$body"
echo local >local && git add local && git commit -qm 'feat(#7): local'
printf 'Commit %s\n' "$(git rev-parse --short HEAD)" >"$tmp/unpushed.md"
run "$scripts/finish-issue.sh" 7 --evidence "$tmp/unpushed.md"
expect_code 1 'finish refuses evidence citing an unpushed commit'
expect_err 'cites no commit on origin/main' 'finish refuses evidence citing an unpushed commit'
no_writes 'finish refuses evidence citing an unpushed commit'

run "$scripts/finish-issue.sh" 7 --evidence "$tmp/evidence.md"
expect_code 0 'finish closes an issue'
want=$'## What to build\n\n- [ ] not a criterion\n\n## Acceptance criteria\n\n- [x] One - Evidence: a test\n- [x] Two - Evidence: a test\n\n## Notes\n\n- [ ] keep'
jq -e --arg want "$want" --rawfile e "$tmp/evidence.md" \
	'.state == "CLOSED" and .body == $want and .comments[-1].body == $e' \
	"$FAKE_GH_DIR/issue.json" >/dev/null ||
	fail "finish ticks only criteria, comments and closes: $(cat "$FAKE_GH_DIR/issue.json")"
pinned 'finish'

run "$scripts/finish-issue.sh" 7
expect_code 2 'finish requires --evidence'

# spec.sh
fresh_repo
spec=$'# Spec\n\nIntro.\n\n## Sessions\n\nFind them.\n\n```sh\n# not a heading\n```\n\n### Lookup\n\nBy id.\n\n## Session costs\n\nCosts.\n\n## Output\n\nJSON.'
printf '%s\n' "$spec" >"$tmp/spec.md"
export SPEC_FILE=$tmp/spec.md
run "$scripts/spec.sh"
expect_code 0 'spec lists headings'
[ "$(cat "$tmp/out")" = $'# Spec\n## Sessions\n### Lookup\n## Session costs\n## Output' ] ||
	fail "spec lists headings outside code fences: $(cat "$tmp/out")"

run "$scripts/spec.sh" output
expect_code 0 'spec prints the last section'
[ "$(cat "$tmp/out")" = $'## Output\n\nJSON.' ] || fail "spec prints the last section: $(cat "$tmp/out")"

run "$scripts/spec.sh" lookup
[ "$(cat "$tmp/out")" = $'### Lookup\n\nBy id.' ] || fail "spec stops at a shallower heading: $(cat "$tmp/out")"

run "$scripts/spec.sh" '## Sessions'
[ "$(cat "$tmp/out")" = $'## Sessions\n\nFind them.\n\n```sh\n# not a heading\n```\n\n### Lookup\n\nBy id.' ] ||
	fail "spec prints a section with its subsections: $(cat "$tmp/out")"
run "$scripts/spec.sh" session
expect_code 1 'spec refuses an ambiguous section'
expect_err '## Session costs' 'spec lists the ambiguous candidates'

run "$scripts/spec.sh" nowhere
expect_code 1 'spec refuses an unknown section'
unset SPEC_FILE

# doc.sh reads any doc; spec.sh is its docs/spec.md wrapper.
run "$scripts/doc.sh" "$tmp/spec.md" lookup
expect_code 0 'doc reads a section of the named file'
[ "$(cat "$tmp/out")" = $'### Lookup\n\nBy id.' ] || fail "doc reads a section of the named file: $(cat "$tmp/out")"

run "$scripts/doc.sh" "$tmp/spec.md" session
expect_code 1 'doc refuses an ambiguous section'
expect_err "$tmp/spec.md" 'doc names the file in its refusal'

run "$scripts/doc.sh" "$tmp/missing.md"
expect_code 2 'doc refuses a missing file'

run "$scripts/doc.sh"
expect_code 2 'doc requires a file'

if [ "$failures" -gt 0 ]; then
	echo "$failures issue script test(s) failed" >&2
	exit 1
fi
echo 'ok  scripts/test/issue-scripts.sh'
