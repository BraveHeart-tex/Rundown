package codex

import (
	"fmt"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// logHistory is what a log's first session_meta says about inherited history.
type logHistory struct {
	// marked: it records subagent_history_start_ordinal.
	marked bool
	// forked: it records forked_from_id.
	forked bool
}

// skippedGap is the coverage gap of a record the reader could not read, on
// the log's own scope at its line.
func skippedGap(path string, line int, why string) analysis.AccountedGap {
	return analysis.AccountedGap{Gap: accounting.Gap{
		Position: accounting.At(int64(line)),
		Ref:      logref.Ref{Log: path, Line: line},
		Reason:   fmt.Sprintf("%s line %d %s", path, line, why),
	}}
}

// unreadRollouts names the run log that holds a gap in the session's rollouts
// as a whole: no run is known to own it, and the main thread's totals stay
// available. A run's key is a thread id, which cannot hold these characters.
const unreadRollouts accounting.RunKey = "<codex rollouts>"

// rolloutGap is a coverage gap on the session's rollouts, such as one that
// cannot be read or placed, or a listing that failed. The work it hides may
// lie in any turn.
func rolloutGap(path, reason string) analysis.AccountedGap {
	return analysis.AccountedGap{Gap: accounting.Gap{
		Scope:     accounting.RunLog(unreadRollouts),
		Placement: accounting.Unknown(reason),
		Ref:       logref.Ref{Log: path},
		Reason:    reason,
	}}
}

// threadGap is a coverage gap on the whole log of a thread that could not be
// included. Its run carries the thread's spawn links and is not one of the
// session's runs.
func threadGap(run *analysis.SubagentRun, reason string) analysis.AccountedGap {
	return analysis.AccountedGap{Run: run, Gap: accounting.Gap{
		Scope: accounting.RunLog(accounting.RunKey(run.ID)),
		Ref:   logref.Ref{Log: run.Log}, Reason: reason,
	}}
}

// runAccounting adds a thread log's accounting input to s as the work of run:
// its calls and gaps move from the main log scope to the run's, and its
// running total keeps its proof.
func runAccounting(s *analysis.Session, run *analysis.SubagentRun, in analysis.AccountingInput) {
	scope := accounting.RunLog(accounting.RunKey(run.ID))
	for _, c := range in.Calls {
		c.Scope, c.Run = scope, run
		s.Accounting.Calls = append(s.Accounting.Calls, c)
	}
	for _, g := range in.Gaps {
		g.Scope, g.Run = scope, run
		s.Accounting.Gaps = append(s.Accounting.Gaps, g)
	}
	if in.Cumulative != nil {
		c := *in.Cumulative
		c.Scope = scope
		s.Accounting.RunCumulatives = append(s.Accounting.RunCumulatives, c)
	}
}

// accountingUsage states each field of one usage value: recorded when the log
// reports it, derived from fields that depend on each other, and absent with a
// reason when the cache-write count it depends on is missing. A usage value
// with no cache-write count still states input and total.
func accountingUsage(u analysis.TokenUsage) accounting.Usage {
	a := accounting.Usage{
		Input:           accounting.Present(u.Input, accounting.Recorded),
		CachedInput:     accounting.Present(u.CachedInput, accounting.Recorded),
		Output:          accounting.Present(u.Output, accounting.Recorded),
		ReasoningOutput: accounting.Present(u.ReasoningOutput, accounting.Recorded),
		Total:           accounting.Present(u.Total, accounting.Recorded),
	}
	if u.CacheWriteMissing {
		a.CacheWriteInput = accounting.Absent("cache_write_input_tokens is missing from the record")
		a.UncachedInput = accounting.Absent("uncached input is input_tokens less cached and cache-write tokens, but cache_write_input_tokens is missing from the record")
		return a
	}
	a.CacheWriteInput = accounting.Present(u.CacheWriteInput, accounting.Recorded)
	a.UncachedInput = accounting.Present(u.UncachedInput, accounting.Derived)
	return a
}

// noUsage is the usage of a model call whose records report none.
func noUsage() accounting.Usage {
	absent := accounting.Absent("no token_usage_record of the response reports usage")
	return accounting.Usage{Input: absent, UncachedInput: absent, CachedInput: absent, CacheWriteInput: absent,
		Output: absent, ReasoningOutput: absent, Total: absent}
}

// accountingInput fills a log's accounting input from the values the read
// parsed: one call per response, with its first record's usage and an identity
// scoped to the log, since a response_id is not known to be unique across
// rollouts. A usage record without a response_id is a call of its own with no
// identity. Each skipped record is a gap at its line, and an unknown fork
// point or a log with no token_usage_record is a gap on the log's own work.
// Placement of calls and gaps is left unset.
func accountingInput(s *analysis.Session, models []*responseUsage, skipped []analysis.AccountedGap, history logHistory) analysis.AccountingInput {
	in := analysis.AccountingInput{}
	for i, r := range models {
		m := s.MainThreadResponses[i]
		c := analysis.AccountedCall{
			Turn: m.Turn, TurnUnlinkedReason: m.TurnUnlinkedReason,
			ModelCall: accounting.ModelCall{Scope: accounting.MainLog(), Ref: m.Ref, ID: r.ResponseID, Usage: noUsage()},
		}
		if m.Usage != nil {
			c.Usage = accountingUsage(m.Usage.Usage)
		}
		in.Calls = append(in.Calls, c)
	}
	if s.OwnWorkUnavailableReason != "" {
		in.Gaps = append(in.Gaps, analysis.AccountedGap{Gap: accounting.Gap{
			Ref: logref.Ref{Log: s.Logs[0]}, Reason: s.OwnWorkUnavailableReason,
		}})
	}
	in.Gaps = append(in.Gaps, skipped...)
	// A log with no per-response record cannot show that it made no model call.
	// The gap lies before any running total, which still covers the fields it
	// states.
	if len(in.Calls) == 0 && s.OwnWorkUnavailableReason == "" {
		in.Gaps = append(in.Gaps, analysis.AccountedGap{Gap: accounting.Gap{
			Position: accounting.At(0), Ref: logref.Ref{Log: s.Logs[0]},
			Reason: fmt.Sprintf("%s records no token_usage_record, so its model calls are unknown", s.Logs[0]),
		}})
	}
	if s.Cumulative != nil {
		in.Cumulative = &accounting.Cumulative{
			Position: accounting.At(int64(s.Cumulative.Line)),
			Ref:      s.Cumulative.Ref,
			Proof:    cumulativeProof(s, skipped, history),
			Usage:    accountingUsage(s.Cumulative.Usage),
		}
	}
	return in
}

// cumulativeProof states why the highest running total counts this log's own
// work from zero, or is empty when it is not proven: the thread's history
// marker names no fork to restart from, the fork point is unknown, or a
// skipped record follows the total and could have held a higher one.
func cumulativeProof(s *analysis.Session, skipped []analysis.AccountedGap, history logHistory) string {
	for _, g := range skipped {
		if g.Ref.Line > s.Cumulative.Line {
			return ""
		}
	}
	switch {
	case s.OwnWorkUnavailableReason != "":
		return ""
	case history.marked && history.forked:
		return "a fork's running total restarts at zero for its own work"
	case history.marked, history.forked:
		// A history marker without forked_from_id can leave inherited history in
		// the total, and a fork with no marker has no fork point.
		return ""
	}
	return "the log's running total counts its own work from zero"
}
