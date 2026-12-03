package analysis

import (
	"fmt"
	"slices"
	"sort"
)

// nextStep suggests at most one improvement, from the tools that failed at
// least twice in one turn or run. A tool denied at least twice in that scope
// gets a suggestion to pre-approve it. Otherwise, the tool with the most failed
// calls gets a suggestion to check why it fails. Ties go to the tool whose first
// failure came first.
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
	failedCalls := map[string]int{}
	denials := map[string]int{}
	first := map[string]int{}
	for i, fl := range failures {
		name := fl.call.Name
		if _, ok := first[name]; !ok {
			first[name] = i
		}
		failedCalls[name]++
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
	if s.DenialsUnavailableReason == "" {
		if tool = pick(repeatedTools(failures, true), denials); tool != "" {
			f.Summary = fmt.Sprintf("Pre-approve %s: it was denied at least twice in one %s.", tool, scope)
		}
	}
	if tool == "" {
		if tool = pick(repeatedTools(failures, false), failedCalls); tool != "" {
			f.Summary = fmt.Sprintf("Check why %s fails: it failed %d times, at least twice in one %s.", tool, failedCalls[tool], scope)
		}
	}
	if tool == "" {
		reason := "no tool failed at least twice in one " + scope
		f.Summary = "No suggestion: " + reason + "."
		f.Measurements = []Measurement{unavailable(savings, unit, reason)}
		return f
	}

	attempts := map[*ToolCall]bool{}
	for _, fl := range failures {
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
	if m.Basis == Hypothesis {
		f.Summary += fmt.Sprintf(" If that removes its subsequent attempts, a run might save the %d tokens of the responses that issued them; this is a hypothesis.", m.Value)
	}
	return f
}
