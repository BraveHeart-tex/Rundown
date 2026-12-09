#!/usr/bin/env bash
# Survey session logs by shape. See docs/log-formats.md for the output contract.
set -uo pipefail

usage() {
	echo "usage: scripts/log-survey.sh <codex|claude> [--kind <ERE>] [[--recent <n>] [--grep <ERE> ... | --field <path>] | [--by <path> ...] [--where <jq filter> ... [--block <type>] [--jobs <n>]]] [dir|file ...]
       scripts/log-survey.sh <codex|claude> [--link <name>] --log <jq filter> ... [--jobs <n>] [dir|file ...]" >&2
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
patterns=()
field=
recent=
filters=()
by_paths=()
block=
jobs=
link=
filter_kind=false
kind_pattern=
key_path='^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$'
while [ $# -gt 0 ]; do
	case $1 in
	--kind)
		[ $# -ge 2 ] && [ "$filter_kind" = false ] || usage
		filter_kind=true
		kind_pattern=$2
		[[ '' =~ $kind_pattern ]]
		[ $? -ne 2 ] || usage
		;;
	--recent)
		[ $# -ge 2 ] && [ -z "$recent" ] || usage
		[[ $2 =~ ^0*([1-9][0-9]*)$ ]] || usage
		recent=${BASH_REMATCH[1]}
		;;
	--grep)
		[ $# -ge 2 ] && { [ "$mode" = shape ] || [ "$mode" = grep ]; } || usage
		mode=grep
		patterns+=("$2")
		;;
	--field)
		[ $# -ge 2 ] && [ "$mode" = shape ] || usage
		mode=field
		field=${2#.}
		[[ $field =~ $key_path ]] || usage
		;;
	--by)
		[ $# -ge 2 ] && { [ "$mode" = shape ] || [ "$mode" = where ] || [ "$mode" = by ]; } || usage
		mode=by
		path=${2#.}
		[[ $path =~ $key_path ]] || usage
		by_paths+=("$path")
		;;
	--where)
		[ $# -ge 2 ] && { [ "$mode" = shape ] || [ "$mode" = where ] || [ "$mode" = by ]; } || usage
		[ "$mode" = by ] || mode=where
		filters+=("$2")
		;;
	--log)
		[ $# -ge 2 ] && { [ "$mode" = shape ] || [ "$mode" = log ]; } || usage
		mode=log
		filters+=("$2")
		;;
	--link)
		[ $# -ge 2 ] && [ -z "$link" ] && [ -n "$2" ] || usage
		link=$2
		;;
	--block)
		[ $# -ge 2 ] && [ -z "$block" ] && [ -n "$2" ] || usage
		block=$2
		;;
	--jobs)
		[ $# -ge 2 ] && [ -z "$jobs" ] && [[ $2 =~ ^0*[1-9][0-9]*$ ]] || usage
		jobs=$2
		;;
	-*) usage ;;
	*) break ;;
	esac
	shift 2
done

# Codex links follow first session_meta fields; Claude Code links a subagent to its main log.
case $agent:$link in
*:) ;;
codex:parent|codex:root|codex:fork|claude:main) [ "$mode" = log ] || usage ;;
*) usage ;;
esac
[ "$mode" != log ] || { [ "$filter_kind" = false ] && [ -z "$recent$block" ] || usage; }
[ -z "$jobs$block" ] || [ -n "${filters[0]+set}" ] || usage
by='[]'
if [ "$mode" = by ]; then
	[ -z "$recent" ] && [ -z "${filters[1]+set}" ] || usage
	# Validated keys contain no JSON escapes.
	printf -v by '"%s",' "${by_paths[@]}"
	by="[${by%,}]"
fi

if [ "$mode" = grep ]; then
	for pattern in "${patterns[@]}"; do
		grep -haE -- "$pattern" /dev/null >/dev/null 2>&1
		case $? in
		0|1) ;;
		*) echo 'log-survey: invalid grep pattern' >&2; exit 2 ;;
		esac
	done
fi

worker_dir=$(cd "$(dirname -- "$0")" && pwd)/log-survey
query=$worker_dir/records.jq
vocab_file=${LOG_SURVEY_VOCAB-$worker_dir/vocabulary}
source "$worker_dir/where.sh"

if [ -n "${filters[0]+set}" ]; then
	[ -z "$recent" ] || usage
	for setting in LOG_SURVEY_CPU_SECONDS LOG_SURVEY_MEMORY_MB LOG_SURVEY_WALL_SECONDS LOG_SURVEY_LINK_MB; do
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
if [ -n "${filters[0]+set}" ]; then
	python3 "$worker_dir/supervise.py" "$survey_tmp" "$survey_jq" "$agent" "$vocab" \
		"$filter_kind" "$kind_pattern" "$block" "${#filters[@]}" "${jobs:-1}" "$by" "$mode" "$link" "$@"
	exit $?
fi

files=()
while IFS= read -r -d '' file; do
	files+=("$file")
done < <(log_paths "$@")
if [ -z "${files[0]:-}" ]; then
	echo "log-survey: no .jsonl logs under: $*" >&2
	exit 1
fi
if ! command -v zstd >/dev/null; then
	for file in "${files[@]}"; do
		if [[ $file == *.zst ]]; then
			echo 'log-survey: .zst logs require zstd' >&2
			exit 2
		fi
	done
fi

if [ -n "$recent" ]; then
	if ! command -v python3 >/dev/null; then
		echo 'log-survey: recent selection requires python3' >&2
		exit 2
	fi
	# Sort file indexes so paths with newlines never enter a line-delimited list.
	if ! selected=$(printf '%s\0' "${files[@]}" |
		python3 "$worker_dir/recent.py" "$recent" 2>/dev/null); then
		echo 'log-survey: could not select recent logs' >&2
		exit 1
	fi
	recent_files=()
	while IFS= read -r index; do
		recent_files+=("${files[index]}")
	done <<< "$selected"
	files=("${recent_files[@]}")
fi

report() {
	jq -Rnr --arg mode "$1" --arg agent "$agent" --arg field "$field" \
		--arg logs "${#files[@]}" --argjson vocab "$vocab" -f "$query"
}

survey_pass() {
	if [ "$mode" = grep ]; then
		# Read the selected logs once for all raw ERE matches and unfiltered accounting.
		local index=0 pattern
		snapshot_dir=$(mktemp -d) || return 1
		trap 'rm -rf -- "$snapshot_dir"' EXIT
		matching_lines '' "${files[@]}" >"$snapshot_dir/lines" || return 1
		for pattern in "${patterns[@]}"; do
			index=$((index + 1))
			if [ "${#patterns[@]}" -gt 1 ]; then
				printf '%s\n' "--grep $index"
			fi
			matching_lines "$pattern" "$snapshot_dir/lines" | report grep || return 1
		done
		report tally <"$snapshot_dir/lines"
	else
		matching_lines '' "${files[@]}" | report "$mode"
	fi
}

histogram_pass() {
	matching_lines '' "${files[@]}" |
		jq -Rnr --arg mode by --arg agent "$agent" --argjson vocab "$vocab" \
			--argjson by "$by" -f "$query" |
		selected_units 3>&1 >/dev/null |
		jq -nRr --argjson by "$by" -f "$worker_dir/histogram.jq"
}

pass=survey_pass
[ "$mode" != by ] || pass=histogram_pass
if ! result=$("$pass" 2>/dev/null); then
	echo 'log-survey: could not read logs' >&2
	exit 1
fi

if [ "$mode" = by ]; then
	[ -z "$result" ] || printf '%s\n' "$result"
elif [ "$filter_kind" = false ]; then
	printf '%s\n' "$result"
else
	# Each group starts with a count and ends with indented field paths.
	matches=false
	while IFS= read -r line; do
		if [[ $line == 'Read '* || $line == '--grep '* ]]; then
			printf '%s\n' "$line"
			continue
		fi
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
