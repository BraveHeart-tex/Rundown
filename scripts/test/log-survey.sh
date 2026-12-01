#!/usr/bin/env bash
# Behavioral tests for scripts/log-survey.sh: record kinds and field shapes per agent,
# mode counts and filters, and vocabulary enforcement in both streams.
set -uo pipefail

survey=$(cd "$(dirname "$0")/.." && pwd)/log-survey.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0

check() {
	local name=$1 want=$2 got=$3
	if [ "$got" != "$want" ]; then
		echo "FAIL: $name" >&2
		diff <(printf '%s\n' "$want") <(printf '%s\n' "$got") >&2
		failures=$((failures + 1))
	fi
}

mkdir -p "$tmp/codex/2026/11/01"
cat >"$tmp/codex/2026/11/01/rollout.jsonl" <<'LOG'
{"timestamp":"t1","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"call_1"}}
{"timestamp":"t2","type":"response_item","payload":{"type":"function_call_output","call_id":"call_1","output":"Process exited with code 1"}}
{"timestamp":"t3","type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"exec-1","status":"failed"}}}
not json
LOG

check "codex shapes" "$(cat <<'WANT'
1 event_msg:item_completed:McpToolCall
    1 payload.item.id:string
    1 payload.item.status:string
    1 payload.item.type:string
    1 payload.type:string
    1 timestamp:string
    1 type:string
1 response_item:function_call
    1 payload.call_id:string
    1 payload.name:string
    1 payload.type:string
    1 timestamp:string
    1 type:string
1 response_item:function_call_output
    1 payload.call_id:string
    1 payload.output:string
    1 payload.type:string
    1 timestamp:string
    1 type:string
WANT
)" "$("$survey" codex "$tmp/codex" 2>&1)"

check "codex --grep" "1 response_item:function_call_output" \
	"$("$survey" codex --grep 'Process exited with code [1-9]' "$tmp/codex" 2>&1)"

mkdir -p "$tmp/home-unused/sessions"
cp "$tmp/codex/2026/11/01/rollout.jsonl" "$tmp/home-unused/sessions/"
check "codex default root" "1 response_item:function_call_output" \
	"$(CODEX_HOME=$tmp/home-unused "$survey" codex --grep 'exited with code' 2>&1)"

printf '%s\n' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true}]}}' \
	'{"type":"system","subtype":"turn_duration","durationMs":5}' >"$tmp/claude.jsonl"
check "claude shapes" "$(cat <<'WANT'
1 system:turn_duration
    1 durationMs:number
    1 subtype:string
    1 type:string
1 user:tool_result
    1 message.content[].is_error:boolean
    1 message.content[].tool_use_id:string
    1 message.content[].type:string
    1 type:string
WANT
)" "$("$survey" claude "$tmp/claude.jsonl" 2>&1)"

printf '%s\n' '{"type":"assistant","message":{"usage":{"input_tokens":1,"cache_creation_input_tokens":2},"content":[{"type":"text"}]}}' \
	'{"type":"assistant","message":{"usage":{"input_tokens":1},"content":[{"type":"text"}]}}' \
	'{"type":"assistant","message":{"content":[{"type":"text"}]}}' \
	'{"type":"user","message":{"content":"hi"}}' >"$tmp/usage.jsonl"
check "claude --field" "1 of 2 assistant:text" \
	"$("$survey" claude --field message.usage.cache_creation_input_tokens "$tmp/usage.jsonl" 2>&1)"
check "top-level --field counts every kind" "$(printf '%s\n' '0 of 3 assistant:text' '0 of 1 user')" \
	"$("$survey" claude --field .isMeta "$tmp/usage.jsonl" 2>&1)"

"$survey" claude --field 'a[0]' "$tmp/usage.jsonl" >/dev/null 2>&1
check "an array step in --field exits 2" 2 $?

"$survey" codex "$tmp/empty-missing" >/dev/null 2>"$tmp/err"
code=$?
check "no logs" "1 log-survey: no .jsonl logs under: $tmp/empty-missing" "$code $(cat "$tmp/err")"

"$survey" gemini >/dev/null 2>&1
check "unknown agent exits 2" 2 $?

# Unknown keys collapse by rendered path and JSON type, once per record.
cat >"$tmp/paths.jsonl" <<'LOG'
{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/synthetic/a":{"version":1},"/synthetic/b":{"version":2},"name.with.dot":"hidden","hidden-boolean":false,"hidden-null":null}},"message":{"content":[{"type":"text","text":"hidden"},{"type":"text","text":"hidden"}]},"message.content":[{"type":"text"}]}
{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/synthetic/c":{"version":3}}},"message":{"content":{"[]":{"type":"text"}}}}
LOG
check "listed paths and collapsed suffixes" "$(cat <<'WANT'
1 file-history-snapshot
    1 message.content.{?}:string
    1 snapshot.trackedFileBackups.{?}:number
    1 type:string
1 file-history-snapshot:text
    1 message.content[].text:string
    1 message.content[].type:string
    1 snapshot.trackedFileBackups.{?}:boolean
    1 snapshot.trackedFileBackups.{?}:null
    1 snapshot.trackedFileBackups.{?}:number
    1 snapshot.trackedFileBackups.{?}:string
    1 type:string
    1 {?}:string
WANT
)" "$("$survey" claude "$tmp/paths.jsonl" 2>&1)"
printf '%s\n' '{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/synthetic/a":1,"/synthetic/b":2}}}' \
	'{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/synthetic/c":3}}}' >"$tmp/collapsed.jsonl"
check "collapsed path counted across records" "$(cat <<'WANT'
2 file-history-snapshot
    2 snapshot.trackedFileBackups.{?}:number
    2 type:string
WANT
)" "$("$survey" claude "$tmp/collapsed.jsonl" 2>&1)"

# Render every kind part before grouping or deduplicating block types.
cat >"$tmp/codex-kinds.jsonl" <<'LOG'
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall"}}}
{"type":"hidden-one","payload":{"type":"hidden-two","item":{"type":"hidden-three"}}}
{"type":false,"payload":{"type":null,"item":{"type":{}}}}
{"payload":{"type":"task_started"}}
{"type":"session_meta","payload":{"item":{}}}
{"type":"task_started"}
LOG
check "safe Codex kind parts" "$(cat <<'WANT'
2 of 2 <unlisted>:<unlisted>:<unlisted>
0 of 1 <unlisted>
1 of 1 <unlisted>:task_started
1 of 1 event_msg:item_completed:McpToolCall
1 of 1 session_meta
WANT
)" "$("$survey" codex --field payload "$tmp/codex-kinds.jsonl" 2>&1)"
cat >"$tmp/claude-kinds.jsonl" <<'LOG'
{"type":"assistant","message":{"content":[{"type":"text"},{"type":"zz-hidden"},{"type":"AA-hidden"},{"type":null},{"type":"text"},{"type":"tool_use"},{}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use"},{"type":"text"},{"type":"third-hidden"}]}}
{"type":"system","subtype":"turn_duration"}
{"type":"system","subtype":3}
{"type":null,"message":{"content":[{},false]}}
{"message":{"content":[]}}
LOG
check "safe Claude Code kind parts" "$(cat <<'WANT'
2 of 2 <unlisted>
2 of 2 assistant:<unlisted>+text+tool_use
0 of 1 system:<unlisted>
0 of 1 system:turn_duration
WANT
)" "$("$survey" claude --field message "$tmp/claude-kinds.jsonl" 2>&1)"

# Vocabulary is validated before any attempt to discover the logs.
printf '%s\n' 'claude value type bad/name' >"$tmp/invalid.vocab"
LOG_SURVEY_VOCAB="$tmp/invalid.vocab" "$survey" codex "$tmp/missing-invalid.jsonl" >"$tmp/out" 2>"$tmp/err"
code=$?
check "malformed vocabulary fails before reading logs" "2 log-survey: invalid vocabulary" "$code $(cat "$tmp/err")"
check "malformed vocabulary has empty stdout" "" "$(cat "$tmp/out")"

# Replacement vocabulary permits fixture tokens and replaces default entries.
cat >"$tmp/override.vocab" <<'VOCAB'
codex path type
codex path fixture_key
codex value type fixture_kind
VOCAB
printf '%s\n' '{"type":"fixture_kind","fixture_key":1,"timestamp":"hidden"}' >"$tmp/override.jsonl"
check "replacement vocabulary" "$(cat <<'WANT'
1 fixture_kind
    1 fixture_key:number
    1 type:string
    1 {?}:string
WANT
)" "$(LOG_SURVEY_VOCAB="$tmp/override.vocab" "$survey" codex "$tmp/override.jsonl" 2>&1)"
check "default vocabulary masks fixture tokens" "$(cat <<'WANT'
1 <unlisted>
    1 timestamp:string
    1 type:string
    1 {?}:number
WANT
)" "$("$survey" codex "$tmp/override.jsonl" 2>&1)"

# --kind matches the rendered label in every existing mode.
check "default --kind matches rendered label" "$(cat <<'WANT'
1 <unlisted>
    1 timestamp:string
    1 type:string
    1 {?}:number
WANT
)" "$("$survey" codex --kind '^<unlisted>$' "$tmp/override.jsonl" 2>&1)"
check "--kind and --grep match rendered label" "1 <unlisted>" \
	"$("$survey" codex --grep fixture_kind --kind '^<unlisted>$' "$tmp/override.jsonl" 2>&1)"
check "--kind and --field match rendered label" "1 of 1 <unlisted>" \
	"$("$survey" codex --kind '^<unlisted>$' --field timestamp "$tmp/override.jsonl" 2>&1)"
check "default --kind cannot match raw kind" "" \
	"$("$survey" codex --kind fixture_kind "$tmp/override.jsonl" 2>&1)"
check "--grep --kind cannot match raw kind" "" \
	"$("$survey" codex --kind fixture_kind --grep fixture_kind "$tmp/override.jsonl" 2>&1)"
check "--field --kind cannot match raw kind" "" \
	"$("$survey" codex --field timestamp --kind fixture_kind "$tmp/override.jsonl" 2>&1)"

# Inspect both streams for synthetic log text, including reader diagnostics.
cat >"$tmp/sentinels.jsonl" <<'LOG'
{"type":"SENTINEL_KIND","SENTINEL_KEY":"SENTINEL_VALUE","payload":{"type":"SENTINEL_PAYLOAD","item":{"type":"SENTINEL_ITEM"}}}
SENTINEL_MALFORMED
LOG
mkdir "$tmp/bin"
cat >"$tmp/bin/cat" <<'SH'
#!/bin/sh
printf '%s\n' '{"type":"session_meta","payload":{},"timestamp":"SENTINEL_PARTIAL"}'
printf '%s\n' 'SENTINEL_READ_ERROR' >&2
exit 2
SH
chmod +x "$tmp/bin/cat"
cp "$tmp/bin/cat" "$tmp/bin/grep"
for mode in default grep field; do
	set --
	case $mode in
	grep) set -- --grep SENTINEL ;;
	field) set -- --field type ;;
	esac
	"$survey" codex "$@" "$tmp/sentinels.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "$mode exits successfully" 0 "$?"
	check "$mode does not expose raw log text" "" "$(grep -h SENTINEL "$tmp/out" "$tmp/err")"
	check "$mode skips malformed records silently" "" "$(cat "$tmp/err")"
	PATH="$tmp/bin:$PATH" "$survey" codex "$@" "$tmp/sentinels.jsonl" >"$tmp/out" 2>"$tmp/err"
	code=$?
	check "$mode read failure has fixed diagnostic" "1 log-survey: could not read logs" "$code $(cat "$tmp/err")"
	check "$mode read failure has empty stdout" "" "$(cat "$tmp/out")"
done

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey.sh"
exit $((failures > 0))
