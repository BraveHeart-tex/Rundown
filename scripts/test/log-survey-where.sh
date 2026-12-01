#!/usr/bin/env bash
# Behavioral tests for record predicates and the counts-only worker boundary.
set -uo pipefail
source "$(dirname "$0")/log-survey-helpers.sh"

mkdir "$tmp/probes"
export survey_cat=$(command -v cat) survey_reads="$tmp/reads"
cat >"$tmp/probes/cat" <<'PROBE'
#!/bin/sh
printf '%s\n' "$@" >>"$survey_reads"
exec "$survey_cat" "$@"
PROBE
chmod +x "$tmp/probes/cat"

cat >"$tmp/records.jsonl" <<'LOG'
{"type":"session_meta","answer":true,"value":"LOG_VALUE_SENTINEL"}
{"type":"session_meta","answer":false}
{"type":"PRIVATE_KIND_SENTINEL","answer":null}
not JSON
[]
LOG

one_pass() {
	PATH="$tmp/probes:$PATH" "$survey" codex --kind '^(session_meta|<unlisted>)$' \
		--where .answer --where 'has("value")' "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "repeated predicates exit successfully" 0 "$?"
	check "repeated predicates read the fixture once" "$(printf '%s\n' -- "$tmp/records.jsonl")" "$(cat "$survey_reads" 2>/dev/null)"
	check "each filter gets per-kind counts in argument order" "$(cat <<'WANT'
--where 1
1 of 2 session_meta (false 1, null 0, other 0, error 0)
0 of 1 <unlisted> (false 0, null 1, other 0, error 0)
--where 2
1 of 2 session_meta (false 1, null 0, other 0, error 0)
0 of 1 <unlisted> (false 1, null 0, other 0, error 0)
WANT
)" "$(cat "$tmp/out")"
	check "successful predicates have empty stderr" "" "$(cat "$tmp/err")"

	"$survey" codex --kind PRIVATE_KIND_SENTINEL --where . "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "unselected records exit successfully" 0 "$?"
	check "unselected records produce no output" "" "$(cat "$tmp/out" "$tmp/err")"
}

classification() {
	cat >"$tmp/categories.jsonl" <<'LOG'
{"type":"session_meta","case":0}
{"type":"session_meta","case":1}
{"type":"session_meta","case":2}
{"type":"session_meta","case":3}
{"type":"session_meta","case":4}
{"type":"session_meta","case":5}
{"type":"session_meta","case":6,"value":"LOG_VALUE_SENTINEL"}
LOG
	"$survey" codex --where '
		def predicate:
			if .case < 4 then [true, false, null, "other"][.case]
			elif .case == 4 then empty
			elif .case == 5 then true, false
			else true, error(.value)
			end;
		predicate # ordinary trailing comment
	' "$tmp/categories.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "all categories exit successfully" 0 "$?"
	check "one classification per record, even after a partial result" \
		$'--where 1\n1 of 7 session_meta (false 1, null 1, other 3, error 1)' "$(cat "$tmp/out")"
	check "classification hides raw diagnostics" "" "$(cat "$tmp/err")"
}

runtime_builtins() {
	local filter
	for filter in input inputs debug 'debug(.)' stderr halt halt_error 'halt_error(0)' \
		input_filename input_line_number env get_search_list get_jq_origin get_prog_origin \
		'modulemeta' 'error(.value)' '"\(debug)"'; do
		SURVEY_SECRET=ENV_VALUE_SENTINEL "$survey" codex --kind '^session_meta$' \
			--where "if has(\"value\") then $filter else true end" \
			"$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
		check "$filter cannot interrupt later records" 0 "$?"
		check "$filter contributes an error only for the first record" \
			$'--where 1\n1 of 2 session_meta (false 0, null 0, other 0, error 1)' "$(cat "$tmp/out")"
		check "$filter writes no raw diagnostics" "" "$(cat "$tmp/err")"
	done

	SURVEY_SECRET=ENV_VALUE_SENTINEL "$survey" codex --kind '^session_meta$' \
		--where '$ENV == null and $ARGS == null' \
		--where '"literal import:\(.type)" == "literal import:session_meta"' \
		"$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "safe string interpolation and isolated variables are accepted" 0 "$?"
	check "environment and arguments are sealed" \
		$'--where 1\n2 of 2 session_meta (false 0, null 0, other 0, error 0)\n--where 2\n2 of 2 session_meta (false 0, null 0, other 0, error 0)' \
		"$(cat "$tmp/out")"
	check "both streams omit synthetic log and environment values" "" \
		"$(grep -hE 'LOG_VALUE_SENTINEL|ENV_VALUE_SENTINEL' "$tmp/out" "$tmp/err")"
	check "isolated variables write no diagnostics" "" "$(cat "$tmp/err")"
}

file_probe() {
	local name=$1 target=$2 contents=$3 filter=$4 expected_status=$5 expected_out=$6 writer status
	rm -f "$tmp/opened"
	mkfifo "$target"
	# A FIFO writer reaches the marker only after a reader opens the synthetic file.
	(
		while :; do
			{ : >"$tmp/opened"; printf '%s\n' "$contents"; } >"$target"
			sleep 0.1
		done
	) &
	writer=$!
	HOME="$tmp/caller" "$survey" codex --kind '^session_meta$' \
		--where "$filter" "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	status=$?
	kill "$writer" 2>/dev/null || true
	wait "$writer" 2>/dev/null || true
	check "$name never opens the synthetic file" false "$([ -e "$tmp/opened" ] && echo true || echo false)"
	check "$name exit status" "$expected_status" "$status"
	check "$name stdout" "$expected_out" "$(cat "$tmp/out")"
	if [ "$expected_status" -eq 2 ]; then
		check "$name has a fixed diagnostic" 'log-survey: invalid jq filter' "$(cat "$tmp/err")"
	else
		check "$name stderr is empty" "" "$(cat "$tmp/err")"
	fi
	rm -f "$target"
}

file_isolation() {
	local source='module {canary: "FILE_SENTINEL"}; def probe: true;'
	mkdir "$tmp/caller"
	file_probe module "$tmp/mod.jq" "$source" \
		"import \"mod\" as m {search: \"$tmp\"}; m::probe" 2 ''
	file_probe 'JSON import' "$tmp/data.json" '"FILE_SENTINEL"' \
		"import \"data\" as \$data {search: \"$tmp\"}; \$data == []" 2 ''
	file_probe include "$tmp/mod.jq" "$source" \
		"include \"mod\" {search: \"$tmp\"}; probe" 2 ''
	file_probe 'module declaration' "$tmp/mod.jq" "$source" \
		"module {}; include \"mod\" {search: \"$tmp\"}; probe" 2 ''
	file_probe 'module metadata' "$tmp/mod.jq" "$source" \
		"\"$tmp/mod\" | modulemeta" 0 \
		$'--where 1\n0 of 2 session_meta (false 0, null 0, other 0, error 2)'
	file_probe 'caller startup' "$tmp/caller/.jq" 'def probe: "FILE_SENTINEL";' \
		true 0 $'--where 1\n2 of 2 session_meta (false 0, null 0, other 0, error 0)'
}

worker_protocol() {
	local name contents status expected
	mkdir "$tmp/worker-bin"
	{
		printf '#!/usr/bin/env bash\nreal_jq=%q\nprotocol=%q\n' "$(command -v jq)" "$tmp/protocol"
		cat <<'PROBE'
if [ "$3" = -cr ] && [[ $5 = */worker.jq ]]; then
	cat >/dev/null
	exec cat "$protocol"
fi
exec "$real_jq" "$@"
PROBE
	} >"$tmp/worker-bin/jq"
	chmod +x "$tmp/worker-bin/jq"

	while IFS='|' read -r name contents status; do
		printf '%b' "$contents" >"$tmp/protocol"
		PATH="$tmp/worker-bin:$PATH" "$survey" codex --kind '^session_meta$' \
			--where false --where true "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
		check "$name exit status" "$status" "$?"
		if [ "$status" -eq 0 ]; then
			expected=$'--where 1\n1 of 2 session_meta (false 0, null 0, other 1, error 0)\n--where 2\n0 of 2 session_meta (false 1, null 1, other 0, error 0)'
			check "$name renders only trusted units and kind" "$expected" "$(cat "$tmp/out")"
			check "$name has empty stderr" "" "$(cat "$tmp/err")"
		else
			check "$name leaves stdout empty" "" "$(cat "$tmp/out")"
			check "$name has a fixed diagnostic" 'log-survey: invalid worker stream' "$(cat "$tmp/err")"
		fi
	done <<'PROTOCOL'
valid stream|true\nfalse\nother\nnull\n|0
injected total|900\nfalse\nother\nnull\n|3
injected kind|true\nunknown_kind\nother\nnull\n|3
invalid token|true\nFALSE\nother\nnull\n|3
missing token|true\nfalse\nother\n|3
extra token|true\nfalse\nother\nnull\nerror\n|3
unterminated token|true\nfalse\nother\nnull|3
invalid byte|true\nfalse\nother\nnull\000\n|3
PROTOCOL
}

preflight() {
	rm -f "$survey_reads"
	PATH="$tmp/probes:$PATH" "$survey" codex --where true --where 'if true then' \
		"$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "invalid filter exits 2" 2 "$?"
	check "invalid filter has empty stdout" "" "$(cat "$tmp/out")"
	check "invalid filter has a fixed diagnostic" 'log-survey: invalid jq filter' "$(cat "$tmp/err")"
	check "invalid filter never reads the fixture" false "$([ -e "$survey_reads" ] && echo true || echo false)"

	{
		printf '#!/usr/bin/env bash\nreal_jq=%q\n' "$(command -v jq)"
		cat <<'PROBE'
if [ "$4" = 'builtins | sort[]' ]; then
	"$real_jq" "$@"
	printf 'unreviewed_io/0\n'
	exit 0
fi
exec "$real_jq" "$@"
PROBE
	} >"$tmp/probes/jq"
	chmod +x "$tmp/probes/jq"
	PATH="$tmp/probes:$PATH" "$survey" codex --where true "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "changed builtin inventory exits 2" 2 "$?"
	check "changed builtin inventory has empty stdout" "" "$(cat "$tmp/out")"
	check "changed builtin inventory has a fixed diagnostic" \
		'log-survey: unsupported jq builtin inventory' "$(cat "$tmp/err")"
	check "changed builtin inventory never reads the fixture" false "$([ -e "$survey_reads" ] && echo true || echo false)"
	rm "$tmp/probes/jq"

	"$survey" codex --where true --grep anything "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "where and grep are mutually exclusive" 2 "$?"
	"$survey" codex --field type --where true "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "field and where are mutually exclusive" 2 "$?"
}

one_pass
classification
runtime_builtins
file_isolation
worker_protocol
preflight

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey-where.sh"
exit $((failures > 0))
