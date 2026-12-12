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

# Histogram rows follow each unit's validated result, even across workers.
cat >"$tmp/hist-where.jsonl" <<'LOG'
{"type":"event_msg","answer":true,"sample":true}
{"type":"session_meta","answer":false,"sample":17}
{"type":"session_meta","answer":null,"sample":17}
{"type":"session_meta","answer":[true,true],"sample":17}
{"type":"session_meta","answer":[],"sample":17}
{"type":"session_meta","answer":17,"sample":17}
{"type":"session_meta","answer":"PREDICATE_ERROR_SENTINEL","sample":17}
LOG
# The final record of the first log has no terminating newline.
printf '%s' '{"type":"session_meta","answer":true,"sample":17}' >"$tmp/hist-unterminated.jsonl"
"$survey" codex --where '.answer | if type == "array" then .[] elif type == "string" then true, error(.) else . end' \
	--jobs 2 --by sample "$tmp/hist-unterminated.jsonl" "$tmp/hist-where.jsonl" >"$tmp/out" 2>"$tmp/err"
check "record histogram completes successfully" 0 "$?"
check "histogram accepts exactly one true per record" "--by 1
1 event_msg true
1 session_meta <number>" "$(cat "$tmp/out")"
check "histogram suppresses predicate error data" "" "$(grep -h PREDICATE_ERROR_SENTINEL "$tmp/out" "$tmp/err")"
"$survey" codex --by sample --where 'true, true' "$tmp/hist-where.jsonl" >"$tmp/out" 2>"$tmp/err"
check "histogram with no true result has empty output" "0 0" "$? $(wc -c <"$tmp/out" | tr -d ' ')"

cat >"$tmp/hist-blocks.jsonl" <<'LOG'
{"type":"user","message":{"content":[{"type":"tool_result","content":"BLOCK_CONTENT_SENTINEL","is_error":true},{"type":"tool_result","content":"BLOCK_CONTENT_SENTINEL","is_error":false},{"type":"text","content":"BLOCK_CONTENT_SENTINEL","is_error":true}]}}
{"type":"assistant","message":{"content":[{"type":"text","content":"BLOCK_CONTENT_SENTINEL","is_error":true}]}}
LOG
check "histogram evaluates the selected blocks and counts relative paths" "--by 1
1 user:text+tool_result <unlisted>" \
	"$("$survey" claude --by content --block tool_result --where '.is_error == true' "$tmp/hist-blocks.jsonl" 2>&1)"
"$survey" claude --by content --block tool_use --where true "$tmp/hist-blocks.jsonl" >"$tmp/out" 2>"$tmp/err"
check "histogram with no selected blocks has empty output" "0 0" "$? $(wc -c <"$tmp/out" | tr -d ' ')"

cat >"$tmp/hist-block-vocab" <<'VOCAB'
codex value type response_item
codex value payload.content[].text shared
codex value payload.output[].text output-only
VOCAB
printf '%s\n' '{"type":"response_item","payload":{"content":[{"type":"text","text":"shared"}],"output":[{"type":"text","text":"shared"},{"type":"text","text":"output-only"}]}}' \
	>"$tmp/hist-codex-blocks.jsonl"
check "a block histogram uses its exact source array path" "--by 1
1 response_item <unlisted>
1 response_item output-only
1 response_item shared" \
	"$(LOG_SURVEY_VOCAB="$tmp/hist-block-vocab" "$survey" codex --block text \
		--where true --by text "$tmp/hist-codex-blocks.jsonl" 2>&1)"

block_counts() {
	cat >"$tmp/claude-blocks.jsonl" <<'LOG'
{"type":"user","message":{"content":[{"content":"Exit code 1 BLOCK_SENTINEL","type":"tool_result","is_error":true},{"type":"text","text":"BLOCK_SENTINEL"},{"type":"tool_result","is_error":true,"content":[{"type":"image"},{"type":"text","text":"Exit code 2"},{"type":"text","text":"BLOCK_SENTINEL"}]},{"type":"tool_result","is_error":false,"content":"Exit code 0"},{"type":"tool_result","is_error":true,"content":"BLOCK_SENTINEL"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_result","is_error":true,"content":"Exit code 3 BLOCK_SENTINEL"}]}}
LOG
	"$survey" claude --kind '^user:text\+tool_result$' --block tool_result --jobs 2 \
		--where '.is_error == true and (text | test("^Exit code [0-9]+"))' \
		--where 'text == "Exit code 2\nBLOCK_SENTINEL"' \
		"$tmp/claude-blocks.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "Claude block predicates exit successfully" 0 "$?"
	check "Claude counts adjacent results by containing kind in predicate order" \
		$'--where 1\n2 of 4 user:text+tool_result (false 2, null 0, other 0, error 0)\n--where 2\n1 of 4 user:text+tool_result (false 3, null 0, other 0, error 0)' \
		"$(cat "$tmp/out")"
	check "Claude block predicates have empty stderr" "" "$(cat "$tmp/err")"
	check "Claude block results hide fixture text" "" "$(grep -h 'BLOCK_SENTINEL' "$tmp/out" "$tmp/err")"

	cat >"$tmp/absent-blocks.jsonl" <<'LOG'
{"type":"user","message":{"content":[{"type":"text","text":"BLOCK_SENTINEL"}]}}
{"type":"user","message":{"content":"BLOCK_SENTINEL"}}
{"type":"user","message":{}}
LOG
	"$survey" claude --block tool_result --where true "$tmp/absent-blocks.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "absent block type exits successfully" 0 "$?"
	check "absent block type produces no groups" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
	check "absent block type has empty stderr" "" "$(cat "$tmp/err")"

	"$survey" claude --block tool_result "$tmp/claude-blocks.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "block without a predicate is invalid" 2 "$?"
	check "block without a predicate leaves stdout empty" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
	check "block without a predicate hides fixture text" "" "$(grep -h 'BLOCK_SENTINEL' "$tmp/out" "$tmp/err")"
}

large_block_rows() {
	# Both selected and rejected units cross multiple 64 KiB reads. The escaped
	# tab and newline belong to the JSON payload, before the histogram metadata.
	python3 - >"$tmp/large-blocks.jsonl" <<'PYTHON'
import json

large = "x" * 150000 + "\t\nend"
for kind, content, bucket in [
    ("user", large, True), ("assistant", large, None),
    ("user", "short", None), ("user", large, False),
]:
    block = {"type": "tool_result", "content": content, "bucket": bucket}
    print(json.dumps({"type": kind, "message": {"content": [block]}}))
PYTHON
	"$survey" claude --kind '^user:[[:alpha:]_]+$' --block tool_result --jobs 2 \
		--where '(.content | length == 150005 and endswith("\t\nend"))' --by bucket \
		"$tmp/large-blocks.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "large block rows exit successfully" 0 "$?"
	check "large block decisions stay aligned with selected histogram rows" \
		$'--by 1\n1 user:tool_result false\n1 user:tool_result true' "$(cat "$tmp/out")"
	check "large block rows have empty diagnostics" "" "$(cat "$tmp/err")"
}

codex_block_text() {
	cat >"$tmp/codex-blocks.jsonl" <<'LOG'
{"type":"response_item","payload":{"type":"message","content":[{"text":"match BLOCK_SENTINEL","type":"input_text"},{"type":"input_text","text":"other BLOCK_SENTINEL"},{"type":"input_text_extra","text":"match BLOCK_SENTINEL"},"input_text"]}}
{"type":"response_item","payload":{"type":"function_call_output","output":[{"type":"input_text","text":"match BLOCK_SENTINEL"},{"type":"input_text","content":"match BLOCK_SENTINEL","text":"other BLOCK_SENTINEL"},{"type":"image","text":"match BLOCK_SENTINEL"}]}}
{"type":"response_item","payload":{"type":"function_call_output","output":"match BLOCK_SENTINEL"}}
LOG
	"$survey" codex --where '(text | startswith("match")) and .type == "input_text"' \
		--where 'error(text)' --block input_text --jobs 2 "$tmp/codex-blocks.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "Codex block predicates exit successfully" 0 "$?"
	check "Codex counts content and output items by their containing kinds" "$(cat <<'WANT'
--where 1
1 of 2 response_item:function_call_output (false 1, null 0, other 0, error 0)
1 of 2 response_item:message (false 1, null 0, other 0, error 0)
--where 2
0 of 2 response_item:function_call_output (false 0, null 0, other 0, error 2)
0 of 2 response_item:message (false 0, null 0, other 0, error 2)
WANT
)" "$(cat "$tmp/out")"
	check "Codex predicate errors have empty stderr" "" "$(cat "$tmp/err")"
	check "Codex block results hide fixture text" "" "$(grep -h 'BLOCK_SENTINEL' "$tmp/out" "$tmp/err")"
}

missing_block_text() {
	cat >"$tmp/missing-block-text.jsonl" <<'LOG'
{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"image","text":"ignored"}],"text":"fallback"},{"type":"tool_result","content":42,"text":"fallback"},{"type":"tool_result","content":false,"text":42}]}}
LOG
	"$survey" claude --block tool_result --where 'text | startswith("fallback")' \
		--where 'text == ""' "$tmp/missing-block-text.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "missing block text exits successfully" 0 "$?"
	check "Claude falls back to direct text or an empty string" \
		$'--where 1\n2 of 3 user:tool_result (false 1, null 0, other 0, error 0)\n--where 2\n1 of 3 user:tool_result (false 2, null 0, other 0, error 0)' \
		"$(cat "$tmp/out")"
	check "missing block text has empty stderr" "" "$(cat "$tmp/err")"
}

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
	local name contents status expected diagnostic
	mkdir "$tmp/worker-bin"
	{
		printf '#!/usr/bin/env bash\nreal_jq=%q\nprotocol=%q\n' "$(command -v jq)" "$tmp/protocol"
		cat <<'PROBE'
if [ "$3" = -ncr ] && [[ $5 = */worker.jq ]]; then
	cat >/dev/null
	IFS= read -r ending <"$protocol"
	tail -n +2 "$protocol"
	case $ending in
	complete) printf '%s' "$8" >&2 ;;
	early) echo LOG_VALUE_SENTINEL >&2; exit 1 ;;
	wrong) printf '%s' 'worker-complete:wrong' >&2 ;;
	duplicate) printf '%s' "$8" "$8" >&2 ;;
	esac
	exit 0
fi
exec "$real_jq" "$@"
PROBE
	} >"$tmp/worker-bin/jq"
	chmod +x "$tmp/worker-bin/jq"

	while IFS='|' read -r name contents status ending; do
		printf '%s\n%b' "$ending" "$contents" >"$tmp/protocol"
		PATH="$tmp/worker-bin:$PATH" "$survey" codex --kind '^session_meta$' \
			--where false --where true "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
		check "$name exit status" "$status" "$?"
		if [ "$status" -eq 0 ]; then
			expected=$'--where 1\n1 of 2 session_meta (false 0, null 0, other 1, error 0)\n--where 2\n0 of 2 session_meta (false 1, null 1, other 0, error 0)'
			check "$name renders only trusted units and kind" "$expected" "$(cat "$tmp/out")"
			check "$name has empty stderr" "" "$(cat "$tmp/err")"
		else
			check "$name leaves stdout empty" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
			diagnostic='log-survey: invalid worker stream'
			[ "$status" != 4 ] || diagnostic='log-survey: incomplete worker'
			check "$name has a fixed diagnostic" "$diagnostic" "$(cat "$tmp/err")"
		fi
	done <<'PROTOCOL'
valid stream|true\nfalse\nother\nnull\n|0|complete
early termination|true\nfalse\nother\nnull\n|4|early
absent marker|true\nfalse\nother\nnull\n|4|absent
wrong marker|true\nfalse\nother\nnull\n|4|wrong
duplicate marker|true\nfalse\nother\nnull\n|4|duplicate
injected total|900\nfalse\nother\nnull\n|3|complete
injected kind|true\nunknown_kind\nother\nnull\n|3|complete
invalid token|true\nFALSE\nother\nnull\n|3|complete
missing token|true\nfalse\nother\n|3|complete
extra token|true\nfalse\nother\nnull\nerror\n|3|complete
invalid byte|true\nfalse\nother\nnull\000\n|3|complete
PROTOCOL

	# A histogram must reject an invalid token even after a matching one.
	printf 'complete\ntrue\nLOG_VALUE_SENTINEL\n' >"$tmp/protocol"
	PATH="$tmp/worker-bin:$PATH" "$survey" codex --kind '^session_meta$' \
		--where true --by type "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "histogram rejects an invalid worker stream" 3 "$?"
	check "histogram with an invalid stream leaves stdout empty" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
	check "histogram with an invalid stream emits only the fixed diagnostic" \
		"log-survey: invalid worker stream" "$(cat "$tmp/err")"

	local reserved
	for reserved in '$_survey_completion' '_survey_finish'; do
		"$survey" codex --where "$reserved" "$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
		check "predicate cannot access $reserved" 2 "$?"
		check "reserved name leaves stdout empty" '' "$(cat "$tmp/out")"
		check "reserved name has a fixed diagnostic" 'log-survey: invalid jq filter' "$(cat "$tmp/err")"
	done
}

start_limit_probe() {
	local mode=$1 cpu=$2 memory=$3 wall=$4
	rm -f "$tmp/active-worker" "$tmp/emitted-token" "$tmp/release-worker"
	printf '%s\n' "$mode" >"$tmp/probe-mode"
	PATH="$tmp/limit-bin:$PATH" LOG_SURVEY_CPU_SECONDS=$cpu LOG_SURVEY_MEMORY_MB=$memory \
		LOG_SURVEY_WALL_SECONDS=$wall python3 - "$survey" "$tmp/records.jsonl" <<'PYTHON'
import os
from pathlib import Path
import signal
import subprocess
import sys

survey, fixture = sys.argv[1:]
try:
    result = subprocess.run([survey, "codex", "--where", "true", fixture], timeout=8)
except subprocess.TimeoutExpired:
    pid_file = Path(fixture).with_name("active-worker")
    if pid_file.exists():
        try:
            os.kill(int(pid_file.read_text()), signal.SIGKILL)
        except ProcessLookupError:
            pass
    sys.exit(124)
sys.exit(result.returncode)
PYTHON
}

install_limit_probe() {
	mkdir "$tmp/limit-bin"
	{
		printf '#!/usr/bin/env bash\nreal_jq=%q\nprobe=%q\npython=%q\n' \
			"$(command -v jq)" "$tmp" "$(command -v python3)"
		cat <<'PROBE'
mode=$(<"$probe/probe-mode")
if [ "$mode" = render ] && [ "$3" = -Rrs ]; then
	echo 'partial report'
	exec "$python" "$probe/hold.py" "$mode" "$probe"
fi
if [ "$3" != -ncr ] || [[ $5 != */worker.jq ]]; then
	exec "$real_jq" "$@"
fi
if [ "$mode" = memory ] || [ "$mode" = wall ]; then
	exec "$python" "$probe/hold.py" "$mode" "$probe"
fi
printf '%s\n' "$$" >"$probe/active-worker"
if [ "$mode" = cpu ]; then
	IFS= read -r record
	printf 'true\n'
	printf 'true\n' >"$probe/emitted-token"
	printf '%s\n' "$record" >&2
	while :; do :; done
fi
while [ ! -f "$probe/release-worker" ]; do sleep .02; done
exec "$real_jq" "$@"
PROBE
	} >"$tmp/limit-bin/jq"
	{
		printf '#!/usr/bin/env bash\nreal_find=%q\nprobe=%q\npython=%q\n' \
			"$(command -v find)" "$tmp" "$(command -v python3)"
		cat <<'PROBE'
if [ "$(<"$probe/probe-mode")" = discovery ]; then
	exec "$python" "$probe/hold.py" discovery "$probe"
fi
exec "$real_find" "$@"
PROBE
	} >"$tmp/limit-bin/find"
	chmod +x "$tmp/limit-bin/jq" "$tmp/limit-bin/find"
	cat >"$tmp/hold.py" <<'PYTHON'
import os
from pathlib import Path
import sys
import time

mode, directory = sys.argv[1:]
if mode in ("memory", "wall"):
    print(sys.stdin.readline(), file=sys.stderr, flush=True)
if mode == "memory":
    allocation = bytearray(64 * 1024 * 1024)
    for page in range(0, len(allocation), 4096):
        allocation[page] = 1
(Path(directory) / "active-worker").write_text(str(os.getpid()))
time.sleep(30)
PYTHON
}

worker_niceness() {
	local caller_nice worker_nice attempt run_pid
	caller_nice=$(ps -o nice= -p "$$" | tr -d ' ')
	check "niceness test starts from a baseline of zero" 0 "$caller_nice"
	start_limit_probe nice 20 1024 6 >"$tmp/out" 2>"$tmp/err" &
	run_pid=$!
	for ((attempt = 0; attempt < 200; attempt++)); do
		[ ! -s "$tmp/active-worker" ] || break
		sleep .02
	done
	worker_nice=
	if [ -s "$tmp/active-worker" ]; then
		worker_nice=$(ps -o nice= -p "$(<"$tmp/active-worker")" | tr -d ' ')
	fi
	touch "$tmp/release-worker"
	wait "$run_pid"
	check "released worker completes" 0 "$?"
	check "held worker runs at niceness ten" 10 "$worker_nice"
}

worker_limits() {
	local mode=$1 cpu=$2 memory=$3 wall=$4 diagnostic=$5 status
	start_limit_probe "$mode" "$cpu" "$memory" "$wall" >"$tmp/out" 2>"$tmp/err"
	status=$?
	check "$mode worker exits before the outer deadline with status 4" 4 "$status"
	check "$mode worker leaves stdout empty" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
	check "$mode worker has a fixed, sentinel-free diagnostic" "log-survey: $diagnostic" "$(cat "$tmp/err")"
	if [ "$mode" = cpu ]; then
		check "CPU worker emitted a valid token before breaching its allowance" true "$(cat "$tmp/emitted-token" 2>/dev/null)"
	fi
	if [ "$wall" -eq 1 ]; then
		if [ -s "$tmp/active-worker" ]; then
			check "deadline reaps the process held during $mode" 1 "$(kill -0 "$(<"$tmp/active-worker")" 2>/dev/null; echo "$?")"
		else
			check "deadline test observed the process held during $mode" present missing
		fi
	fi
}

limit_settings() {
	local setting value
	for setting in LOG_SURVEY_CPU_SECONDS LOG_SURVEY_MEMORY_MB LOG_SURVEY_WALL_SECONDS; do
		for value in 0 -1 1.5 text ''; do
			rm -f "$survey_reads"
			env "$setting=$value" PATH="$tmp/probes:$PATH" "$survey" codex --where true \
				"$tmp/records.jsonl" >"$tmp/out" 2>"$tmp/err"
			check "$setting='$value' has usage exit" 2 "$?"
			check "$setting='$value' leaves stdout empty" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
			check "$setting='$value' has a fixed diagnostic" "log-survey: invalid $setting" "$(cat "$tmp/err")"
			check "$setting='$value' never reads the fixture" false \
				"$([ -e "$survey_reads" ] && echo true || echo false)"
		done
	done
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

install_parallel_probe() {
	mkdir "$tmp/parallel-bin"
	{
		printf '#!/usr/bin/env bash\nreal_jq=%q\nprobe=%q\npython=%q\n' \
			"$(command -v jq)" "$tmp/parallel" "$(command -v python3)"
		cat <<'PROBE'
if [ "$3" = -ncr ] && [[ $5 = */worker.jq ]]; then
	exec "$python" "$probe.py" "$probe" "$8"
fi
exec "$real_jq" "$@"
PROBE
	} >"$tmp/parallel-bin/jq"
	chmod +x "$tmp/parallel-bin/jq"
	ln -s "$tmp/probes/cat" "$tmp/parallel-bin/cat"

	cat >"$tmp/parallel.py" <<'PYTHON'
import json
import os
from pathlib import Path
import sys
import time

directory = Path(sys.argv[1])
mode, jobs, filter_count = (directory / "settings").read_text().split()
jobs, filter_count = int(jobs), int(filter_count)


def wait_for(ready):
    deadline = time.monotonic() + 4
    while not ready():
        if time.monotonic() >= deadline:
            sys.exit(1)
        time.sleep(0.01)


records = [json.loads(line) for line in sys.stdin]
if not records:
    sys.exit(1)
index = records[0]["id"]
(directory / f"{index}.pid").write_text(str(os.getpid()))
wait_for(lambda: len(list(directory.glob("*.pid"))) >= jobs)

if mode == "failure":
    if index == 0:
        print("true", flush=True)
        (directory / "emitted").touch()
        time.sleep(30)
    wait_for((directory / "emitted").exists)
    sys.exit(1)

if mode == "unbalanced":
    if index == 0:
        print("true")
    else:
        records.pop()

for record in records:
    print(json.dumps(record.get("answer")))
    if filter_count == 2:
        print(json.dumps("extra" in record))
if mode == "ordered" and jobs > 1:
    if index == 0:
        # The first worker stays live until the last worker has exited.
        wait_for(lambda: (directory / f"{jobs - 1}.finished").exists())
        pid = int((directory / f"{jobs - 1}.pid").read_text())
        def last_worker_exited():
            try:
                os.kill(pid, 0)
            except ProcessLookupError:
                return True
            return False
        wait_for(last_worker_exited)
sys.stderr.write(sys.argv[2])
(directory / f"{index}.finished").touch()
PYTHON

	cat >"$tmp/parallel-a.jsonl" <<'LOG'
{"type":"session_meta","id":0,"answer":true,"extra":0}
{"type":"event_msg","id":1,"answer":false}
{"type":"session_meta","id":2,"answer":null}
LOG
	cat >"$tmp/parallel-b.jsonl" <<'LOG'
{"type":"event_msg","id":3,"answer":true,"extra":0}
{"type":"response_item","id":99,"answer":false}
{"type":"session_meta","id":4,"answer":false}
LOG
	cat >"$tmp/parallel-c.jsonl" <<'LOG'
{"type":"session_meta","id":5,"answer":true}
{"type":"event_msg","id":6,"answer":null,"extra":0}
{"type":"event_msg","id":7,"answer":false}
LOG
}

parallel_run() {
	local mode=$1 jobs=$2 filters=$3
	shift 3
	rm -rf "$tmp/parallel"
	mkdir "$tmp/parallel"
	printf '%s %s %s\n' "$mode" "$jobs" "$filters" >"$tmp/parallel/settings"
	rm -f "$survey_reads"
	PATH="$tmp/parallel-bin:$PATH" LOG_SURVEY_WALL_SECONDS=6 "$survey" codex \
		--kind '^(session_meta|event_msg)$' "$@" \
		"$tmp/parallel-a.jsonl" "$tmp/parallel-b.jsonl" "$tmp/parallel-c.jsonl" \
		>"$tmp/out" 2>"$tmp/err"
}

worker_counts() {
	local jobs
	local args
	for jobs in 1 2 4; do
		args=(--where .answer)
		[ "$jobs" -eq 1 ] || args+=(--jobs "$jobs")
		parallel_run peak "$jobs" 1 "${args[@]}"
		check "gated jobs ($jobs) complete" 0 "$?"
		check "gated jobs ($jobs) start exactly that many workers" "$jobs" \
			"$(find "$tmp/parallel" -name '*.pid' | wc -l | tr -d ' ')"
	done
}

ordered_parallel_counts() {
	local jobs status expected_reads
	expected_reads=$(printf '%s\n' "$tmp/parallel-"{a,b,c}.jsonl | sort)
	for jobs in 1 4; do
		parallel_run ordered "$jobs" 2 --jobs "$jobs" --where .answer --where 'has("extra")'
		status=$?
		check "ordered jobs ($jobs) complete" 0 "$status"
		check "ordered jobs ($jobs) leave stderr empty" "" "$(cat "$tmp/err")"
		check "ordered jobs ($jobs) read each log once" "$expected_reads" \
			"$(sed '/^--$/d' "$survey_reads" 2>/dev/null | sort)"
		cp "$tmp/out" "$tmp/out-$jobs"
	done
	check "out-of-order results match serial counts byte for byte" 0 \
		"$(cmp -s "$tmp/out-1" "$tmp/out-4"; echo "$?")"
}

parallel_worker_failure() {
	parallel_run failure 2 1 --jobs 2 --where .answer
	check "a failed worker fails the pass" 4 "$?"
	check "a failed worker leaves stdout empty" "" "$(cat "$tmp/out")"
	check "a failed worker reports the fixed diagnostic" \
		"log-survey: incomplete worker" "$(cat "$tmp/err")"
	check "the sibling emitted a token before the failure" true \
		"$([ -f "$tmp/parallel/emitted" ] && echo true || echo false)"
	if [ -s "$tmp/parallel/0.pid" ]; then
		check "the sibling was reaped before returning" 1 \
			"$(kill -0 "$(<"$tmp/parallel/0.pid")" 2>/dev/null; echo "$?")"
	fi

	parallel_run unbalanced 2 1 --jobs 2 --where .answer
	check "a worker cannot supply another worker's missing token" 3 "$?"
	check "unbalanced worker streams leave stdout empty" "" "$(cat "$tmp/out")"
	check "unbalanced streams report the fixed diagnostic" \
		"log-survey: invalid worker stream" "$(cat "$tmp/err")"
}

invalid_jobs() {
	local value status
	local args
	mkdir -p "$tmp/codex-home/sessions"
	cp "$tmp/records.jsonl" "$tmp/codex-home/sessions/"
	for value in missing 0 -1 1.5; do
		args=(--jobs "$value" "$tmp/records.jsonl")
		if [ "$value" = missing ]; then
			args=(--jobs)
		fi
		rm -f "$survey_reads"
		CODEX_HOME="$tmp/codex-home" PATH="$tmp/probes:$PATH" "$survey" codex \
			--where true "${args[@]}" >"$tmp/out" 2>"$tmp/err"
		status=$?
		check "invalid jobs ($value) exit status" 2 "$status"
		check "invalid jobs ($value) leave stdout empty" "" "$(cat "$tmp/out")"
		check "invalid jobs ($value) leave logs unread" false "$([ -e "$survey_reads" ] && echo true || echo false)"
	done
}

block_counts
large_block_rows
codex_block_text
missing_block_text
install_parallel_probe
worker_counts
ordered_parallel_counts
parallel_worker_failure
invalid_jobs
one_pass
classification
runtime_builtins
file_isolation
worker_protocol
preflight
limit_settings
install_limit_probe
worker_niceness
worker_limits cpu 1 1024 7 'CPU limit exceeded'
worker_limits memory 20 32 7 'resident-memory limit exceeded'
worker_limits wall 20 1024 1 'wall-clock limit exceeded'
worker_limits discovery 20 1024 1 'wall-clock limit exceeded'
worker_limits render 20 1024 1 'wall-clock limit exceeded'

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey-where.sh"
exit $((failures > 0))
