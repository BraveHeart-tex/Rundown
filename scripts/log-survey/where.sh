# Record predicates. The runner processes kinds and units, and jq workers
# receive individual records or blocks with no caller or runner environment.
isolated_jq() {
	env -i HOME="$survey_tmp/home" LC_ALL=C TZ=UTC0 "$survey_jq" -L "$survey_tmp/lib" "$@"
}

where_preflight() {
	local inventory filter i
	survey_jq=$(type -P jq) || return 2
	[[ $survey_jq = /* ]] || survey_jq=$PWD/$survey_jq
	inventory=$(isolated_jq -nr 'builtins | sort[]') || return 2
	[ "$inventory" = "$(<"$worker_dir/builtins.jq-1.7.1")" ] || return 2

	for filter in "${filters[@]}"; do
		if ! isolated_jq -Rse -f "$worker_dir/predicate-source.jq" <<< "$filter" >/dev/null; then
			return 1
		fi
	done

	{
		# Read trusted fragments directly. Only the caller expression occupies
		# the balanced parentheses, and generated names are reserved.
		# Save trusted I/O before shadowing it in caller filters.
		printf '%s\n' 'def _survey_inputs: inputs;' \
			'def _survey_finish: $_survey_completion | stderr | empty;' \
			"$(<"$worker_dir/predicate-builtins.jq")"
		if [ -n "$block" ]; then
			printf '%s\n' "$(<"$worker_dir/block-text.jq")"
			printf 'def text: _survey_block_text("%s");\n' "$agent"
		fi
		# A log predicate receives the filename id as a private parameter, and
		# a linked one also its linked logs. Without --link the link names stay
		# unbound, so a filter using them fails to compile.
		local params= args= call
		if [ -n "${link:-}" ]; then
			printf '%s\n' "$(<"$worker_dir/link.jq")"
			params='($file_id; $parent; $children; $meta)'
			args='($_survey_id; $_survey_parent; $_survey_children; $_survey_meta)'
		elif [ "$mode" = log ]; then
			params='($file_id)'
			args='($_survey_id)'
		fi
		for i in "${!filters[@]}"; do
			printf 'def _survey_filter_%d%s: null as $ARGS | null as $ENV | (\n%s\n);\n' \
				"$i" "$params" "${filters[$i]}"
		done
		printf '%s\n' "$(<"$worker_dir/classify.jq")"
		if [ -n "${link:-}" ]; then
			# A unit over the linked-set cap carries no logs and counts as error.
			printf '%s' '(_survey_inputs | .id as $_survey_id | (.over == true) as $_survey_over' \
				' | _survey_linked("parent") as $_survey_parent' \
				' | _survey_linked("children") as $_survey_children' \
				' | _survey_meta as $_survey_meta | .lines // [] | _survey_records | ('
			printf '\n'
		elif [ "$mode" = log ]; then
			# Each unit holds a log's raw lines. The array keeps file order.
			printf '(_survey_inputs | .id as $_survey_id | [.lines[] | try fromjson catch empty | select(type == "object")] | (\n'
		else
			printf '(_survey_inputs | (\n'
		fi
		for i in "${!filters[@]}"; do
			[ "$i" -eq 0 ] || printf ',\n'
			call=$(printf '_survey_filter_%d%s' "$i" "$args")
			if [ -n "${link:-}" ]; then
				call="if \$_survey_over then error(\"linked set over limit\") else $call end"
			fi
			printf 'classify(%s)' "$call"
		done
		printf '\n)), _survey_finish\n'
	} >"$survey_tmp/worker.jq"
	isolated_jq -c -f "$survey_tmp/worker.jq" --arg _survey_completion '' </dev/null >/dev/null || return 1
}

selected_units() {
	local kind unit histogram
	while IFS=$'\t' read -r kind unit histogram; do
		if [ "$filter_kind" = false ] || [[ $kind =~ $kind_pattern ]]; then
			printf '%s\n' "${histogram:-$kind}" >&3 || return 1
			printf '%s\n' "$unit" || return 1
		fi
	done
}

matching_lines() {
	local pattern=$1
	shift
	printf '%s\0' "$@" | read_matching_lines "$pattern"
}

read_matching_lines() {
	# grep keeps a final unterminated line separate from the next file's first
	# line. Each compressed log is decompressed through its own grep.
	xargs -0 bash -c '
		pattern=$1
		shift
		plain=()
		for path; do
			case $path in
			*.zst)
				zstd -dcq -- "$path" | grep -aE -- "$pattern"
				status=("${PIPESTATUS[@]}")
				[ "${status[0]}" -eq 0 ] && [ "${status[1]}" -le 1 ] || exit 1
				;;
			*) plain+=("$path") ;;
			esac
		done
		[ -n "${plain[0]+set}" ] || exit 0
		grep -haE -- "$pattern" "${plain[@]}"
		case $? in
		0|1) exit 0 ;;
		*) exit 1 ;;
		esac
	' bash "$1"
}

# log_paths prints the logs under the given paths, NUL-delimited and sorted:
# *.jsonl and zstd-compressed *.jsonl.zst, leaving out a compressed log whose
# plain copy is also listed. In the C locale a plain copy sorts just before it.
log_paths() {
	local path previous=
	find "$@" -type f \( -name '*.jsonl' -o -name '*.jsonl.zst' \) -print0 2>/dev/null |
		LC_ALL=C sort -z |
		while IFS= read -r -d '' path; do
			[ "$path" = "$previous.zst" ] || printf '%s\0' "$path"
			previous=$path
		done
}

# cat_logs writes each log's content in order, decompressing .zst logs.
cat_logs() {
	local path
	for path; do
		case $path in
		*.zst) zstd -dcq -- "$path" || return 1 ;;
		*) cat -- "$path" || return 1 ;;
		esac
	done
}
