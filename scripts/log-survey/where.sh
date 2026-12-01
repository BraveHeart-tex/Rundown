# Record predicates. The runner processes kinds and units, and jq workers
# receive individual records with no caller or runner environment.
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
		printf '%s\n' "$(<"$worker_dir/predicate-builtins.jq")"
		for i in "${!filters[@]}"; do
			printf 'def _survey_filter_%d: null as $ARGS | null as $ENV | (\n%s\n);\n' \
				"$i" "${filters[$i]}"
		done
		printf '%s\n' "$(<"$worker_dir/classify.jq")"
		for i in "${!filters[@]}"; do
			[ "$i" -eq 0 ] || printf ',\n'
			printf 'classify(_survey_filter_%d)' "$i"
		done
		printf '\n'
	} >"$survey_tmp/worker.jq"
	isolated_jq -c -f "$survey_tmp/worker.jq" </dev/null >/dev/null || return 1
}

selected_records() {
	local kind record
	while IFS=$'\t' read -r kind record; do
		if [ "$filter_kind" = false ] || [[ $kind =~ $kind_pattern ]]; then
			printf '%s\n' "$kind" >&3 || return 1
			printf '%s\n' "$record" || return 1
		fi
	done
}

where_results() {
	local stages
	read_lines | isolated_jq -Rnr --arg mode where --arg agent "$agent" \
		--argjson vocab "$vocab" -f "$query" |
		selected_records 3>"$survey_tmp/units" |
		isolated_jq -cr -f "$survey_tmp/worker.jq" >"$survey_tmp/tokens"
	stages=("${PIPESTATUS[@]}")
	[ "${stages[3]}" -eq 0 ] && [ "${stages[2]}" -eq 0 ] || return 3
	[ "${stages[0]}" -eq 0 ] && [ "${stages[1]}" -eq 0 ] || return 1
	isolated_jq -Rrs --argjson filters "${#filters[@]}" \
		--rawfile units "$survey_tmp/units" -f "$worker_dir/counts.jq" \
		<"$survey_tmp/tokens" || return 3
}
