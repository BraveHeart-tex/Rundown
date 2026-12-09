package analysis

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
)

// nextStep suggests at most one improvement. A tool denied at least twice in
// one failure scope gets a suggestion to pre-approve it. Otherwise, the largest
// group of at least two ordinary failures sharing a failure signature in one
// scope gets a suggestion to check why it fails. Ties go to the earliest first
// failure.
func nextStep(s *Session) Finding {
	const savings, unit = "potential_savings_tokens", "tokens"
	f := Finding{ID: "next-step", Title: "Next step"}
	failures, reason := linkFailures(s)
	if reason != "" {
		f.Summary = "Next step is unavailable: " + reason + "."
		f.Measurements = []Measurement{unavailable(savings, unit, reason)}
		return f
	}

	failures = slices.DeleteFunc(failures, failure.expectedExit)
	scope := s.failureScopeLabel()
	if scope != "turn" {
		// The reader appends runs by log path. Order their failures with
		// main-thread failures by recorded time before breaking ties.
		sort.SliceStable(failures, func(i, j int) bool {
			return failures[i].outcome.Timestamp.Before(failures[j].outcome.Timestamp)
		})
	}
	denials := map[string]int{}
	first := map[string]int{}
	for i, fl := range failures {
		name := fl.call.Name
		if _, ok := first[name]; !ok {
			first[name] = i
		}
		if fl.outcome.DenialSource != "" {
			denials[name]++
		}
	}
	// pick returns the candidate with the highest count, ties going to the
	// earliest first failure.
	pick := func(candidates map[string]int, counts map[string]int) string {
		names := make([]string, 0, len(candidates))
		for n := range candidates {
			names = append(names, n)
		}
		sort.Slice(names, func(i, j int) bool {
			if counts[names[i]] != counts[names[j]] {
				return counts[names[i]] > counts[names[j]]
			}
			return first[names[i]] < first[names[j]]
		})
		if len(names) == 0 {
			return ""
		}
		return names[0]
	}

	var tool string
	var group *signatureGroup
	if s.DenialsUnavailableReason == "" {
		if tool = pick(repeatedTools(failures, true), denials); tool != "" {
			f.Summary = fmt.Sprintf("Pre-approve %s: it was denied at least twice in one %s.", tool, scope)
		}
	}
	var kind, scopeID string
	if tool == "" {
		if group = largestSignatureGroup(failures); group != nil {
			tool = group.key.tool
			kind, scopeID = s.scopeIdentity(group.failures[0])
			f.Summary = fmt.Sprintf("Check why %s fails: %q failed %d times with %q in one %s.",
				tool, group.input, len(group.failures), group.error, strings.ReplaceAll(kind, "_", " "))
		}
	}
	if tool == "" {
		reason := "no tool failed at least twice with the same input and error in one " + scope
		f.Summary = "No suggestion: " + reason + "."
		f.Measurements = []Measurement{unavailable(savings, unit, reason)}
		return f
	}

	chosen := failures
	if group != nil {
		chosen = group.failures
	}
	attempts := map[*ToolCall]bool{}
	for _, fl := range chosen {
		if fl.call.Name != tool {
			continue
		}
		f.evidence = append(f.evidence, failureEvidence(fl)...)
		if fl.attempt != nil {
			attempts[fl.attempt] = true
		}
	}
	sort.SliceStable(f.evidence, func(i, j int) bool { return f.evidence[i].Line < f.evidence[j].Line })

	m := retryOverhead(s, savings, attempts)
	f.Measurements = []Measurement{m}
	if group != nil {
		f.Measurements = append(f.Measurements,
			Measurement{Name: "suggestion_signature", Value: map[string]string{"input": group.input, "error": group.error}, Unit: "signature", Basis: Derived},
			Measurement{Name: "suggestion_scope_kind", Value: kind, Unit: "scope", Basis: Derived},
			Measurement{Name: "suggestion_scope_id", Value: scopeID, Unit: "id", Basis: Derived},
			Measurement{Name: "suggestion_failures", Value: len(group.failures), Unit: "calls", Basis: Derived})
	}
	if m.Basis == Hypothesis {
		f.Summary += fmt.Sprintf(" If that removes its subsequent attempts, a run might save the %d tokens of the responses that issued them; this is a hypothesis.", m.Value)
	}
	return f
}

// signatureKey identifies a failure signature within a failure scope. It holds
// the full, untruncated text so that grouping never depends on display caps.
type signatureKey struct {
	tool, input, error string
	scope              failureScope
}

// signatureGroup is the ordinary failures of one signature in one scope, with
// the displayed (home-substituted and capped) input and error.
type signatureGroup struct {
	key        signatureKey
	input      string
	error      string
	failures   []failure
	firstIndex int
}

// scopeIdentity names the kind and recorded ID of a failure's scope: a
// Claude Code subagent run's ID, a Codex thread's session ID, or a turn's ID.
func (s *Session) scopeIdentity(fl failure) (kind, id string) {
	switch {
	case fl.scope.thread != "" && fl.call.Run != nil:
		return "thread", fl.call.Run.ID
	case fl.scope.thread != "":
		return "thread", s.ID
	case fl.scope.run != nil:
		return "subagent_run", fl.scope.run.ID
	default:
		return "turn", fl.scope.turn.ID
	}
}

// failureSignature pairs the input and first error line of an ordinary
// failure. It reports false for failures outside any turn, thread or run,
// denials, expected exits, known empty output, missing diagnostics, calls
// whose input is only the tool name, and tools without a shell command or
// file path. A Claude Code Bash or Codex shell
// input is its first two words; a file tool's is its full path.
func failureSignature(fl failure) (signatureKey, bool) {
	d := fl.diagnostics
	if fl.scope == (failureScope{}) || fl.outcome.DenialSource != "" || fl.expectedExit() ||
		d == nil || d.OutputEmpty || d.Error == "" {
		return signatureKey{}, false
	}
	input := fl.call.Input
	if input == "" || input == fl.call.Name {
		return signatureKey{}, false
	}
	switch fl.call.Name {
	case "Bash", "exec_command", "shell_command":
		words := strings.Fields(input)
		input = strings.Join(words[:min(len(words), 2)], " ")
	case "Read", "Edit", "Write", "MultiEdit", "NotebookEdit":
	default:
		return signatureKey{}, false
	}
	return signatureKey{tool: fl.call.Name, input: input, error: d.Error, scope: fl.scope}, true
}

// largestSignatureGroup returns the group of at least two failures with the
// most failures, across tools; ties go to the earliest first failure. Nil when
// no group qualifies.
func largestSignatureGroup(failures []failure) *signatureGroup {
	groups := map[signatureKey]*signatureGroup{}
	var order []*signatureGroup
	for i, fl := range failures {
		key, ok := failureSignature(fl)
		if !ok {
			continue
		}
		g := groups[key]
		if g == nil {
			home, _ := os.UserHomeDir()
			home = strings.TrimRight(home, string(os.PathSeparator))
			g = &signatureGroup{key: key, input: failureText(key.input, home), error: failureText(key.error, home), firstIndex: i}
			groups[key] = g
			order = append(order, g)
		}
		g.failures = append(g.failures, fl)
	}
	var best *signatureGroup
	for _, g := range order {
		if len(g.failures) < 2 {
			continue
		}
		if best == nil || len(g.failures) > len(best.failures) ||
			(len(g.failures) == len(best.failures) && g.firstIndex < best.firstIndex) {
			best = g
		}
	}
	return best
}
