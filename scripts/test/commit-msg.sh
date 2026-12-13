#!/usr/bin/env bash
# Exercise the installed hook: malformed ordinary headers must not enter history.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git init -q "$tmp/repo"
cd "$tmp/repo"
git config user.name 'Hook Test'
git config user.email 'hook@example.invalid'
mkdir .githooks
cp "$root/.githooks/commit-msg" .githooks/
make -s -f "$root/Makefile" hooks
hook=$(git config core.hooksPath)/commit-msg

expect() {
	local name=$1 want=$2 message=$3 code=0
	printf '%s\n' "$message" >"$tmp/message"
	"$hook" "$tmp/message" >"$tmp/out" 2>"$tmp/err" || code=$?
	if [ "$code" -ne "$want" ] || [ -s "$tmp/out" ]; then
		echo "FAIL: $name: exit $code, want $want" >&2
		cat "$tmp/err" >&2
		exit 1
	fi
	if [ "$want" -ne 0 ] && [ ! -s "$tmp/err" ]; then
		echo "FAIL: $name: rejection has no diagnostic" >&2
		exit 1
	fi
}

expect 'missing type is refused' 1 'update hook'
# Literal 72-character headers and their 73-character counterparts.
scoped='fix(#116): aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
unscoped='chore: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
expect 'scoped header at 72 characters' 0 "$scoped"
expect 'unscoped header at 72 characters' 0 "$unscoped"
expect 'multibyte header at 72 characters' 0 "${scoped//a/é}"
expect 'multibyte header at 73 characters' 1 "${scoped//a/é}é"
expect 'scoped header at 73 characters' 1 "${scoped}a"
expect 'unscoped header at 73 characters' 1 "${unscoped}a"
for type in feat fix docs test refactor build chore; do
	expect "supported type $type" 0 "$type: update hook"
done
for header in 'Feat: update hook' 'ci: update hook' 'fix(116): update hook' \
	'fix(#0): update hook' 'fix(#01): update hook' 'fix(#-1): update hook' \
	'fix(#a): update hook' 'fix(#1):' 'fix(#1): ' 'fix(#1):  ' \
	'fix(#1):update hook' 'fix:  update hook' '' ' '; do
	expect "malformed header [$header]" 1 "$header"
done
expect 'body does not count toward header limit' 0 "$scoped

A body may be longer than seventy-two characters without becoming an overlong header."
expect 'Git comments are ignored' 0 '# comment
fix: update hook

# Co-Authored-By: ignored comment'
expect 'coauthor trailer is refused' 1 'fix: update hook

Co-Authored-By: Example <example@example.invalid>'
expect 'generated attribution is refused' 1 'fix: update hook

Generated with a tool'
expect 'attribution is case insensitive' 1 'fix: update hook

  co-AUTHORED-by: Example'

# Use Git itself to generate maintenance messages, including overlong targets.
git commit -q --allow-empty -m 'chore: seed'
git checkout -qb topic
printf 'topic\n' >topic
git add topic
git commit -q -m 'fix: topic'
git checkout -q -
git merge -q --no-ff --no-edit topic
git revert --no-edit HEAD^2 >"$tmp/out" 2>"$tmp/err"
git commit -q --allow-empty -m "$scoped"
for mode in --fixup --squash; do
	git commit -q --allow-empty "$mode=HEAD"
done
GIT_EDITOR=: git commit -q --allow-empty --fixup=amend:HEAD
expect 'maintenance attribution is still refused' 1 'fixup! fix: update hook

Generated with a tool'
expect 'merge attribution is still refused' 1 'Merge branch topic

Co-Authored-By: Example'
expect 'maintenance prefix needs a target' 1 'fixup! '
echo 'ok  scripts/test/commit-msg.sh'
