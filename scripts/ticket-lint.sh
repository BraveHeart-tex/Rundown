#!/usr/bin/env bash
# Checks a ticket body against docs/tickets.md (template, criteria, size), or with
# --parent a parent body against its template. Prints each problem on stderr as a plain
# sentence and exits 1; a passing body prints nothing and exits 0. Prose rules lose to an
# author's pull toward completeness, so the size limits are enforced here.
set -euo pipefail

usage='Usage: scripts/ticket-lint.sh [--parent] <body-file>'
parent=0
if [ "${1:-}" = --parent ]; then
	parent=1
	shift
fi
[ $# -eq 1 ] || { echo "$usage" >&2; exit 2; }
[ -f "$1" ] || { echo "No body file at $1" >&2; exit 2; }

tr -d '\r' <"$1" | awk -v parent="$parent" '
function problem(text) { problems[++count] = text }
function trim(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
# commands counts the backticked spans in s that run a command, such as `rg x internal`;
# a span naming a file or symbol, such as `internal/logref`, is not one.
function commands(s,    n, span) {
	while (match(s, /`[^`]+`/)) {
		span = substr(s, RSTART + 1, RLENGTH - 2)
		if (span ~ /^((rg|go|git|gh|jq|grep|diff|make)[[:space:]]|scripts\/)/) n++
		s = substr(s, RSTART + RLENGTH)
	}
	return n + 0
}

/^## / {
	section = trim(substr($0, 4))
	if (section in seen) problem("Duplicate section: " section)
	seen[section] = 1
	order[++sections] = section
	next
}
section == "" { next }
section == "What to build" { words += split($0, ignored, /[[:space:]]+/) - ($0 ~ /^[[:space:]]/) - ($0 ~ /[[:space:]]$/) }
section == "Ownership" && /^- Owns: [^[:space:]]/ { owns = 1 }
section == "Ownership" && /^- Out of scope:/ { outOfScope = $0 }
section == "Ownership" && /^- Uses:/ { uses = $0 }
section == "Size" { size = size " " $0 }
section == "Acceptance criteria" && /^- \[[ xX]\] / { criteria[++criterionCount] = $0 }

function check(required, optional,    names, n, i, known) {
	n = split(required, names, "|")
	for (i = 1; i <= n; i++) {
		known[names[i]] = 1
		if (!(names[i] in seen)) problem("Missing section: ## " names[i])
	}
	n = split(optional, names, "|")
	for (i = 1; i <= n; i++) known[names[i]] = 1
	for (i = 1; i <= sections; i++)
		if (!(order[i] in known)) problem("Unknown section: ## " order[i])
}

function lintParent() {
	check("What to build|Ownership|Acceptance criteria", "Rules|Current state|Breakdown|Size")
	if ("Size" in seen) problem("A parent has no ## Size")
	if (("Acceptance criteria" in seen) && criterionCount != 1)
		problem("A parent has exactly one criterion; found " criterionCount)
	else if (criterionCount == 1 && tolower(criteria[1]) !~ /(every|all) sub-issues? (is|are) closed/)
		problem("The parent criterion states that every sub-issue is closed")
}

function lintTicket(    names, limits, n, i, value, line, parts, outcome) {
	check("What to build|Ownership|Size|Acceptance criteria", "Rules|Current state")

	if (words > 150) problem("What to build has " words " words; the limit is 150")

	if ("Ownership" in seen) {
		if (!owns) problem("Ownership needs \"- Owns:\"")
		if (outOfScope == "") problem("Ownership needs \"- Out of scope:\"")
		else if (outOfScope !~ /#[0-9]+/ && tolower(trim(outOfScope)) !~ /: none$/)
			problem("Out of scope names the issue that owns each item, or reads \"none\"")
		if (uses ~ /#[0-9]+/ && uses !~ /`[^`]*[\/.][^`]*`/)
			problem("Uses names the file that implements each item, such as `internal/codex/reader.go`")
	}

	if ("Size" in seen) {
		n = split("Commands|Sources|Proofs", names, "|")
		split("3|1|6", limits, "|")
		for (i = 1; i <= n; i++) {
			if (match(size, names[i] " [0-9]+")) {
				value = substr(size, RSTART + length(names[i]) + 1, RLENGTH - length(names[i]) - 1) + 0
				if (value > limits[i]) problem(names[i] " " value " passes its limit " limits[i] ": split")
			} else {
				problem("Size line needs \"" names[i] " <n>\"")
			}
		}
	}

	if (("Acceptance criteria" in seen) && criterionCount == 0)
		problem("Acceptance criteria need at least one \"- [ ]\" line")
	if (criterionCount > 8)
		problem(criterionCount " criteria pass 8: the ticket holds two slices")

	for (i = 1; i <= criterionCount; i++) {
		line = criteria[i]
		n = split(line, parts, / - Evidence: /)
		if (n != 2 || trim(parts[2]) == "")
			problem("Criterion " i " needs exactly one \" - Evidence: <proof>\"")
		if (index(parts[1], ";"))
			problem("Criterion " i " joins outcomes with \";\": split it")
		if (n == 2 && commands(parts[2]) > 1)
			problem("Criterion " i " lists several command proofs: split it")
		if (tolower(line) ~ /make check|go (test|vet)|gofmt|(push|pushed|ship|shipped) to main|evidence comment|close (the|this) (issue|ticket)/)
			problem("Criterion " i " restates the done definition (checks, ship, evidence, close)")
	}
}

END {
	if (parent) lintParent(); else lintTicket()
	for (i = 1; i <= count; i++) print problems[i] > "/dev/stderr"
	exit count > 0
}'
