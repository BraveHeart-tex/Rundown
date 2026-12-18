package analysis

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
)

// failure is a failed tool outcome linked to its call, with the call's
// subsequent attempt when the turn or subagent run has one.
type failure struct {
	outcome     ToolOutcome
	diagnostics *ToolOutcome
	call        ToolCall
	scope       failureScope
	attempt     *ToolCall
}

type failureScope struct {
	turn   *Turn
	run    *SubagentRun
	thread string
}

func (s *Session) failureScope(c ToolCall) failureScope {
	if s.Agent == "codex" && (s.Thread || c.Run != nil) {
		return failureScope{thread: c.Log}
	}
	return failureScope{turn: c.Turn, run: c.Run}
}

func (s *Session) failureScopeLabel() string {
	if s.Thread {
		return "thread"
	}
	for _, c := range s.ToolCalls {
		if c.Run != nil {
			if s.Agent == "codex" {
				return "turn or thread"
			}
			return "turn or subagent run"
		}
	}
	return "turn"
}

// failedAttempts reports failed tool calls, tools that failed at least twice
// in one turn or run, and each failure's subsequent attempt: the next call of the
// same tool in the same turn or run after the failure was recorded.
func failedAttempts(s *Session, acct *accounting.Accounting) Finding {
	const expectedExits = "expected_nonzero_exits"
	f := Finding{ID: "failed-attempts", Title: "Failed attempts"}
	allUnavailable := func(reason string) Finding {
		f.Summary = "Failed attempts are unavailable: " + reason + "."
		f.Measurements = []Measurement{
			unavailable("failed_calls", "calls", reason),
			unavailable(expectedExits, "calls", reason),
			unavailable("repeated_failure_tools", "tools", reason),
			unavailable("subsequent_attempts", "calls", reason),
			unavailable("total_failure_to_subsequent_attempt_ms", "ms", reason),
			unavailable("longest_failure_to_subsequent_attempt_ms", "ms", reason),
			unavailable("permission_denials", "calls", reason),
			unavailable("permission_retries", "calls", reason),
			unavailable("retry_overhead_tokens", "tokens", reason),
		}
		return f
	}
	failures, reason := linkFailures(s)
	if reason != "" {
		return allUnavailable(reason)
	}
	failed := len(failures)

	perTool := map[string]int{}
	attempts := map[*ToolCall]bool{}
	denials, expected := 0, 0
	permissionRetries := map[*ToolCall]bool{}
	var total, longest time.Duration
	timed, untimed := 0, 0
	for _, fl := range failures {
		perTool[fl.call.Name]++
		f.evidence = append(f.evidence, failureEvidence(fl)...)
		if fl.expectedExit() {
			expected++
		}
		if fl.outcome.DenialSource != "" {
			denials++
		}
		if fl.attempt == nil {
			continue
		}
		attempts[fl.attempt] = true
		if fl.outcome.DenialSource != "" {
			permissionRetries[fl.attempt] = true
		}
		if fl.outcome.Timestamp.IsZero() || fl.attempt.Timestamp.IsZero() {
			untimed++
		} else {
			d := fl.attempt.Timestamp.Sub(fl.outcome.Timestamp)
			timed++
			total += d
			longest = max(longest, d)
		}
	}
	sort.SliceStable(f.evidence, func(i, j int) bool { return f.evidence[i].Line < f.evidence[j].Line })

	repeated := repeatedTools(failures)
	f.repeated = repeated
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
		Measurement{Name: expectedExits, Value: expected, Unit: "calls", Basis: Hypothesis},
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

	if s.DenialsUnavailableReason != "" {
		f.Measurements = append(f.Measurements,
			unavailable("permission_denials", "calls", s.DenialsUnavailableReason),
			unavailable("permission_retries", "calls", s.DenialsUnavailableReason))
	} else {
		f.Measurements = append(f.Measurements,
			Measurement{Name: "permission_denials", Value: denials, Unit: "calls", Basis: Recorded},
			Measurement{Name: "permission_retries", Value: len(permissionRetries), Unit: "calls", Basis: Derived})
	}
	overhead := retryOverhead(s, acct, "retry_overhead_tokens", attempts)
	f.Measurements = append(f.Measurements, overhead)

	if failed == 0 {
		f.Summary = "No failed tool calls recorded."
		return f
	}
	scope := s.failureScopeLabel()
	f.Summary = fmt.Sprintf("%d failed tool calls across %d tools; %d subsequent attempts followed them in the same %s.",
		failed, len(perTool), len(attempts), scope)
	if len(repeatedNames) > 0 {
		f.Summary += " Failed at least twice in one " + scope + ": " + strings.Join(repeatedNames, ", ") + "."
	}
	if s.DenialsUnavailableReason == "" && denials > 0 {
		f.Summary += fmt.Sprintf(" Permission denials: %d, with %d subsequent attempts after them.", denials, len(permissionRetries))
	}
	if len(attempts) > 0 {
		f.Summary += " Whether an attempt retries its failure is a hypothesis."
		if overhead.Basis == Hypothesis {
			f.Summary += fmt.Sprintf(" If so, the responses that issued them cost %d tokens.", overhead.Value)
		}
	}
	return f
}

// linkFailures links each failed call to its call and subsequent attempt:
// the next call of the same tool in the same turn or run after the failure was
// recorded. A non-empty reason says why failures cannot be linked.
func linkFailures(s *Session) ([]failure, string) {
	failures, reason := linkedFailures(s)
	for i := range failures {
		fl := &failures[i]
		o := &fl.outcome
		fl.scope = s.failureScope(fl.call)
		for j := range s.ToolCalls {
			c := &s.ToolCalls[j]
			if c.Log == o.Log && c.Line > o.Line && c.Name == fl.call.Name &&
				fl.scope != (failureScope{}) && s.failureScope(*c) == fl.scope {
				fl.attempt = c
				break
			}
		}
	}
	return failures, reason
}

func linkedFailures(s *Session) ([]failure, string) {
	if reason := s.toolActivityUnavailableReason(); reason != "" {
		return nil, reason
	}
	if !s.ToolResultsLinked {
		return nil, "this source's tool results are not linked to their calls"
	}
	type callKey struct{ log, id string }
	calls := map[callKey]int{}
	for i, c := range s.ToolCalls {
		if c.ID == "" {
			continue
		}
		key := callKey{c.Log, c.ID}
		if _, exists := calls[key]; exists && s.Agent == "codex" {
			calls[key] = -1
		} else {
			calls[key] = i
		}
	}
	var failures []failure
	failed, unlinked := 0, 0
	ambiguous := false
	// A call can record more than one failure, such as a failed item and a
	// non-zero exit code; it counts once, from its first.
	const unlinkedFailure = -1
	seen := map[callKey]int{}
	for i := range s.ToolOutcomes {
		o := &s.ToolOutcomes[i]
		if !o.Failed {
			continue
		}
		key := callKey{o.Log, o.CallID}
		hasDiagnostics := o.Error != "" || o.ExitCode != nil || o.OutputEmpty
		if index, ok := seen[key]; ok {
			if index != unlinkedFailure && o.FromOutput && hasDiagnostics && failures[index].diagnostics == nil {
				failures[index].diagnostics = o
			}
			continue
		}
		failed++
		callIndex, ok := calls[key]
		if o.CallID == "" || !ok || callIndex < 0 {
			ambiguous = ambiguous || callIndex < 0
			if o.CallID != "" {
				seen[key] = unlinkedFailure
			}
			unlinked++
			continue
		}
		seen[key] = len(failures)
		fl := failure{outcome: *o, call: s.ToolCalls[callIndex]}
		if hasDiagnostics {
			fl.diagnostics = o
		}
		failures = append(failures, fl)
	}
	if ambiguous {
		return nil, fmt.Sprintf("%d of %d failed tool results could not be linked to a unique recorded tool call", unlinked, failed)
	}
	if unlinked > 0 {
		return nil, fmt.Sprintf("%d of %d failed tool results link to no recorded tool call", unlinked, failed)
	}
	return failures, ""
}

// repeatedTools returns the tools that failed at least twice in one turn or run.
// Each tool maps to its
// repeated failure count: its failures in the turns or runs where it failed at least
// twice.
func repeatedTools(failures []failure) map[string]int {
	perScope := map[failureScope]map[string]int{}
	for _, fl := range failures {
		scope := fl.scope
		if scope == (failureScope{}) {
			continue
		}
		if perScope[scope] == nil {
			perScope[scope] = map[string]int{}
		}
		perScope[scope][fl.call.Name]++
	}
	repeated := map[string]int{}
	for _, tools := range perScope {
		for name, n := range tools {
			if n >= 2 {
				repeated[name] += n
			}
		}
	}
	return repeated
}

// failureEvidence is the evidence for one failure and its subsequent attempt.
func failureEvidence(fl failure) []EvidenceItem {
	failedAs := "failed"
	if fl.outcome.DenialSource != "" {
		failedAs = "was denied"
	}
	if fl.attempt == nil {
		scope := "turn"
		if fl.scope.thread != "" {
			scope = "thread"
		} else if fl.scope.run != nil {
			scope = "subagent run"
		}
		return []EvidenceItem{fl.evidence(fmt.Sprintf("%s call %s %s; no subsequent attempt in its %s",
			fl.call.Name, fl.call.ID, failedAs, scope))}
	}
	after := "time unavailable"
	if !fl.outcome.Timestamp.IsZero() && !fl.attempt.Timestamp.IsZero() {
		after = fl.attempt.Timestamp.Sub(fl.outcome.Timestamp).String()
	}
	return []EvidenceItem{
		fl.evidence(fmt.Sprintf("%s call %s %s; subsequent attempt %s at line %d after %s",
			fl.call.Name, fl.call.ID, failedAs, fl.attempt.ID, fl.attempt.Line, after)),
		evidence(fl.attempt.Ref, fmt.Sprintf("subsequent attempt %s to %s, %s after the failure at line %d",
			fl.attempt.ID, fl.attempt.Name, after, fl.outcome.Line)),
	}
}

// maxFailureText caps the error and input fields of a failure evidence item.
const maxFailureText = 160

func (fl failure) evidence(detail string) EvidenceItem {
	source := &fl.outcome
	if fl.diagnostics != nil {
		source = fl.diagnostics
	}
	item := evidence(source.Ref, detail)
	home, _ := os.UserHomeDir()
	home = strings.TrimRight(home, string(os.PathSeparator))
	item.Error = failureText(source.Error, home)
	item.ExitCode = source.ExitCode
	item.OutputEmpty = source.OutputEmpty
	item.ExpectedExit = fl.expectedExit()
	item.Input = failureText(fl.call.Input, home)
	item.DenialSource = fl.outcome.DenialSource
	return item
}

func failureText(text, home string) string {
	if home != "" {
		text = strings.ReplaceAll(text, home, "~")
	}
	return capRunes(text, maxFailureText)
}

// retryOverhead sums the total tokens of the distinct responses that issued
// subsequent attempts, as acct resolves them in each attempt's log. It is a
// hypothesis: the log does not record that a response was spent because of
// the failure.
func retryOverhead(s *Session, acct *accounting.Accounting, name string, attempts map[*ToolCall]bool) Measurement {
	const unit = "tokens"
	if s.CallResponsesUnavailableReason != "" {
		return unavailable(name, unit, s.CallResponsesUnavailableReason)
	}
	if len(attempts) == 0 {
		return Measurement{Name: name, Value: int64(0), Unit: unit, Basis: Derived}
	}
	// Record order keeps the first unavailable reason stable.
	calls := make([]*ToolCall, 0, len(attempts))
	for c := range attempts {
		calls = append(calls, c)
	}
	slices.SortFunc(calls, func(a, b *ToolCall) int {
		return cmp.Or(cmp.Compare(a.Log, b.Log), cmp.Compare(a.Line, b.Line))
	})
	ids := make([]accounting.CallID, 0, len(calls))
	unissued := 0
	for _, c := range calls {
		if c.ResponseID == "" {
			unissued++
			continue
		}
		ids = append(ids, accounting.CallID{Log: runLog(c.Run), ID: c.ResponseID})
	}
	if unissued > 0 {
		// A sum over the other responses would understate the overhead.
		return unavailable(name, unit, fmt.Sprintf("%d of %d subsequent attempts have no issuing response", unissued, len(attempts)))
	}
	// A response that cannot be resolved or records no total makes the sum
	// unavailable rather than understated.
	total := acct.ResponseSet(ids).Total
	if total.Basis == accounting.Unavailable {
		return unavailable(name, unit, total.Reason)
	}
	return Measurement{Name: name, Value: total.N, Unit: unit, Basis: Hypothesis}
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
