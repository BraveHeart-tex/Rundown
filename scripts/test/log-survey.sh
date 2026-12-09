#!/usr/bin/env bash
# Behavioral tests for scripts/log-survey.sh: record kinds and field shapes per agent,
# mode counts and filters, and vocabulary enforcement in both streams.
set -uo pipefail
source "$(dirname "$0")/log-survey-helpers.sh"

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
Read 1 logs, 3 records, 1 skipped lines
WANT
)" "$("$survey" codex "$tmp/codex" 2>&1)"

check "codex --grep" "1 response_item:function_call_output
Read 1 logs, 3 records, 1 skipped lines" \
	"$("$survey" codex --grep 'Process exited with code [1-9]' "$tmp/codex" 2>&1)"

# Count reads of the selected log at the reader boundary without changing its contents.
mkdir "$tmp/read-probe"
cat >"$tmp/read-probe/grep" <<'SH'
#!/bin/sh
for arg do
	if [ "$arg" = "$SURVEY_PROBE_LOG" ]; then
		printf 'read\n' >>"$SURVEY_PROBE_READS"
	fi
done
exec "$SURVEY_REAL_GREP" "$@"
SH
chmod +x "$tmp/read-probe/grep"
: >"$tmp/reads"
real_grep=$(command -v grep)
check "repeated --grep counts overlapping matches in argument order" "$(cat <<'WANT'
--grep 1
1 response_item:function_call
1 response_item:function_call_output
--grep 2
1 event_msg:item_completed:McpToolCall
1 response_item:function_call
1 response_item:function_call_output
Read 1 logs, 3 records, 1 skipped lines
WANT
)" "$(PATH="$tmp/read-probe:$PATH" SURVEY_REAL_GREP="$real_grep" \
	SURVEY_PROBE_LOG="$tmp/codex/2026/11/01/rollout.jsonl" SURVEY_PROBE_READS="$tmp/reads" \
	"$survey" codex --grep function_call --grep 'call_[[:digit:]]|item_completed' "$tmp/codex" 2>&1)"
check "repeated --grep reads the selected log once" read "$(cat "$tmp/reads")"

# Read once while counting two paths in argument order and kinds in lexical order.
: >"$tmp/reads"
check "repeat --by groups from one read" "$(cat <<'WANT'
--by 1
1 event_msg:item_completed:McpToolCall item_completed
1 response_item:function_call function_call
1 response_item:function_call_output function_call_output
--by 2
1 event_msg:item_completed:McpToolCall event_msg
1 response_item:function_call response_item
1 response_item:function_call_output response_item
WANT
)" "$(PATH="$tmp/read-probe:$PATH" SURVEY_REAL_GREP="$real_grep" \
	SURVEY_PROBE_LOG="$tmp/codex/2026/11/01/rollout.jsonl" SURVEY_PROBE_READS="$tmp/reads" \
	"$survey" codex --by .payload.type --by type "$tmp/codex" 2>&1)"
check "repeat --by reads the selected log once" read "$(cat "$tmp/reads")"
check "--by filters by rendered kind" "--by 1
1 event_msg:item_completed:McpToolCall item_completed
--by 2
1 event_msg:item_completed:McpToolCall event_msg" \
	"$("$survey" codex --kind '^event_msg:' --by payload.type --by type "$tmp/codex" 2>&1)"

# Listed values are source- and path-specific.
cat >"$tmp/hist-codex.jsonl" <<'LOG'
{"type":"session_meta","payload":{"item":{"status":"failed"},"status":"failed"}}
{"type":"session_meta","payload":{"item":{"status":"end_turn"}}}
LOG
cat >"$tmp/hist-claude.jsonl" <<'LOG'
{"type":"assistant","message":{"stop_reason":"end_turn","role":"end_turn"}}
{"type":"assistant","message":{"stop_reason":"failed"}}
LOG
check "codex --by uses the exact value path" "--by 1
1 session_meta <unlisted>
1 session_meta failed
--by 2
1 session_meta <unlisted>
1 session_meta null" \
	"$("$survey" codex --by payload.item.status --by payload.status "$tmp/hist-codex.jsonl" 2>&1)"
check "claude --by uses the exact value path" "--by 1
1 assistant <unlisted>
1 assistant end_turn
--by 2
1 assistant <unlisted>
1 assistant null" \
	"$("$survey" claude --by message.stop_reason --by message.role "$tmp/hist-claude.jsonl" 2>&1)"

# Cover type buckets and the shared null bucket for missing and unreachable paths.
cat >"$tmp/hist-types.jsonl" <<'LOG'
{"type":"session_meta","payload":{"value":false}}
{"type":"session_meta","payload":{"value":12}}
{"type":"session_meta","payload":{"value":true}}
{"type":"session_meta","payload":{"value":[1]}}
{"type":"session_meta","payload":{"value":null}}
{"type":"session_meta","payload":{}}
{"type":"session_meta","payload":[]}
LOG
check "--by groups scalar and array types" "--by 1
1 session_meta <array>
1 session_meta <number>
1 session_meta false
3 session_meta null
1 session_meta true" \
	"$("$survey" codex --by payload.value "$tmp/hist-types.jsonl" 2>&1)"

# One reviewed immediate key and one collapsed bucket for two unknown keys.
cat >"$tmp/hist-vocab" <<'VOCAB'
codex value type session_meta
codex path payload.details.reviewed.child
codex path payload.other.PRIVATE_KEY_A
claude path payload.details.PRIVATE_KEY_B
VOCAB
cat >"$tmp/hist-objects.jsonl" <<'LOG'
{"type":"session_meta","payload":{"details":{"reviewed":null,"PRIVATE_KEY_A":"PRIVATE_VALUE","PRIVATE_KEY_B":1}}}
{"type":"session_meta","payload":{"details":{}}}
LOG
LOG_SURVEY_VOCAB="$tmp/hist-vocab" "$survey" codex --by payload.details \
	"$tmp/hist-objects.jsonl" >"$tmp/out" 2>"$tmp/err"
check "--by counts reviewed keys and collapses unknown keys" "--by 1
1 session_meta reviewed
1 session_meta {?}" "$(cat "$tmp/out")"
check "object histogram does not expose private keys or values" "" "$(grep -h PRIVATE_ "$tmp/out" "$tmp/err")"

# Reject invalid arguments before discovering or reading logs.
cat >"$tmp/read-probe/find" <<'SH'
#!/bin/sh
printf 'find\n' >>"$SURVEY_PROBE_READS"
exec "$SURVEY_REAL_FIND" "$@"
SH
chmod +x "$tmp/read-probe/find"
real_find=$(command -v find)
: >"$tmp/reads"
for invalid in path array predicates grep field recent block jobs; do
	case $invalid in
	path) set -- --by payload..type ;;
	array) set -- --by 'payload.content[].type' ;;
	predicates) set -- --where true --by type --where true ;;
	grep) set -- --by type --grep x ;;
	field) set -- --field type --by type ;;
	recent) set -- --recent 1 --by type ;;
	block) set -- --by type --block text ;;
	jobs) set -- --jobs 2 --by type ;;
	esac
	PATH="$tmp/read-probe:$PATH" SURVEY_REAL_GREP="$real_grep" \
		SURVEY_REAL_FIND="$real_find" SURVEY_PROBE_LOG="$tmp/hist-types.jsonl" SURVEY_PROBE_READS="$tmp/reads" \
		"$survey" codex "$@" "$tmp/hist-types.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "invalid --by $invalid exits before output" "2 0" "$? $(wc -c <"$tmp/out" | tr -d ' ')"
done
check "invalid --by arguments leave the log unread" "" "$(cat "$tmp/reads")"

mkdir -p "$tmp/home-unused/sessions"
cp "$tmp/codex/2026/11/01/rollout.jsonl" "$tmp/home-unused/sessions/"
check "codex default root" "1 response_item:function_call_output
Read 1 logs, 3 records, 1 skipped lines" \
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
Read 1 logs, 2 records, 0 skipped lines
WANT
)" "$("$survey" claude "$tmp/claude.jsonl" 2>&1)"

printf '%s\n' '{"type":"assistant","message":{"usage":{"input_tokens":1,"cache_creation_input_tokens":2},"content":[{"type":"text"}]}}' \
	'{"type":"assistant","message":{"usage":{"input_tokens":1},"content":[{"type":"text"}]}}' \
	'{"type":"assistant","message":{"content":[{"type":"text"}]}}' \
	'{"type":"user","message":{"content":"hi"}}' >"$tmp/usage.jsonl"
check "claude --field" "1 of 2 assistant:text
Read 1 logs, 4 records, 0 skipped lines" \
	"$("$survey" claude --field message.usage.cache_creation_input_tokens "$tmp/usage.jsonl" 2>&1)"
check "top-level --field counts every kind" "$(printf '%s\n' '0 of 3 assistant:text' '0 of 1 user' 'Read 1 logs, 4 records, 0 skipped lines')" \
	"$("$survey" claude --field .isMeta "$tmp/usage.jsonl" 2>&1)"

"$survey" claude --field 'a[0]' "$tmp/usage.jsonl" >/dev/null 2>&1
check "an array step in --field exits 2" 2 $?

"$survey" codex "$tmp/empty-missing" >/dev/null 2>"$tmp/err"
code=$?
check "no logs" "1 log-survey: no .jsonl logs under: $tmp/empty-missing" "$code $(cat "$tmp/err")"

"$survey" gemini >/dev/null 2>&1
check "unknown agent exits 2" 2 $?

# Distinct kinds make it visible which logs were selected.
mkdir "$tmp/recent"
tie_first=$tmp/recent/$'a tie\nlog.jsonl'
printf '%s\n' '{"type":"response_item"}' >"$tmp/recent/z-new.jsonl"
printf '%s\n' '{"type":"event_msg"}' >"$tie_first"
printf '%s\n' '{"type":"session_meta"}' >"$tmp/recent/b.jsonl"
printf '%s\n' '{"type":"turn_context"}' >"$tmp/recent/0-old.jsonl"
touch -t 202601010000 "$tmp/recent/0-old.jsonl"
touch -t 202601020000 "$tie_first" "$tmp/recent/b.jsonl"
touch -t 202601030000 "$tmp/recent/z-new.jsonl"
check "--recent chooses newest and breaks ties by path" "$(printf '%s\n' '1 of 1 event_msg' '1 of 1 response_item' 'Read 2 logs, 2 records, 0 skipped lines')" \
	"$("$survey" codex --recent 02 --field type "$tmp/recent" 2>&1)"
check "--recent accepts more than the available logs" "$(printf '%s\n' '1 event_msg' '1 response_item' '1 session_meta' '1 turn_context' 'Read 4 logs, 4 records, 0 skipped lines')" \
	"$("$survey" codex --grep . --recent 999999999999999999999999999999 "$tmp/recent" 2>&1)"

# --recent rejects invalid invocations before it reads any logs.
for value in missing '' 0 000 -1 abc 1.5 +1; do
	set -- --recent
	if [ "$value" != missing ]; then
		set -- "$@" "$value" "$tmp/codex"
	fi
	"$survey" codex "$@" >"$tmp/out" 2>"$tmp/err"
	check "--recent rejects '$value'" 2 "$?"
	check "invalid --recent '$value' leaves stdout empty" "" "$(cat "$tmp/out")"
done

# Totals include all selected files and count each line before mode filters.
mkdir "$tmp/accounting"
printf '%s' '{"type":"event_msg"}' >"$tmp/accounting/first.jsonl"
printf '%s\n' '{"type":"session_meta"}' 'not json' '[]' 'null' '"text"' '42' 'true' '' \
	>"$tmp/accounting/second.jsonl"
: >"$tmp/accounting/empty.jsonl"
totals='Read 3 logs, 2 records, 7 skipped lines'
set -- "$tmp/accounting/first.jsonl" "$tmp/accounting/second.jsonl" "$tmp/accounting/empty.jsonl"
check "default accounts for all lines and unterminated records" \
	"$(printf '%s\n' '1 event_msg' '    1 type:string' '1 session_meta' '    1 type:string' "$totals")" \
	"$("$survey" codex "$@" 2>&1)"
check "--grep accounts for raw lines before matching" \
	"$(printf '%s\n' '1 session_meta' "$totals")" \
	"$("$survey" codex --grep 'session_meta|not json|true' "$@" 2>&1)"
check "--field accounts for records without the field parent" \
	"$(printf '%s\n' "$totals")" \
	"$("$survey" codex --field payload.type "$@" 2>&1)"

# Kind and mode filters still report the logs selected by --recent.
for mode in default grep field; do
	set --
	case $mode in
	grep) set -- --grep response_item ;;
	field) set -- --field type ;;
	esac
	check "$mode --recent and --kind with no results" "Read 1 logs, 1 records, 0 skipped lines" \
		"$("$survey" codex --recent 1 --kind '^session_meta$' "$@" "$tmp/recent" 2>&1)"
done
check "--grep with no raw matches" "Read 1 logs, 1 records, 0 skipped lines" \
	"$("$survey" codex --recent 1 --grep '^no-match$' "$tmp/recent" 2>&1)"
check "repeated --grep keeps an empty group when filtering recent logs by kind" "$(cat <<'WANT'
--grep 1
--grep 2
1 response_item
Read 2 logs, 2 records, 0 skipped lines
WANT
)" "$("$survey" codex --grep '^no-match$' --grep 'response_item|event_msg' \
	--recent 2 --kind '^response_item$' "$tmp/recent" 2>&1)"
"$survey" codex --recent 1 "$tmp/empty-missing" >"$tmp/out" 2>"$tmp/err"
check "--recent with no discovered logs" "1 log-survey: no .jsonl logs under: $tmp/empty-missing" \
	"$? $(cat "$tmp/err")"
check "--recent without logs leaves stdout empty" "" "$(cat "$tmp/out")"

"$survey" codex --recent 1 --where true "$tmp/recent" >"$tmp/out" 2>"$tmp/err"
check "--recent with --where exits 2" 2 "$?"
check "--recent with --where leaves stdout empty" "" "$(cat "$tmp/out")"

: >"$tmp/reads"
PATH="$tmp/read-probe:$PATH" SURVEY_REAL_GREP="$real_grep" \
	SURVEY_PROBE_LOG="$tmp/codex/2026/11/01/rollout.jsonl" SURVEY_PROBE_READS="$tmp/reads" \
	"$survey" codex --grep function_call --grep '[' "$tmp/codex" >"$tmp/out" 2>"$tmp/err"
check "invalid second --grep exits 2 with a fixed diagnostic" "2 log-survey: invalid grep pattern" "$? $(cat "$tmp/err")"
check "invalid second --grep leaves stdout empty" "" "$(cat "$tmp/out")"
check "invalid second --grep does not read the selected log" "" "$(cat "$tmp/reads")"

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
Read 1 logs, 2 records, 0 skipped lines
WANT
)" "$("$survey" claude "$tmp/paths.jsonl" 2>&1)"
printf '%s\n' '{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/synthetic/a":1,"/synthetic/b":2}}}' \
	'{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/synthetic/c":3}}}' >"$tmp/collapsed.jsonl"
check "collapsed path counted across records" "$(cat <<'WANT'
2 file-history-snapshot
    2 snapshot.trackedFileBackups.{?}:number
    2 type:string
Read 1 logs, 2 records, 0 skipped lines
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
Read 1 logs, 6 records, 0 skipped lines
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
Read 1 logs, 6 records, 0 skipped lines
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
Read 1 logs, 1 records, 0 skipped lines
WANT
)" "$(LOG_SURVEY_VOCAB="$tmp/override.vocab" "$survey" codex "$tmp/override.jsonl" 2>&1)"
check "default vocabulary masks fixture tokens" "$(cat <<'WANT'
1 <unlisted>
    1 timestamp:string
    1 type:string
    1 {?}:number
Read 1 logs, 1 records, 0 skipped lines
WANT
)" "$("$survey" codex "$tmp/override.jsonl" 2>&1)"

# --kind matches the rendered label in every existing mode.
check "default --kind matches rendered label" "$(cat <<'WANT'
1 <unlisted>
    1 timestamp:string
    1 type:string
    1 {?}:number
Read 1 logs, 1 records, 0 skipped lines
WANT
)" "$("$survey" codex --kind '^<unlisted>$' "$tmp/override.jsonl" 2>&1)"
check "--kind and --grep match rendered label" "1 <unlisted>
Read 1 logs, 1 records, 0 skipped lines" \
	"$("$survey" codex --grep fixture_kind --kind '^<unlisted>$' "$tmp/override.jsonl" 2>&1)"
check "--kind and --field match rendered label" "1 of 1 <unlisted>
Read 1 logs, 1 records, 0 skipped lines" \
	"$("$survey" codex --kind '^<unlisted>$' --field timestamp "$tmp/override.jsonl" 2>&1)"
check "default --kind cannot match raw kind" "Read 1 logs, 1 records, 0 skipped lines" \
	"$("$survey" codex --kind fixture_kind "$tmp/override.jsonl" 2>&1)"
check "--grep --kind cannot match raw kind" "Read 1 logs, 1 records, 0 skipped lines" \
	"$("$survey" codex --kind fixture_kind --grep fixture_kind "$tmp/override.jsonl" 2>&1)"
check "--field --kind cannot match raw kind" "Read 1 logs, 1 records, 0 skipped lines" \
	"$("$survey" codex --field timestamp --kind fixture_kind "$tmp/override.jsonl" 2>&1)"

# Inspect both streams for synthetic log text, including reader diagnostics.
cat >"$tmp/sentinels.jsonl" <<'LOG'
{"type":"SENTINEL_KIND","SENTINEL_KEY":"SENTINEL_VALUE","payload":{"type":"SENTINEL_PAYLOAD","item":{"type":"SENTINEL_ITEM"}}}
SENTINEL_MALFORMED
LOG
mkdir "$tmp/bin"
cat >"$tmp/bin/grep" <<'SH'
#!/bin/sh
if [ "$4" = /dev/null ]; then
	exec "$SURVEY_REAL_GREP" "$@"
fi
printf '%s\n' '{"type":"session_meta","payload":{},"timestamp":"SENTINEL_PARTIAL"}'
printf '%s\n' 'SENTINEL_READ_ERROR' >&2
exit 2
SH
chmod +x "$tmp/bin/grep"
for mode in default grep repeated-grep field; do
	set --
	case $mode in
	grep) set -- --grep SENTINEL ;;
	repeated-grep) set -- --grep SENTINEL --grep 'KIND|MALFORMED' ;;
	field) set -- --field type ;;
	esac
	"$survey" codex "$@" "$tmp/sentinels.jsonl" >"$tmp/out" 2>"$tmp/err"
	check "$mode exits successfully" 0 "$?"
	check "$mode does not expose raw log text" "" "$(grep -h SENTINEL "$tmp/out" "$tmp/err")"
	check "$mode skips malformed records silently" "" "$(cat "$tmp/err")"
	PATH="$tmp/bin:$PATH" SURVEY_REAL_GREP="$real_grep" "$survey" codex "$@" "$tmp/sentinels.jsonl" >"$tmp/out" 2>"$tmp/err"
	code=$?
	check "$mode read failure has fixed diagnostic" "1 log-survey: could not read logs" "$code $(cat "$tmp/err")"
	check "$mode read failure has empty stdout" "" "$(cat "$tmp/out")"
done

# Codex stores older rollouts zstd-compressed as .jsonl.zst. Every mode reads
# a compressed log like its plain copy.
mkdir -p "$tmp/zst/plain" "$tmp/zst/compressed" "$tmp/zst/both" "$tmp/zst/corrupt"
cp "$tmp/codex/2026/11/01/rollout.jsonl" "$tmp/zst/plain/rollout.jsonl"
zstd -q "$tmp/zst/plain/rollout.jsonl" -o "$tmp/zst/compressed/rollout.jsonl.zst"
for args in '' '--grep exec' '--field type' '--by .payload.type' '--where .type=="response_item"' \
	'--log length>2'; do
	want=$("$survey" codex $args "$tmp/zst/plain" 2>&1)
	check "compressed ${args:-default} reads like plain" "$want" "$("$survey" codex $args "$tmp/zst/compressed" 2>&1)"
done
check "compressed default reads the log" "Read 1 logs, 3 records, 1 skipped lines" \
	"$("$survey" codex "$tmp/zst/compressed" 2>&1 | tail -1)"

# A compressed log whose plain copy is also selected is read once.
cp "$tmp/zst/plain/rollout.jsonl" "$tmp/zst/compressed/rollout.jsonl.zst" "$tmp/zst/both/"
check "plain and compressed copies read once" "Read 1 logs, 3 records, 1 skipped lines" \
	"$("$survey" codex "$tmp/zst/both" 2>&1 | tail -1)"
check "plain and compressed copies read once under --log" "--log 1
1 of 1 logs (false 0, null 0, other 0, error 0)" \
	"$("$survey" codex --log true "$tmp/zst/both" 2>&1)"

# Without zstd a pass that selects a compressed log exits 2 before reading.
# The PATH mirrors the system tool dirs minus zstd, which some hosts (Ubuntu)
# install in /usr/bin.
mkdir "$tmp/nozstd"
for tool in jq python3; do
	ln -s "$(command -v "$tool")" "$tmp/nozstd/$tool"
done
for tool in /usr/bin/* /bin/*; do
	name=${tool##*/}
	case $name in *zstd*) continue ;; esac
	[ -e "$tmp/nozstd/$name" ] || ln -s "$tool" "$tmp/nozstd/$name"
done
for args in '' '--log true'; do
	PATH="$tmp/nozstd" "$survey" codex $args "$tmp/zst/compressed" >"$tmp/out" 2>"$tmp/err"
	check "${args:-default} without zstd exits 2" "2 log-survey: .zst logs require zstd" "$? $(cat "$tmp/err")"
	check "${args:-default} without zstd has empty stdout" "" "$(cat "$tmp/out")"
done

# A compressed log that fails to decompress fails the pass.
printf 'SENTINEL_NOT_ZSTD\n' >"$tmp/zst/corrupt/rollout.jsonl.zst"
for args in '' '--log true'; do
	"$survey" codex $args "$tmp/zst/corrupt" >"$tmp/out" 2>"$tmp/err"
	check "${args:-default} corrupt compressed log fails" "1 log-survey: could not read logs" "$? $(cat "$tmp/err")"
	check "${args:-default} corrupt compressed log has empty stdout" "" "$(cat "$tmp/out")"
done

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey.sh"
exit $((failures > 0))
