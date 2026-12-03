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
		for i in "${!filters[@]}"; do
			printf 'def _survey_filter_%d: null as $ARGS | null as $ENV | (\n%s\n);\n' \
				"$i" "${filters[$i]}"
		done
		printf '%s\n' "$(<"$worker_dir/classify.jq")"
		printf '(_survey_inputs | (\n'
		for i in "${!filters[@]}"; do
			[ "$i" -eq 0 ] || printf ',\n'
			printf 'classify(_survey_filter_%d)' "$i"
		done
		printf '\n)), _survey_finish\n'
	} >"$survey_tmp/worker.jq"
	isolated_jq -c -f "$survey_tmp/worker.jq" --arg _survey_completion '' </dev/null >/dev/null || return 1
}

selected_units() {
	local kind unit
	while IFS=$'\t' read -r kind unit; do
		if [ "$filter_kind" = false ] || [[ $kind =~ $kind_pattern ]]; then
			printf '%s\n' "$kind" >&3 || return 1
			printf '%s\n' "$unit" || return 1
		fi
	done
}
