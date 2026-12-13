package claude

import (
	"fmt"
	"strings"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// unlistableRuns names the run log that holds a gap in the subagent directory
// itself: no run is known to own it, and the main thread's totals stay
// available. A run's key is its agent id, which cannot hold these characters.
const unlistableRuns accounting.RunKey = "<subagent logs>"

// inlineSidechain explains the placement of a sidechain call in the main log,
// which older Claude Code versions wrote there. Nothing in the record says
// which work it belongs to.
const inlineSidechain = "the call is an inline sidechain record in the main log, so the work it belongs to is unknown"

func runKey(run *analysis.SubagentRun) accounting.RunKey { return accounting.RunKey(run.ID) }

func logScope(run *analysis.SubagentRun) accounting.LogScope {
	if run == nil {
		return accounting.MainLog()
	}
	return accounting.RunLog(runKey(run))
}

// skippedGap is the coverage gap of a record the reader could not read, on
// the scope of its own log.
func skippedGap(run *analysis.SubagentRun, path string, line int, why string) analysis.AccountedGap {
	return analysis.AccountedGap{Run: run, Gap: accounting.Gap{
		Scope:    logScope(run),
		Position: accounting.At(int64(line)),
		Ref:      logref.Ref{Log: path, Line: line},
		Reason:   fmt.Sprintf("%s line %d %s", path, line, why),
	}}
}

// runGap is a coverage gap on a run's whole log.
func runGap(run *analysis.SubagentRun, placement accounting.Placement, reason string) analysis.AccountedGap {
	return analysis.AccountedGap{Run: run, Gap: accounting.Gap{
		Scope: logScope(run), Placement: placement, Ref: logref.Ref{Log: run.Log}, Reason: reason,
	}}
}

// toAccounting states each field of one response's usage: recorded when the
// log reports it, derived from fields that depend on each other, and absent
// with a reason when the log omits a field or one it depends on.
func (u usage) toAccounting() accounting.Usage {
	field := func(n *int64, name string) accounting.Amount {
		if n == nil {
			return accounting.Absent(name + " is missing from the response")
		}
		return accounting.Present(*n, accounting.Recorded)
	}
	a := accounting.Usage{
		UncachedInput:   field(u.InputTokens, "input_tokens"),
		CachedInput:     field(u.CacheReadInputTokens, "cache_read_input_tokens"),
		CacheWriteInput: field(u.CacheCreationInputTokens, "cache_creation_input_tokens"),
		Output:          field(u.OutputTokens, "output_tokens"),
		ReasoningOutput: accounting.Absent("output_tokens_details is missing from the response"),
	}
	if u.OutputTokensDetails != nil {
		a.ReasoningOutput = accounting.Present(u.OutputTokensDetails.ThinkingTokens, accounting.Recorded)
	}
	// Shared input counts every prompt token: uncached, cache reads and cache
	// writes. Total is input plus output.
	var missing []string
	for _, f := range []struct {
		n    *int64
		name string
	}{{u.InputTokens, "input_tokens"}, {u.CacheReadInputTokens, "cache_read_input_tokens"}, {u.CacheCreationInputTokens, "cache_creation_input_tokens"}} {
		if f.n == nil {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		why := strings.Join(missing, " and ") + " is missing from the response"
		a.Input = accounting.Absent("input_tokens includes every prompt token, but " + why)
		a.Total = accounting.Absent("total_tokens includes input_tokens, but " + why)
		return a
	}
	input := *u.InputTokens + *u.CacheReadInputTokens + *u.CacheCreationInputTokens
	a.Input = accounting.Present(input, accounting.Derived)
	if u.OutputTokens == nil {
		a.Total = accounting.Absent("output_tokens is missing from the response")
	} else {
		a.Total = accounting.Present(input+*u.OutputTokens, accounting.Derived)
	}
	return a
}

// noUsage is the usage of a model call whose records report none.
func noUsage() accounting.Usage {
	absent := accounting.Absent("no record of the response reports usage")
	return accounting.Usage{Input: absent, UncachedInput: absent, CachedInput: absent, CacheWriteInput: absent,
		Output: absent, ReasoningOutput: absent, Total: absent}
}

// accountedCalls turns a log's responses into its accounting input: one call
// per response, with its last reported usage. A message or request id is
// unique across the session, a line id only within its log. A main-log call
// links the turn that main-thread tracking resolved. An inline sidechain call
// in the main log is the one call whose placement this reader sets: its work
// is unknown. A sidechain record in a run's log is that run's own call.
func accountedCalls(s *analysis.Session, run *analysis.SubagentRun, responses []*response) []analysis.AccountedCall {
	calls := make([]analysis.AccountedCall, 0, len(responses))
	for _, r := range responses {
		c := analysis.AccountedCall{Run: run, ModelCall: accounting.ModelCall{
			Scope: logScope(run), Ref: r.ref, ID: r.id, SessionWide: r.hasID, Usage: noUsage(),
		}}
		if r.lastUsage != nil {
			c.Ref, c.Usage = r.usageRef, r.lastUsage.toAccounting()
		}
		switch {
		case run != nil:
		case r.sidechain:
			c.Placement = accounting.Unknown(inlineSidechain)
			c.TurnUnlinkedReason = inlineSidechain
		case r.main >= 0:
			m := s.MainThreadResponses[r.main]
			c.Turn, c.TurnUnlinkedReason = m.Turn, m.TurnUnlinkedReason
		default:
			c.TurnUnlinkedReason = "the response is not a main-thread model response"
		}
		calls = append(calls, c)
	}
	return calls
}
