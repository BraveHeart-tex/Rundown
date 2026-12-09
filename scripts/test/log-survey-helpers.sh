survey=$(cd "$(dirname "$0")/.." && pwd)/log-survey.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0

check() {
	local name=$1 want=$2 got=$3
	if [ "$got" != "$want" ]; then
		echo "FAIL: $name" >&2
		diff <(printf '%s\n' "$want") <(printf '%s\n' "$got") >&2
		failures=$((failures + 1))
	fi
}

# Shared no-value assertion: fixtures mark log values with SENTINEL, and a run
# that wrote "$tmp/out" and "$tmp/err" must reveal none of them.
no_values() {
	check "$1 reveals no log value" "" "$(grep -h SENTINEL "$tmp/out" "$tmp/err")"
}
