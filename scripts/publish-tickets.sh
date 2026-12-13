#!/usr/bin/env bash
# Publishes an approved breakdown from one manifest (docs/tickets.md#publishing-a-breakdown).
# Before any write it validates the manifest and lints every body with its {{key}}
# placeholders filled. Phase 1 creates each missing issue with placeholders drafted as #0,
# then links its parent, blockers and non-readiness labels. Phase 2 finalizes bodies;
# phase 3 restores readiness only after all final read-backs. A numbered ticket exists. Every
# write is read back. <manifest>.state.json records each key's progress, so a rerun resumes
# unfinished keys and never creates one twice.
set -euo pipefail
export GH_REPO=${GH_REPO:-BraveHeart-tex/Rundown}

usage='Usage: scripts/publish-tickets.sh <manifest.json>'
[ $# -eq 1 ] || { echo "$usage" >&2; exit 2; }
manifest=$1
[ -f "$manifest" ] || { echo "$usage" >&2; exit 2; }

scripts=$(cd "$(dirname "$0")" && pwd)
source "$scripts/review-stamp.sh"
dir=$(cd "$(dirname "$manifest")" && pwd)
state=${manifest%.json}.state.json
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

refuse() {
	echo "Not publishing: $1" >&2
	exit 1
}

# fail stops a run that has started writing; the state file lets a rerun resume.
fail() {
	echo "Publishing stopped: $1" >&2
	echo "Fix the cause and rerun: scripts/publish-tickets.sh $manifest" >&2
	exit 1
}

jq -e . "$manifest" >/dev/null 2>&1 || refuse "$manifest is not JSON."

reviewed=$(jq -r '.reviewedSHA // empty' "$manifest")
review_start=$(jq -r '.reviewStartedAt // empty' "$manifest")
validate_review "$reviewed" "$review_start" || refuse 'supply reviewedSHA (full SHA) and reviewStartedAt (UTC review-start time).'

# Validation: every problem is listed, then the run refuses with nothing written.
problems=$(jq -r '
	def keyok: type == "string" and test("^[a-z0-9][a-z0-9-]*$");
	def strings: type == "array" and all(.[]; type == "string" and length > 0);
	def names($f): .[$f] | if strings then . else [] end;
	(.parent // {}) as $p | (.tickets // []) as $t | ([$p.key] + [$t[].key]) as $keys | .label as $top |
	[
		(if (.label | type) != "string" then "label is required" else empty end),
		(if ($p | has("key") | not) then "parent.key is required" else empty end),
		(if ($p.number == null) and (($p.title | type) != "string" or ($p.body | type) != "string")
			then "a new parent needs title and body; an existing one needs number" else empty end),
		(if ($t | length) == 0 then "tickets must not be empty" else empty end),
		($keys[] | select(keyok | not) | "key \(tojson) must match [a-z0-9-]+"),
		($keys | group_by(.)[] | select(length > 1) | "key \(.[0]) is not unique"),
		([$p, $t[]][] | select(has("number")) | select(.number | type != "number" or . < 1 or . != floor) |
			"\(.key) has a number that is not a positive integer"),
		([$p, $t[]][] | .key as $k |
			(("labels", "removeLabels") as $f | select(has($f) and (.[$f] | strings | not)) |
				"\($k).\($f) must be a list of label names"),
			((names("labels") - (names("labels") - names("removeLabels")))[] |
				"\($k) both adds and removes label \(.)")),
		($t[] | select(names("removeLabels") | index($top) != null) |
			"ticket \(.key) removes the breakdown label \($top)"),
		($t | to_entries[] | .key as $i | .value as $v |
			(if $v.number == null and (($v.title | type) != "string" or ($v.body | type) != "string")
				then "ticket \($v.key) needs title and body; an existing one needs number" else empty end),
			(($v.blockedBy // [])[] | select(type == "string") |
				select(. as $b | [$t[:$i][].key] | index($b) | not) |
				"ticket \($v.key) is blocked by \(.), which must be an earlier ticket"),
			(($v.blockedBy // [])[] | select(type != "string" and type != "number") |
				"ticket \($v.key) has a blocker that is neither a key nor a number"))
	] | .[]' "$manifest")
[ -z "$problems" ] || refuse "$manifest is invalid:
$problems"

keys=$(jq -r '.parent.key, .tickets[].key' "$manifest")
parent_key=$(jq -r .parent.key "$manifest")
label=$(jq -r .label "$manifest")

for key in $keys; do
	body=$(jq -r --arg k "$key" '[.parent, .tickets[]] | map(select(.key == $k))[0].body // empty' "$manifest")
	[ -z "$body" ] || [ -f "$dir/$body" ] || refuse "no body file $dir/$body for $key."
done

[ -f "$state" ] || echo '{}' >"$state"
jq -e 'type == "object"' "$state" >/dev/null 2>&1 || refuse "$state is not a state object."

# field <key> <name>: a manifest field of the parent or ticket named <key>.
field() {
	jq -c --arg k "$1" --arg f "$2" '[.parent, .tickets[]] | map(select(.key == $k))[0][$f] // empty' "$manifest"
}

number_of() {
	jq -r --arg k "$1" '.[$k].number // empty' "$state"
}

# mark <key> <name> <json value>: records progress for <key>.
mark() {
	jq --arg k "$1" --arg f "$2" --argjson v "$3" '.[$k][$f] = $v' "$state" >"$state.tmp"
	mv "$state.tmp" "$state"
}

# render <key> <unknown-number>: the body of <key> with placeholders filled, numbers not yet
# known shown as <unknown-number>. Fails on a placeholder that names no key.
render() {
	local file text name n
	file=$(field "$1" body | jq -r .)
	text=$(stamp_body "$dir/$file" "$reviewed" "$review_start")
	! grep -qF '#{{' <<<"$text" || { echo "$file writes #{{key}}; {{key}} already becomes #N, so drop the #" >&2; return 1; }
	for name in $(grep -oE '\{\{[a-z0-9-]+\}\}' <<<"$text" | sort -u | tr -d '{}'); do
		grep -qxF "$name" <<<"$keys" || { echo "$file names unknown key {{$name}}" >&2; return 1; }
		n=$(number_of "$name")
		text=${text//"{{$name}}"/"#${n:-$2}"}
	done
	printf '%s\n' "$text"
}

for key in $keys; do
	[ -n "$(field "$key" body)" ] || continue
	render "$key" 0 >"$tmp/$key.md" 2>"$tmp/err" || refuse "$(cat "$tmp/err")"
	lint=()
	[ "$key" = "$parent_key" ] && lint=(--parent)
	"$scripts/ticket-lint.sh" ${lint[@]+"${lint[@]}"} "$tmp/$key.md" >"$tmp/lint" 2>&1 ||
		refuse "the $key body fails ticket-lint:
$(cat "$tmp/lint")"
done

# add_labels <key>: the labels <key> must carry: the breakdown label on every ticket and on a
# new parent, plus its own labels.
add_labels() {
	if [ "$1" != "$parent_key" ] || [ -z "$(field "$1" number)" ]; then echo "$label"; fi
	field "$1" labels | jq -r '.[]?'
}

# remove_labels <key>: the labels <key> must not carry.
remove_labels() {
	field "$1" removeLabels | jq -r '.[]?'
}

# blockers <key>: the issue numbers <key> must be blocked by.
blockers() {
	local b
	for b in $(field "$1" blockedBy | jq -r '.[]? | tostring'); do
		if [[ $b =~ ^[0-9]+$ ]]; then echo "$b"; else number_of "$b"; fi
	done
}

# Pin supplied review inputs in the resume state; never recapture main or the clock.
review=$(jq -cn --arg s "$reviewed" --arg t "$review_start" '{reviewedSHA:$s,reviewStartedAt:$t}')
if jq -e 'has("_review")' "$state" >/dev/null; then
	jq -e --argjson r "$review" '._review == $r' "$state" >/dev/null || refuse 'review inputs differ from the saved run; use a new manifest/state for a new approved review.'
else
	jq --argjson r "$review" '._review = $r' "$state" >"$state.tmp"
	mv "$state.tmp" "$state"
fi
if [ "$(jq -r '._complete // false' "$state")" = true ]; then
	jq -c 'del(._review, ._complete) | map_values(.number)' "$state"
	exit 0
fi
# Demote all existing/resumed entries before any approved body or relation is changed.
for key in $keys; do
	n=$(number_of "$key")
	[ -n "$n" ] || n=$(field "$key" number)
	if [ -n "$n" ]; then
		if ! jq -e --arg k "$key" '.[$k] | has("stagedReady")' "$state" >/dev/null; then
			ready=$(gh issue view "$n" --json labels | jq -c '[.labels[]? | .name | select(. == "ready-for-agent" or . == "ready-for-human")]') || fail "could not read #$n."
			mark "$key" stagedReady "$ready"
		fi
		stage_issue "$n" || fail "could not stage #$n."
	fi
done

# Phase 1: create missing issues, then link parent and blockers.
for key in $keys; do
	if [ -z "$(number_of "$key")" ]; then
		existing=$(field "$key" number)
		if [ -n "$existing" ]; then
			mark "$key" number "$existing"
		else
			render "$key" 0 >"$tmp/draft.md"
			title=$(field "$key" title | jq -r .)
			flags=()
			while IFS= read -r l; do flags+=(--label "$l"); done < <(add_labels "$key" | grep -vE '^ready-for-(agent|human)$' || true)
			url=$(gh issue create --title "$title" --body-file "$tmp/draft.md" ${flags[@]+"${flags[@]}"}) ||
				fail "could not create $key."
			n=${url##*/}
			[[ $n =~ ^[0-9]+$ ]] || fail "gh printed no issue URL for $key: $url"
			mark "$key" number "$n"
		fi
	fi

	n=$(number_of "$key")
	if [ "$key" = "$parent_key" ]; then
		want_parent=$(field "$key" parent)
	else
		want_parent=$(number_of "$parent_key")
	fi
	want_blockers=$(blockers "$key" | sort -n)
	view=$(gh issue view "$n" --json parent,blockedBy,labels) || fail "could not read #$n."
	if [ -n "$want_parent" ] && [ "$(jq -r '.parent.number // empty' <<<"$view")" != "$want_parent" ]; then
		gh issue edit "$n" --parent "$want_parent" >/dev/null || fail "could not set the parent of #$n."
	fi
	for b in $want_blockers; do
		jq -e --argjson b "$b" 'any(.blockedBy.nodes[]?; .number == $b)' <<<"$view" >/dev/null ||
			gh issue edit "$n" --add-blocked-by "$b" >/dev/null || fail "could not block #$n by #$b."
	done
	flags=()
	while IFS= read -r l; do
		jq -e --arg l "$l" 'any(.labels[]?; .name == $l)' <<<"$view" >/dev/null || flags+=(--add-label "$l")
	done < <(add_labels "$key" | grep -vE '^ready-for-(agent|human)$' || true)
	while IFS= read -r l; do
		jq -e --arg l "$l" 'any(.labels[]?; .name == $l)' <<<"$view" >/dev/null && flags+=(--remove-label "$l")
	done < <(remove_labels "$key")
	[ ${#flags[@]} -eq 0 ] || gh issue edit "$n" ${flags[@]+"${flags[@]}"} >/dev/null || fail "could not label #$n."
	view=$(gh issue view "$n" --json parent,blockedBy,labels) || fail "could not read #$n."
	[ -z "$want_parent" ] || [ "$(jq -r '.parent.number // empty' <<<"$view")" = "$want_parent" ] ||
		fail "read-back: #$n has no parent #$want_parent."
	for b in $want_blockers; do
		jq -e --argjson b "$b" 'any(.blockedBy.nodes[]?; .number == $b)' <<<"$view" >/dev/null ||
			fail "read-back: #$n is not blocked by #$b."
	done
	while IFS= read -r l; do
		jq -e --arg l "$l" 'any(.labels[]?; .name == $l)' <<<"$view" >/dev/null ||
			fail "read-back: #$n lacks label $l."
	done < <(add_labels "$key" | grep -vE '^ready-for-(agent|human)$' || true)
	while IFS= read -r l; do
		! jq -e --arg l "$l" 'any(.labels[]?; .name == $l)' <<<"$view" >/dev/null ||
			fail "read-back: #$n still has label $l."
	done < <(remove_labels "$key")
	mark "$key" linked true
done

# Phase 2: write real numbers into each body.
for key in $keys; do
	n=$(number_of "$key")
	if [ -n "$(field "$key" body)" ]; then
		render "$key" 0 >"$tmp/final.md"
		gh issue edit "$n" --body-file "$tmp/final.md" >/dev/null || fail "could not write the body of #$n."
		gh issue view "$n" --json body | jq -e --rawfile want "$tmp/final.md" \
			'(.body | rtrimstr("\n")) == ($want | rtrimstr("\n"))' >/dev/null ||
			fail "read-back: the body of #$n differs from $key."
	fi
	mark "$key" published true
done

# Phase 3: only verified final bodies and relations may become ready.
for key in $keys; do
	n=$(number_of "$key")
	while IFS= read -r l; do
		gh issue edit "$n" --add-label "$l" >/dev/null || fail "could not ready #$n."
		gh issue view "$n" --json labels | jq -e --arg l "$l" 'any(.labels[]?; .name == $l)' >/dev/null ||
			fail "read-back: #$n lacks label $l."
	done < <(
		{ add_labels "$key"; jq -r --arg k "$key" '.[$k].stagedReady[]?' "$state"; } |
			jq -Rn --argjson remove "$(field "$key" removeLabels | jq -sc '.[0] // []')" \
			'[inputs | select(. == "ready-for-agent" or . == "ready-for-human") | select(. as $l | $remove | index($l) | not)] | unique[]' -r
	)
done
jq '._complete = true' "$state" >"$state.tmp"
mv "$state.tmp" "$state"
jq -c 'del(._review, ._complete) | map_values(.number)' "$state"
