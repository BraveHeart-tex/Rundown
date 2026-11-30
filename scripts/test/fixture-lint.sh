#!/usr/bin/env bash
# Behavioral tests for scripts/fixture-lint.sh: each personal-data rule flags its hit
# with file and line, sanitized fixtures pass, and the repository's fixtures pass.
set -uo pipefail

lint=$(cd "$(dirname "$0")/.." && pwd)/fixture-lint.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0

# expect <name> <want exit> <want stderr> <fixture line>
expect() {
	local name=$1 want_code=$2 want_err=$3
	printf '%s\n' '{"type":"session_meta"}' "$4" >"$tmp/log.jsonl"
	"$lint" "$tmp/log.jsonl" >"$tmp/out" 2>"$tmp/err"
	local code=$?
	local want=${want_err//@F/$tmp/log.jsonl}
	if [ "$code" -ne "$want_code" ] || [ "$(cat "$tmp/err")" != "$want" ] || [ -s "$tmp/out" ]; then
		echo "FAIL: $name: exit $code, want $want_code" >&2
		diff <(printf '%s\n' "$want") "$tmp/err" >&2
		failures=$((failures + 1))
	fi
}

expect "sanitized ids and paths pass" 0 "" \
	'{"cwd":"/work/example","call_id":"call_1","id":"01a20000-0000-7000-8000-000000000001","tool_use_id":"toolu_a"}'
expect "macOS home path" 1 "@F:2: home directory path /Users/" '{"cwd":"/Users/someone/project"}'
expect "Linux home path" 1 "@F:2: home directory path /home/" '{"cwd":"/home/someone/project"}'
expect "email address" 1 "@F:2: email address someone@example.com" '{"text":"mail someone@example.com"}'
expect "generated call id" 1 "@F:2: generated id call_UvZyHa2KRWQzzZ3a" '{"call_id":"call_UvZyHa2KRWQzzZ3a"}'
expect "unpadded UUID" 1 "@F:2: unpadded UUID 019de782-fa11-7db2-bd72-77e807cbc671" \
	'{"id":"019de782-fa11-7db2-bd72-77e807cbc671"}'

if ! "$lint" >"$tmp/out" 2>&1; then
	echo "FAIL: repository fixtures:" >&2
	cat "$tmp/out" >&2
	failures=$((failures + 1))
fi

[ "$failures" -eq 0 ] && echo "ok  scripts/test/fixture-lint.sh"
exit $((failures > 0))
