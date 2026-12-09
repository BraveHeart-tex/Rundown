#!/usr/bin/env bash
# Behavioral tests for cross-log joins (--link) under whole-log predicates.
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

# run <name> <want status> <want stdout> <survey args ...> checks one pass:
# its status, its stdout, an empty stderr and no log value in either stream.
run() {
	local name=$1 status=$2 want=$3
	shift 3
	"$survey" "$@" >"$tmp/out" 2>"$tmp/err"
	check "$name exits $status" "$status" "$?"
	check "$name output" "$want" "$(cat "$tmp/out")"
	check "$name leaves stderr empty" "" "$(cat "$tmp/err")"
	no_values "$name"
}

# session_meta <payload fields> writes a Codex first session_meta with a sentinel value.
session_meta() {
	printf '{"type":"session_meta","payload":{%s},"text":"SENTINEL_TEXT"}\n' "$1"
}

# Codex links: one main session and one thread naming it by each link field.
mkdir "$tmp/kinds"
session_meta '"id":"SENTINEL-main","session_id":"SENTINEL-main"' >"$tmp/kinds/main.jsonl"
session_meta '"id":"SENTINEL-thread","parent_thread_id":"SENTINEL-main","session_id":"SENTINEL-main","forked_from_id":"SENTINEL-main"' \
	>"$tmp/kinds/thread.jsonl"
for link in parent root fork; do
	run "--link $link" 0 "--log 1
1 of 2 logs (false 1, null 0, other 0, error 0)
--log 2
2 of 2 logs (false 0, null 0, other 0, error 0)
--link $link
1 links (unresolved 0, ambiguous 0)" \
		codex --link "$link" --log '$parent|length == 1' --log '$meta == null' "$tmp/kinds"
done

# A link binds every log it names, ignores self-links and counts the rest.
mkdir "$tmp/edges"
session_meta '"id":"SENTINEL-orphan","parent_thread_id":"SENTINEL-gone"' >"$tmp/edges/orphan.jsonl"
session_meta '"id":"SENTINEL-dup"' >"$tmp/edges/dup-1.jsonl"
session_meta '"id":"SENTINEL-dup"' >"$tmp/edges/dup-2.jsonl"
session_meta '"id":"SENTINEL-child","parent_thread_id":"SENTINEL-dup"' >"$tmp/edges/child.jsonl"
session_meta '"id":"SENTINEL-self","parent_thread_id":"SENTINEL-self"' >"$tmp/edges/self.jsonl"
run "edge links" 0 "--log 1
5 of 5 logs (false 0, null 0, other 0, error 0)
--log 2
5 of 5 logs (false 0, null 0, other 0, error 0)
--link parent
2 links (unresolved 1, ambiguous 1)" \
	codex --link parent \
	--log '{"SENTINEL-orphan":0,"SENTINEL-dup":0,"SENTINEL-child":2,"SENTINEL-self":0}[.[0].payload.id] == ($parent|length)' \
	--log '{"SENTINEL-orphan":0,"SENTINEL-dup":1,"SENTINEL-child":0,"SENTINEL-self":0}[.[0].payload.id] == ($children|length)' \
	"$tmp/edges"

# $children holds the other logs naming a log, never the log itself.
mkdir "$tmp/root"
session_meta '"id":"SENTINEL-root","session_id":"SENTINEL-root"' >"$tmp/root/root.jsonl"
session_meta '"id":"SENTINEL-t1","session_id":"SENTINEL-root"' >"$tmp/root/t1.jsonl"
session_meta '"id":"SENTINEL-t2","session_id":"SENTINEL-root"' >"$tmp/root/t2.jsonl"
run "root children" 0 "--log 1
1 of 3 logs (false 2, null 0, other 0, error 0)
--link root
2 links (unresolved 0, ambiguous 0)" \
	codex --link root --log '$children|length == 2' "$tmp/root"

# Claude Code main links bind the main log and the subagent's meta file.
mkdir -p "$tmp/claude/project/main-1/subagents" "$tmp/claude/project/main-2/subagents"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"SENTINEL-tool","name":"Agent"}]}}' \
	>"$tmp/claude/project/main-1.jsonl"
printf '%s\n' '{"type":"user","isSidechain":true,"message":{"content":"SENTINEL_TEXT"}}' \
	>"$tmp/claude/project/main-1/subagents/agent-a1.jsonl"
printf '%s\n' '{"toolUseId":"SENTINEL-tool","agentType":"SENTINEL_TYPE"}' \
	>"$tmp/claude/project/main-1/subagents/agent-a1.meta.json"
printf '%s\n' '{"type":"user","isSidechain":true,"message":{"content":"SENTINEL_TEXT"}}' \
	>"$tmp/claude/project/main-2/subagents/agent-a2.jsonl"
spawned='$meta.toolUseId as $t | [$parent[0][]? | .message.content[]? | select(.type == "tool_use") | .id] | any(. == $t)'
run "--link main" 0 "--log 1
1 of 3 logs (false 2, null 0, other 0, error 0)
--log 2
2 of 3 logs (false 1, null 0, other 0, error 0)
--log 3
1 of 3 logs (false 2, null 0, other 0, error 0)
--link main
2 links (unresolved 1, ambiguous 0)" \
	claude --link main --log "$spawned" --log '$meta == null' --log '$children|length == 1' "$tmp/claude"

# Linked logs reach workers on stdin, so a parent past the argument limit links.
mkdir "$tmp/large"
{
	session_meta '"id":"SENTINEL-big"'
	awk 'BEGIN { s = sprintf("%1000s", ""); gsub(/ /, "x", s)
		for (i = 0; i < 4200; i++) printf "{\"type\":\"event\",\"text\":\"SENTINEL_%s\"}\n", s }'
} >"$tmp/large/parent.jsonl"
session_meta '"id":"SENTINEL-small","parent_thread_id":"SENTINEL-big"' >"$tmp/large/thread.jsonl"
check "the large parent exceeds 4 MB" true \
	"$([ "$(wc -c <"$tmp/large/parent.jsonl")" -gt 4194304 ] && echo true || echo false)"
run "large parent" 0 "--log 1
1 of 2 logs (false 1, null 0, other 0, error 0)
--link parent
1 links (unresolved 0, ambiguous 0)" \
	codex --link parent --log '$parent|length == 1' "$tmp/large"

# A linked set above the cap counts as error without loading it. The 64 MB
# memory limit bounds every worker's peak; the probe proves the parent is
# read once, for its own unit.
rm -f "$survey_reads"
PATH="$tmp/probes:$PATH" LOG_SURVEY_LINK_MB=1 LOG_SURVEY_MEMORY_MB=64 \
	run "capped link" 0 "--log 1
0 of 2 logs (false 1, null 0, other 0, error 1)
--link parent
1 links (unresolved 0, ambiguous 0)" \
	codex --link parent --log '$parent|length == 1' "$tmp/large"
check "a capped linked log is not loaded" 1 "$(grep -cx "$tmp/large/parent.jsonl" "$survey_reads")"

# Predicates raising or returning linked values reveal only counts.
run "raising linked values" 0 "--log 1
0 of 3 logs (false 0, null 0, other 0, error 3)
--log 2
0 of 3 logs (false 0, null 0, other 0, error 3)
--log 3
0 of 3 logs (false 0, null 0, other 3, error 0)
--link main
2 links (unresolved 1, ambiguous 0)" \
	claude --link main --log '$meta | halt_error' --log 'error($parent)' --log '$children' "$tmp/claude"

# Compressed rollouts join like plain ones, and $file_id reads a .jsonl.zst name.
mkdir "$tmp/compressed"
zstd -q "$tmp/kinds/main.jsonl" -o "$tmp/compressed/rollout-2026-11-01T10-00-00-main.jsonl.zst"
zstd -q "$tmp/kinds/thread.jsonl" -o "$tmp/compressed/rollout-2026-11-01T10-00-01-thread.jsonl.zst"
run "compressed --link parent" 0 "--log 1
1 of 2 logs (false 1, null 0, other 0, error 0)
--log 2
1 of 2 logs (false 1, null 0, other 0, error 0)
--link parent
1 links (unresolved 0, ambiguous 0)" \
	codex --link parent --log '$parent|length == 1' \
	--log '$file_id == "thread" and ($parent[0][0].payload.id | startswith("SENTINEL-main"))' "$tmp/compressed"

# The link budget measures decompressed bytes: a 2.8 MB thread compresses to
# a few kilobytes but still puts its parent's linked set over a 1 MB budget.
mkdir "$tmp/compressed-large"
{
	session_meta '"id":"SENTINEL-big","parent_thread_id":"SENTINEL-main"'
	for _ in $(seq 20000); do
		printf '{"type":"event_msg","payload":{"type":"padding","text":"%s"}}\n' \
			'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'
	done
} | zstd -q -o "$tmp/compressed-large/rollout-2026-11-01T10-00-02-big.jsonl.zst"
cp "$tmp/compressed/rollout-2026-11-01T10-00-00-main.jsonl.zst" "$tmp/compressed-large/"
LOG_SURVEY_LINK_MB=1 "$survey" codex --link parent --log true "$tmp/compressed-large" >"$tmp/out" 2>"$tmp/err"
check "compressed link budget uses decompressed bytes" "--log 1
1 of 2 logs (false 0, null 0, other 0, error 1)
--link parent
1 links (unresolved 0, ambiguous 0)" "$(cat "$tmp/out")"

# Invalid invocations exit 2 with empty stdout before any log is read.
"$survey" codex --link '' --log true "$tmp/kinds" >"$tmp/out" 2>/dev/null
check "an empty --link exits 2" "2 0" "$? $(wc -c <"$tmp/out" | tr -d ' ')"
for args in '--link parent' '--link parent --link root --log true' '--link main --log true' \
	'--link sideways --log true' '--log true --link' '--log $parent' '--log $children' '--log $meta' \
	'--where $parent' '--link parent --where true'; do
	rm -f "$survey_reads"
	PATH="$tmp/probes:$PATH" "$survey" codex $args "$tmp/kinds" >"$tmp/out" 2>/dev/null
	status=$?
	check "codex $args exits 2 with empty stdout and no reads" "2 0 false" \
		"$status $(wc -c <"$tmp/out" | tr -d ' ') $([ -e "$survey_reads" ] && echo true || echo false)"
done
for name in parent root fork; do
	"$survey" claude --link "$name" --log true "$tmp/claude" >"$tmp/out" 2>/dev/null
	check "claude --link $name exits 2" "2 0" "$? $(wc -c <"$tmp/out" | tr -d ' ')"
done
for value in 0 x 1.5; do
	LOG_SURVEY_LINK_MB=$value "$survey" codex --link parent --log true "$tmp/kinds" >"$tmp/out" 2>"$tmp/err"
	check "LOG_SURVEY_LINK_MB=$value exits 2" "2 log-survey: invalid LOG_SURVEY_LINK_MB" "$? $(cat "$tmp/err")"
done

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey-link.sh"
exit $((failures > 0))
