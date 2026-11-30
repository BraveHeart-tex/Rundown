package analysis

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// failure is a failed tool outcome linked to its call, with the call's
// subsequent attempt when the turn has one.
type failure struct {
	outcome ToolOutcome
	call    ToolCall
	attempt *ToolCall
}

// failedAttempts reports failed tool calls, tools that failed at least twice
// in one turn, and each failure's subsequent attempt: the next call of the
// same tool in the same turn after the failure was recorded.
func failedAttempts(s *Session) Finding {
	f := Finding{ID: "failed-attempts", Title: "Failed attempts"}
	allUnavailable := func(reason string) Finding {
		f.Summary = "Failed attempts are unavailable: " + reason + "."
		f.Measurements = []Measurement{
			unavailable("failed_calls", "calls", reason),
			unavailable("repeated_failure_tools", "tools", reason),
			unavailable("subsequent_attempts", "calls", reason),
			unavailable("total_failure_to_subsequent_attempt_ms", "ms", reason),
			unavailable("longest_failure_to_subsequent_attempt_ms", "ms", reason),
		}
		return f
	}
	if !s.ToolResultsLinked {
		return allUnavailable("this source's tool results are not linked to their calls")
	}

	calls := map[string]int{}
	for i, c := range s.ToolCalls {
		if c.ID != "" {
			calls[c.ID] = i
		}
	}
	var failures []failure
	failed, unlinked := 0, 0
	// A call can record more than one failure, such as a failed item and a
	// non-zero exit code; it counts once, from its first.
	seen := map[string]bool{}
	for _, o := range s.ToolOutcomes {
		if !o.Failed || (o.CallID != "" && seen[o.CallID]) {
			continue
		}
		if o.CallID != "" {
			seen[o.CallID] = true
		}
		failed++
		i, ok := calls[o.CallID]
		if o.CallID == "" || !ok {
			unlinked++
			continue
		}
		fl := failure{outcome: o, call: s.ToolCalls[i]}
		for j := range s.ToolCalls {
			c := &s.ToolCalls[j]
			if fl.call.Turn != nil && c.Turn == fl.call.Turn && c.Name == fl.call.Name &&
				c.Log == o.Log && c.Line > o.Line {
				fl.attempt = c
				break
			}
		}
		failures = append(failures, fl)
	}
	if unlinked > 0 {
		return allUnavailable(fmt.Sprintf("%d of %d failed tool results link to no recorded tool call", unlinked, failed))
	}

	perTool := map[string]int{}
	perTurn := map[*Turn]map[string]int{}
	attempts := map[*ToolCall]bool{}
	var total, longest time.Duration
	timed, untimed := 0, 0
	for _, fl := range failures {
		perTool[fl.call.Name]++
		if t := fl.call.Turn; t != nil {
			if perTurn[t] == nil {
				perTurn[t] = map[string]int{}
			}
			perTurn[t][fl.call.Name]++
		}
		if fl.attempt == nil {
			f.evidence = append(f.evidence, evidence(fl.outcome.Ref, fmt.Sprintf("%s call %s failed; no subsequent attempt in its turn",
				fl.call.Name, fl.call.ID)))
			continue
		}
		attempts[fl.attempt] = true
		after := "time unavailable"
		if fl.outcome.Timestamp.IsZero() || fl.attempt.Timestamp.IsZero() {
			untimed++
		} else {
			d := fl.attempt.Timestamp.Sub(fl.outcome.Timestamp)
			timed++
			total += d
			longest = max(longest, d)
			after = d.String()
		}
		f.evidence = append(f.evidence,
			evidence(fl.outcome.Ref, fmt.Sprintf("%s call %s failed; subsequent attempt %s at line %d after %s",
				fl.call.Name, fl.call.ID, fl.attempt.ID, fl.attempt.Line, after)),
			evidence(fl.attempt.Ref, fmt.Sprintf("subsequent attempt %s to %s, %s after the failure at line %d",
				fl.attempt.ID, fl.attempt.Name, after, fl.outcome.Line)))
	}
	sort.SliceStable(f.evidence, func(i, j int) bool { return f.evidence[i].Line < f.evidence[j].Line })

	repeated := map[string]bool{}
	for _, tools := range perTurn {
		for name, n := range tools {
			if n >= 2 {
				repeated[name] = true
			}
		}
	}
	repeatedNames := make([]string, 0, len(repeated))
	for n := range repeated {
		repeatedNames = append(repeatedNames, n)
	}
	sort.Strings(repeatedNames)

	f.Measurements = []Measurement{{Name: "failed_calls", Value: failed, Unit: "calls", Basis: Derived}}
	for _, n := range byCount(perTool) {
		f.Measurements = append(f.Measurements, Measurement{Name: "failed_calls:" + n, Value: perTool[n], Unit: "calls", Basis: Derived})
	}
	f.Measurements = append(f.Measurements,
		Measurement{Name: "repeated_failure_tools", Value: len(repeated), Unit: "tools", Basis: Derived},
		Measurement{Name: "subsequent_attempts", Value: len(attempts), Unit: "calls", Basis: Derived},
	)
	switch {
	case untimed > 0:
		reason := fmt.Sprintf("%d failures or subsequent attempts record no timestamp", untimed)
		f.Measurements = append(f.Measurements,
			unavailable("total_failure_to_subsequent_attempt_ms", "ms", reason),
			unavailable("longest_failure_to_subsequent_attempt_ms", "ms", reason))
	case timed == 0:
		const reason = "no failure has a subsequent attempt"
		f.Measurements = append(f.Measurements,
			unavailable("total_failure_to_subsequent_attempt_ms", "ms", reason),
			unavailable("longest_failure_to_subsequent_attempt_ms", "ms", reason))
	default:
		f.Measurements = append(f.Measurements,
			Measurement{Name: "total_failure_to_subsequent_attempt_ms", Value: total.Milliseconds(), Unit: "ms", Basis: Derived},
			Measurement{Name: "longest_failure_to_subsequent_attempt_ms", Value: longest.Milliseconds(), Unit: "ms", Basis: Derived})
	}

	if failed == 0 {
		f.Summary = "No failed tool calls recorded."
		return f
	}
	f.Summary = fmt.Sprintf("%d failed tool calls across %d tools; %d subsequent attempts followed them in the same turn.",
		failed, len(perTool), len(attempts))
	if len(repeatedNames) > 0 {
		f.Summary += " Failed at least twice in one turn: " + strings.Join(repeatedNames, ", ") + "."
	}
	if len(attempts) > 0 {
		f.Summary += " Whether an attempt retries its failure is a hypothesis."
	}
	return f
}

// byCount returns the keys of counts, highest count first, then by name.
func byCount(counts map[string]int) []string {
	names := make([]string, 0, len(counts))
	for n := range counts {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	return names
}
