#!/usr/bin/env bash
# Usage: scripts/log-survey.sh <codex|claude> [--grep <ERE> | --field <path>] [dir|file ...]
#
# Surveys session logs by shape, never by content, to check a log-format claim against
# real logs before writing it into an issue, a reader or docs/log-formats.md.
#
# Default: each record kind with its count, then each field path with its JSON type and
# the number of records carrying it. Array indexes collapse to [].
#   codex kind:  type:payload.type[:payload.item.type]   e.g. event_msg:item_completed:McpToolCall
#   claude kind: type[:subtype][:content block types]    e.g. user:tool_result
# --grep: count, per record kind, the records whose raw line matches the ERE, such as
#   --grep 'Process exited with code [1-9]'. Prints counts only.
# --field: for each record kind with the path's parent object, how many of those records
#   carry the field, as `<with> of <records> <kind>`, such as
#   --field message.usage.cache_creation_input_tokens. Object keys only, no array steps.
#
# Paths default to $CODEX_HOME/sessions (else ~/.codex/sessions) for codex and
# ~/.claude/projects for claude. Lines that are not JSON objects are ignored. A full
# Claude Code history can take minutes; pass a project directory or a few logs.
set -uo pipefail

usage() {
	echo "usage: scripts/log-survey.sh <codex|claude> [--grep <ERE> | --field <path>] [dir|file ...]" >&2
	exit 2
}

[ $# -ge 1 ] || usage
agent=$1
shift
case $agent in
codex)
	default=${CODEX_HOME:-$HOME/.codex}/sessions
	kind='.type + (if (.payload|type) == "object" and (.payload.type|type) == "string" then ":" + .payload.type else "" end)
		+ (if (.payload|type) == "object" and (.payload.item|type) == "object" and (.payload.item.type|type) == "string" then ":" + .payload.item.type else "" end)'
	;;
claude)
	default=$HOME/.claude/projects
	kind='(.type // "?") + (if (.subtype|type) == "string" then ":" + .subtype else "" end)
		+ (if (.message|type) == "object" and (.message.content|type) == "array"
			then ":" + ([.message.content[] | objects | .type // "?"] | unique | join("+")) else "" end)'
	;;
*) usage ;;
esac

pattern=
field=
case ${1:-} in
--grep)
	[ $# -ge 2 ] || usage
	pattern=$2
	shift 2
	;;
--field)
	[ $# -ge 2 ] || usage
	field=${2#.}
	[[ $field =~ ^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$ ]] || usage
	shift 2
	;;
esac
[ $# -eq 0 ] && set -- "$default"

files=$(find "$@" -type f -name '*.jsonl' 2>/dev/null)
if [ -z "$files" ]; then
	echo "log-survey: no .jsonl logs under: $*" >&2
	exit 1
fi

read_lines() {
	if [ -n "$pattern" ]; then
		printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 grep -hE -- "$pattern"
	else
		printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 cat
	fi
}

if [ -n "$pattern" ]; then
	read_lines | jq -Rnr "
		[inputs | fromjson? | objects | ($kind)]
		| group_by(.) | sort_by(-length) | .[] | \"\(length) \(.[0])\""
	exit 0
fi

if [ -n "$field" ]; then
	read_lines | jq -Rnr --arg f "$field" "
		(\$f | split(\".\")) as \$p
		| [inputs | fromjson? | objects
			| (try getpath(\$p[:-1]) catch null) as \$o
			| select((\$o | type) == \"object\")
			| {k: ($kind), has: (\$o | has(\$p[-1]))}]
		| group_by(.k) | sort_by(-length) | .[]
		| \"\([.[] | select(.has)] | length) of \(length) \(.[0].k)\""
	exit 0
fi

read_lines | jq -Rnr "
	[inputs | fromjson? | objects
		| {k: ($kind),
		   p: [paths(scalars) as \$p
			| (\$p | map(if type == \"number\" then \"[]\" else . end) | join(\".\") | gsub(\"\\\\.\\\\[\\\\]\"; \"[]\"))
			  + \":\" + (getpath(\$p) | type)] | unique}]
	| group_by(.k) | sort_by(-length) | .[]
	| \"\(length) \(.[0].k)\",
	  ([.[].p[]] | group_by(.) | sort_by(-length) | .[] | \"    \(length) \(.[0])\")"
