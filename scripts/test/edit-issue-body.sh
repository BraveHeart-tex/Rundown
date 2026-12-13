#!/usr/bin/env bash
# Behavioral tests for scripts/edit-issue-body.sh against the fake gh that stores issues
# as files. Run through `make check`.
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
	"$scripts/edit-issue-body.sh" "$@" --reviewed-sha "$reviewed" --review-start "$review_start" >"$tmp/out" 2>"$tmp/err"
	code=$?
}

expect_code() {
	[ "$code" -eq "$1" ] || fail "$2: exit $code, want $1 ($(cat "$tmp/err"))"
}

expect_err() {
	grep -qF -- "$1" "$tmp/err" || fail "$2: stderr lacks '$1': $(cat "$tmp/err")"
}

no_writes() {
	! grep -q '^issue edit' "$FAKE_GH_DIR/calls.log" 2>/dev/null || fail "$1: wrote to GitHub"
}

# fresh: fake issue 1 with an old body.
fresh() {
	rm -rf "$FAKE_GH_DIR"
	mkdir -p "$FAKE_GH_DIR/issues"
	echo 1 >"$FAKE_GH_DIR/last"
	jq -n '{number: 1, title: "t", body: "old", labels: [], parent: null, blockedBy: {nodes: []}}' \
		>"$FAKE_GH_DIR/issues/1.json"
}

printf '%s\n' '## What to build' '' 'Report usage.' '' '## Ownership' '' '- Owns: usage' \
	'- Out of scope: comparisons (#2)' '' '## Size' '' 'Commands 0 · Sources 1 · Proofs 1' '' \
	'## Acceptance criteria' '' '- [ ] Usage is reported - Evidence: overview test' >"$tmp/ticket.md"
printf '%s\n' '## What to build' '' 'Usage.' '' '## Ownership' '' '- Reader: #2' '' \
	'## Breakdown' '' '- Layers: #2' '' '## Acceptance criteria' '' '- [ ] Every sub-issue is closed' \
	>"$tmp/parent.md"

fresh
run 1 "$tmp/ticket.md"
expect_code 0 'a lint-clean body is written'
jq -e --rawfile want "$tmp/ticket.md" '(.body | split("\n\n<!-- rundown:review ")[0]) == ($want | rtrimstr("\n"))' "$FAKE_GH_DIR/issues/1.json" >/dev/null ||
	fail "the body is stored: $(cat "$FAKE_GH_DIR/issues/1.json")"
grep -qxF '#1 body updated' "$tmp/out" || fail "success is reported: $(cat "$tmp/out")"
! grep -vxF BraveHeart-tex/Rundown "$FAKE_GH_DIR/repo.log" >/dev/null || fail 'gh calls are pinned to the repo'

fresh
jq '.labels = [{name: "ready-for-agent"}]' "$FAKE_GH_DIR/issues/1.json" >"$tmp/i"
mv "$tmp/i" "$FAKE_GH_DIR/issues/1.json"
FAKE_GH_FAIL='^issue edit 1 --body-file' run 1 "$tmp/ticket.md"
expect_code 1 'failed body write leaves an edited ready issue staged'
jq -e '.labels == []' "$FAKE_GH_DIR/issues/1.json" >/dev/null || fail 'failed edit remains unready'
run 1 "$tmp/ticket.md"
expect_code 0 'retry writes supplied stamp'
gh issue view 1 --json body | jq -e --arg sha "$reviewed" \
    '.body | contains("\"reviewedSHA\":\"" + $sha + "\"")' >/dev/null || fail 'edited body keeps supplied SHA'

fresh
jq '.labels = [{name: "ready-for-agent"}]' "$FAKE_GH_DIR/issues/1.json" >"$tmp/i"
mv "$tmp/i" "$FAKE_GH_DIR/issues/1.json"
run 1 "$tmp/ticket.md"
expect_code 0 'successful edit restores approved readiness'
jq -e '.labels == [{name:"ready-for-agent"}]' "$FAKE_GH_DIR/issues/1.json" >/dev/null || fail 'successful edit restores readiness'
FAKE_GH_FAIL='^issue view 1 --json body$' run 1 "$tmp/ticket.md"
expect_code 1 'failed body read-back stops readiness restoration'
jq -e '.labels == []' "$FAKE_GH_DIR/issues/1.json" >/dev/null || fail 'failed read-back remains unready'

fresh
run 1 "$tmp/parent.md" --parent
expect_code 0 'a parent body is linted as a parent'

fresh
run 1 "$tmp/parent.md"
expect_code 1 'a parent body fails ticket lint'
expect_err 'Not editing #1' 'a lint failure is named'
no_writes 'a lint failure'

fresh
FAKE_GH_FAIL='^issue edit' run 1 "$tmp/ticket.md"
expect_code 1 'a failed edit fails'
expect_err 'Could not edit #1' 'a failed edit is named'

run 1
expect_code 2 'a missing body file is a usage error'
run x "$tmp/ticket.md"
expect_code 2 'a non-numeric issue is a usage error'
run 1 "$tmp/ticket.md" --bogus
expect_code 2 'an unknown flag is a usage error'

[ "$failures" -eq 0 ] && echo "ok  scripts/test/edit-issue-body.sh"
exit $((failures > 0))
