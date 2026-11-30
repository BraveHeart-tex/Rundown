#!/usr/bin/env bash
# Usage: scripts/fixture-lint.sh [dir|file ...]   (default: internal/cli/testdata)
#
# Rejects session log fixtures that carry personal data copied from real logs: home
# directory paths, email addresses, and source-generated ids (long random call, message
# and request ids, or UUIDs without the padded 0000 group). Fixture ids stay short and
# patterned: call_1, toolu_a, 01a20000-0000-7000-8000-000000000001.
# Prints one "<file>:<line>: <problem>" per hit to stderr and exits 1 when any hit.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 2
[ $# -eq 0 ] && set -- internal/cli/testdata

rules=(
	'home directory path|/Users/|/home/|[A-Za-z]:\\\\Users'
	'email address|[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+\.[A-Za-z]{2,}'
	'generated id|(call|toolu|msg|req|resp|ctco)_[A-Za-z0-9]{12,}'
	'unpadded UUID|[0-9a-fA-F]{8}-([0-9a-fA-F]{4})-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}'
)

status=0
for rule in "${rules[@]}"; do
	name=${rule%%|*}
	pattern=${rule#*|}
	while IFS= read -r hit; do
		[ -z "$hit" ] && continue
		# file:line:match
		match=${hit#*:*:}
		if [ "$name" = "unpadded UUID" ] && [[ $match == ????????-0000-* ]]; then
			continue
		fi
		echo "${hit%:"$match"}: $name ${match}" >&2
		status=1
	done < <(grep -rnoHE "$pattern" "$@" 2>/dev/null)
done
exit $status
