#!/usr/bin/env bash
# Behavioral tests for whole-log predicates (--log) and the filename id.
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

# Each classification fixture picks its outcome from the first record.
mkdir "$tmp/classify"
i=0
for case in '"mode":"value","answer":true' '"mode":"value","answer":false' '"mode":"value","answer":null' \
	'"mode":"value","answer":"s"' '"mode":"none"' '"mode":"two"' '"mode":"partial"'; do
	i=$((i + 1))
	printf '{%s}\nnot JSON\n' "$case" >"$tmp/classify/log-$i.jsonl"
done
: >"$tmp/classify/log-8.jsonl"
"$survey" codex \
	--log '.[0] as $r | if $r.mode == "none" then empty elif $r.mode == "two" then true, true
		elif $r.mode == "partial" then true, error("x") else $r.answer end' \
	--log 'length == 0' "$tmp/classify" >"$tmp/out" 2>"$tmp/err"
check "classification exits 0" 0 "$?"
check "each log is classified once per predicate" "--log 1
1 of 8 logs (false 1, null 2, other 3, error 1)
--log 2
1 of 8 logs (false 7, null 0, other 0, error 0)" "$(cat "$tmp/out")"
check "classification leaves stderr empty" "" "$(cat "$tmp/err")"

# Records keep file order. Malformed and non-object lines are skipped.
cat >"$tmp/order.jsonl" <<'LOG'
{"ordinal":9}
not JSON
[1]
{"ordinal":7}
"text"
{"ordinal":5}

{"ordinal":3}
LOG
check "the array keeps file order and skips non-objects" "--log 1
1 of 1 logs (false 0, null 0, other 0, error 0)" \
	"$("$survey" codex --log '[.[].ordinal] == [9,7,5,3]' --log true "$tmp/order.jsonl" | sed -n 1,2p)"

# A whole-log predicate checks whether usage restarts at the fork marker.
fork='[.[] | select(.type == "marker")] as $m
	| if ($m | length) != 1 then null
	  else ([.[].ordinal] | indices($m[0].target)) as $hit
	  | if ($hit | length) != 1 then null
	    else [.[$hit[0]:][] | select(.type == "usage")] as $u
	    | if ($u | length) == 0 then null
	      else ($u[0].total == $u[0].last)
	        and ([range(1; $u | length) | $u[.].total == $u[.-1].total + $u[.].last] | all)
	      end
	    end
	  end'
mkdir "$tmp/fork"
m='{"type":"marker","target":2}'
t='{"type":"turn","ordinal":2}'
printf '%s\n' '{"type":"usage","total":50,"last":50}' "$m" "$t" \
	'{"type":"usage","total":4,"last":4}' '{"type":"usage","total":10,"last":6}' >"$tmp/fork/reset.jsonl"
printf '%s\n' "$m" "$t" '{"type":"usage","total":4,"last":4}' '{"type":"usage","total":3,"last":1}' >"$tmp/fork/drop.jsonl"
printf '%s\n' "$t" '{"type":"usage","total":4,"last":4}' >"$tmp/fork/no-marker.jsonl"
printf '%s\n' "$m" '{"type":"turn","ordinal":8}' '{"type":"usage","total":4,"last":4}' >"$tmp/fork/unmatched.jsonl"
printf '%s\n' "$m" "$t" "$t" '{"type":"usage","total":4,"last":4}' >"$tmp/fork/duplicate.jsonl"
printf '%s\n' '{"type":"usage","total":4,"last":4}' "$m" "$t" >"$tmp/fork/no-usage.jsonl"
for name in reset:true drop:false no-marker:null unmatched:null duplicate:null no-usage:null; do
	case ${name#*:} in
	true) want="1 of 1 logs (false 0, null 0, other 0, error 0)" ;;
	false) want="0 of 1 logs (false 1, null 0, other 0, error 0)" ;;
	null) want="0 of 1 logs (false 0, null 1, other 0, error 0)" ;;
	esac
	check "fork ${name%:*} is ${name#*:}" "$want" \
		"$("$survey" codex --log "$fork" "$tmp/fork/${name%:*}.jsonl" | sed 1d)"
done

# The filename id stays private to the predicate.
mkdir -p "$tmp/ids/codex" "$tmp/ids/claude/sub"
printf '%s\n' '{"type":"session_meta","payload":{"id":"abc-123"}}' \
	>"$tmp/ids/codex/rollout-2026-11-01T10-00-00-abc-123.jsonl"
printf '%s\n' '{"type":"session_meta","payload":{"id":"abc-123"}}' >"$tmp/ids/codex/rollout.jsonl"
printf '%s\n' '{"sessionId":"main-1"}' >"$tmp/ids/claude/main-1.jsonl"
printf '%s\n' '{"sessionId":"main-1","agentId":"a7"}' >"$tmp/ids/claude/sub/agent-a7.jsonl"
check "codex id matches session_meta and other filenames yield null" "--log 1
1 of 2 logs (false 1, null 0, other 0, error 0)
--log 2
1 of 2 logs (false 1, null 0, other 0, error 0)" \
	"$("$survey" codex --log '$file_id == ([.[] | select(.type == "session_meta").payload.id][0])' \
		--log '$file_id == null' "$tmp/ids/codex")"
check "claude ids are filename stems including the agent prefix" "--log 1
2 of 2 logs (false 0, null 0, other 0, error 0)" \
	"$("$survey" claude --log '$file_id == (if .[0].agentId then "agent-" + .[0].agentId else .[0].sessionId end)' "$tmp/ids/claude")"

# Worker supervision: one read per file, stable order across jobs, counts only.
mkdir "$tmp/jobs"
for n in a b c; do
	printf '{"n":"%s"}\n' "$n" >"$tmp/jobs/$n.jsonl"
done
for jobs in 1 2; do
	rm -f "$survey_reads"
	PATH="$tmp/probes:$PATH" "$survey" codex --log '.[0].n == "a"' --log '.[0].n != "c"' \
		--jobs "$jobs" "$tmp/jobs" >"$tmp/out-$jobs" 2>"$tmp/err"
	check "jobs $jobs reads each log once" "$(printf '%s\n' "$tmp/jobs/"{a,b,c}.jsonl)" \
		"$(grep -v '^--$' "$survey_reads" | sort)"
done
check "jobs 2 matches jobs 1" "0" "$(cmp -s "$tmp/out-1" "$tmp/out-2"; echo $?)"
check "jobs 1 output" "--log 1
1 of 3 logs (false 2, null 0, other 0, error 0)
--log 2
2 of 3 logs (false 1, null 0, other 0, error 0)" "$(cat "$tmp/out-1")"
"$survey" claude --log 'error($file_id)' --log '$file_id' "$tmp/jobs" >"$tmp/out" 2>"$tmp/err"
check "predicates returning or raising the id reveal only counts" "--log 1
0 of 3 logs (false 0, null 0, other 0, error 3)
--log 2
0 of 3 logs (false 0, null 0, other 3, error 0)" "$(cat "$tmp/out")"
check "id predicates leave stderr empty" "" "$(cat "$tmp/err")"

mkdir "$tmp/bin"
real_jq=$(command -v jq)
cat >"$tmp/bin/jq" <<PROBE
#!/bin/sh
for arg; do
	if [ "\$arg" = -ncr ]; then
		cat >/dev/null
		exit 0
	fi
done
exec "$real_jq" "\$@"
PROBE
chmod +x "$tmp/bin/jq"
PATH="$tmp/bin:$PATH" "$survey" codex --log true --jobs 2 "$tmp/jobs" >"$tmp/out" 2>"$tmp/err"
check "an incomplete worker exits 4" 4 "$?"
check "an incomplete worker leaves stdout empty" 0 "$(wc -c <"$tmp/out" | tr -d ' ')"
check "an incomplete worker has a fixed diagnostic" "log-survey: incomplete worker" "$(cat "$tmp/err")"

# Incompatible options fail before any log is read, in either order.
for option in '--kind a' '--where true' '--block text' '--by a' '--grep a' '--field a' '--recent 1'; do
	for order in before after; do
		rm -f "$survey_reads"
		if [ $order = before ]; then
			PATH="$tmp/probes:$PATH" "$survey" codex --log true $option "$tmp/jobs" >"$tmp/out" 2>/dev/null
		else
			PATH="$tmp/probes:$PATH" "$survey" codex $option --log true "$tmp/jobs" >"$tmp/out" 2>/dev/null
		fi
		status=$?
		check "--log with $option ($order) exits 2 with empty stdout and no reads" "2 0 false" \
			"$status $(wc -c <"$tmp/out" | tr -d ' ') $([ -e "$survey_reads" ] && echo true || echo false)"
	done
done

[ "$failures" -eq 0 ] && echo "ok  scripts/test/log-survey-log.sh"
exit $((failures > 0))
