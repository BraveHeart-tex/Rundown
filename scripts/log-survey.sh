#!/usr/bin/env bash
# Survey session logs by shape. See docs/log-formats.md for the output contract.
set -uo pipefail

usage() {
	echo "usage: scripts/log-survey.sh <codex|claude> [--kind <ERE>] [--grep <ERE> | --field <path> | --where <jq filter> ...] [dir|file ...]" >&2
	exit 2
}

[ $# -ge 1 ] || usage
agent=$1
shift
case $agent in
codex) default=${CODEX_HOME:-$HOME/.codex}/sessions ;;
claude) default=$HOME/.claude/projects ;;
*) usage ;;
esac

mode=shape
pattern=
field=
filters=()
filter_kind=false
kind_pattern=
while [ $# -gt 0 ]; do
	case $1 in
	--kind)
		[ $# -ge 2 ] && [ "$filter_kind" = false ] || usage
		filter_kind=true
		kind_pattern=$2
		[[ '' =~ $kind_pattern ]]
		[ $? -ne 2 ] || usage
		;;
	--grep)
		[ $# -ge 2 ] && [ "$mode" = shape ] || usage
		mode=grep
		pattern=$2
		;;
	--field)
		[ $# -ge 2 ] && [ "$mode" = shape ] || usage
		mode=field
		field=${2#.}
		[[ $field =~ ^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$ ]] || usage
		;;
	--where)
		[ $# -ge 2 ] && { [ "$mode" = shape ] || [ "$mode" = where ]; } || usage
		mode=where
		filters+=("$2")
		;;
	-*) usage ;;
	*) break ;;
	esac
	shift 2
done

worker_dir=$(cd "$(dirname -- "$0")" && pwd)/log-survey
query=$worker_dir/records.jq
vocab_file=${LOG_SURVEY_VOCAB-$worker_dir/vocabulary}
source "$worker_dir/where.sh"

if [ "$mode" = where ]; then
	for setting in LOG_SURVEY_CPU_SECONDS LOG_SURVEY_MEMORY_MB LOG_SURVEY_WALL_SECONDS; do
		if [[ ${!setting+x} && ! ${!setting} =~ ^0*[1-9][0-9]*$ ]]; then
			echo "log-survey: invalid $setting" >&2
			exit 2
		fi
	done
	if ! command -v python3 >/dev/null; then
		echo 'log-survey: predicate supervision requires python3' >&2
		exit 2
	fi
	survey_tmp=$(mktemp -d) || exit 1
	trap 'rm -rf -- "$survey_tmp"' EXIT
	mkdir "$survey_tmp/home" "$survey_tmp/lib" || exit 1
	where_preflight 2>/dev/null
	case $? in
	0) ;;
	2) echo 'log-survey: unsupported jq builtin inventory' >&2; exit 2 ;;
	*) echo 'log-survey: invalid jq filter' >&2; exit 2 ;;
	esac
	jq_command=isolated_jq
else
	jq_command=jq
fi

if ! vocab=$("$jq_command" -nc --arg mode vocabulary --arg agent "$agent" \
	--rawfile vocabulary "$vocab_file" -f "$query" 2>/dev/null); then
	echo 'log-survey: invalid vocabulary' >&2
	exit 2
fi

[ $# -eq 0 ] && set -- "$default"
if [ "$mode" = where ]; then
	python3 "$worker_dir/supervise.py" "$survey_tmp" "$survey_jq" "$agent" "$vocab" \
		"$filter_kind" "$kind_pattern" "${#filters[@]}" "$@"
	exit $?
fi

files=()
while IFS= read -r -d '' file; do
	files+=("$file")
done < <(find "$@" -type f -name '*.jsonl' -print0 2>/dev/null)
if [ -z "${files[0]:-}" ]; then
	echo "log-survey: no .jsonl logs under: $*" >&2
	exit 1
fi

read_lines() {
	if [ "$mode" = grep ]; then
		printf '%s\0' "${files[@]}" | xargs -0 sh -c '
			pattern=$1
			shift
			grep -haE -- "$pattern" "$@"
			case $? in
			0|1) exit 0 ;;
			*) exit 1 ;;
			esac
		' sh "$pattern"
	else
		printf '%s\0' "${files[@]}" | xargs -0 cat --
	fi
}

if ! result=$(read_lines 2>/dev/null | jq -Rnr --arg mode "$mode" --arg agent "$agent" \
	--arg field "$field" --argjson vocab "$vocab" -f "$query" 2>/dev/null); then
	echo 'log-survey: could not read logs' >&2
	exit 1
fi

[ -n "$result" ] || exit 0
if [ "$filter_kind" = false ]; then
	printf '%s\n' "$result"
else
	# Each group starts with a count and ends with indented field paths.
	matches=false
	while IFS= read -r line; do
		if [[ $line != ' '* ]]; then
			matches=false
			if [[ ${line##* } =~ $kind_pattern ]]; then
				matches=true
			fi
		fi
		if [ "$matches" = true ]; then
			printf '%s\n' "$line"
		fi
	done <<< "$result"
fi
