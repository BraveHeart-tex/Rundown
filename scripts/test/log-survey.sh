#!/usr/bin/env bash
# Behavioral tests for scripts/log-survey.sh: record kinds and field shapes per agent,
# --grep counts per kind, and no field values in the output.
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

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey.sh"
exit $((failures > 0))
