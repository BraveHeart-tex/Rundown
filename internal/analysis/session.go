// Package analysis holds the provider-neutral session model and the report
// semantics built on it. Provider readers produce a Session; Build turns it
// into findings that the CLI renders as text or JSON.
package analysis

import (
	"fmt"
	"strings"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// Turn is one unit of agent work started by a request.
type Turn struct {
	ID string
	// Injected marks a turn started by input the coding agent injected,
	// such as a background-task notification, rather than a developer prompt.
	Injected  bool
	Started   *logref.Ref
	Completed *logref.Ref
	Aborted   *logref.Ref
	// ActivityEnd is the last eligible record after the start in log order.
	ActivityEnd *logref.Ref
	// DurationMS is the recorded or derived duration of a completed turn.
	DurationMS    *int64
	DurationBasis Basis
}

// TokenUsage is a set of reported token counts.
type TokenUsage struct {
	Input             int64
	UncachedInput     int64
	CachedInput       int64
	CacheWriteInput   int64
	CacheWriteMissing bool
	Output            int64
	ReasoningOutput   int64
	Total             int64
}

// UsageRecord is token usage reported at one point in a log.
type UsageRecord struct {
	logref.Ref
	ResponseID string
	Usage      TokenUsage
	// RecordedTurnID is the explicit turn ID, when the response records one
	// consistently. Turn is the resolved turn in this record's own log.
	RecordedTurnID        string
	Turn                  *Turn
	TurnUnavailableReason string
	// Run is the subagent run that made the response, or nil for the main
	// thread.
	Run *SubagentRun
}

// ModelResponse is evidence of one model response, even when usage is absent.
type ModelResponse struct {
	// Ref locates the covered evidence used to place the response.
	logref.Ref
	ResponseID string
	// Usage is the source's retained usage record, or nil when absent.
	Usage *UsageRecord
	// A nil Turn with no unlinked reason denotes pre-turn work.
	Turn               *Turn
	TurnUnlinkedReason string
}

// SubagentRun is one subagent's work that the source logs apart from the
// main thread, such as a Claude Code subagent log.
type SubagentRun struct {
	// ID is the source's id for the subagent.
	ID     string
	Log    string
	Source string
	// Cumulative covers only this run's own work.
	Cumulative *UsageRecord
	// Responses holds usage from this log before session-wide deduplication,
	// each record's Run set to this run. Responses without usage are absent;
	// ResponsesWithoutUsage counts them.
	Responses             []UsageRecord
	ResponsesWithoutUsage int
	// CallID names the spawning call and Turn holds its turn, when recorded.
	CallID string
	Turn   *Turn
	// SpawnTool overrides the default Agent tool name for evidence.
	SpawnTool string
	// UnlinkedReason explains why the run has no spawning call.
	UnlinkedReason string
	// RootSpawn locates the verified spawning call in the selected root log.
	RootSpawn *logref.Ref
	// RootTurn is the spawning turn in the selected Codex root session.
	// RootTurnUnavailableReason explains an unresolved root attribution.
	RootTurn                  *Turn
	RootTurnUnavailableReason string
	// ReviewedTurnID is the root turn a run without a spawning call names
	// in its task_started root_turn_id and turn_attribution.parent_turn_id.
	ReviewedTurnID string
}

// ToolCall is a tool invocation recorded by the source.
type ToolCall struct {
	logref.Ref
	Name string
	// ID is the source's call id, when recorded.
	ID string
	// Turn is the turn the call was made in, or nil before any turn.
	Turn *Turn
	// Run is the subagent run that made the call, or nil for the main thread.
	Run *SubagentRun
	// ResponseID is the UsageRecord.ResponseID of the response that issued
	// the call in its log, when the source links them.
	ResponseID string
	// Input summarizes the recorded tool input when the source provides it.
	Input string
}

// ToolOutcome is a recorded completion status for tool work.
type ToolOutcome struct {
	logref.Ref
	Kind   string
	Failed bool
	// Detail describes a failure in the source's own terms. When empty,
	// the evidence reads "<Kind> recorded status failed".
	Detail string
	// CallID is the ID of the ToolCall this outcome completes, when recorded.
	CallID string
	// FromOutput marks a failure read from the tool's output text rather
	// than a recorded status. It counts as a failed call, not a failed item.
	FromOutput bool
	// DenialSource names who or what refused the call, when recorded.
	DenialSource string
	// Error, ExitCode, and OutputEmpty describe recorded failure output.
	Error       string
	ExitCode    *int
	OutputEmpty bool
	// ResultChars counts the characters of the result's text content.
	// ResultImages and ResultImageBytes count its image blocks and their
	// encoded bytes apart from the text.
	ResultChars      int64
	ResultImages     int
	ResultImageBytes int64
	// DurationMS is the call's duration as its output records it, when it
	// does; tool-hotspots prefers it to the record timestamp gap.
	DurationMS *int64
	// StatusOnly marks an outcome read from a status record rather than the
	// call's result: tool-hotspots neither times nor sizes it.
	StatusOnly bool
}

// CostRecord is a dollar estimate the source recorded for usage at one point
// in a log.
type CostRecord struct {
	logref.Ref
	USD float64
}

// CostSnapshot is the latest covered source snapshot of aggregate cost and timing.
type CostSnapshot struct {
	logref.Ref
	USD                float64
	UnavailableReason  string
	ProcessStartReason string
	API                SnapshotDuration
	APIWithoutRetries  SnapshotDuration
	Tool               SnapshotDuration
}

// SnapshotDuration is a source-reported duration or the reason it is unavailable.
type SnapshotDuration struct {
	MS     int64
	Reason string
}

// AccountedCall is a model call the reader resolved, with the reader's links
// to the session's turns and runs. Its placement is left unset unless the
// reader names an exception.
type AccountedCall struct {
	accounting.ModelCall
	// Turn is the main-thread turn the call was made in. A nil Turn with no
	// TurnUnlinkedReason denotes pre-turn work, and so does a call in a run:
	// the run's own Turn links its spawning call.
	Turn *Turn
	// TurnUnlinkedReason explains why a main-thread call has no turn link.
	TurnUnlinkedReason string
	// Run is the subagent run that made the call, or nil for the main thread.
	Run *SubagentRun
}

// AccountedGap is a coverage gap the reader declared, with the reader's links.
type AccountedGap struct {
	accounting.Gap
	// Run is the subagent run whose log the gap lies in. It is nil for a gap
	// in the main log and for one on a run log with no run, such as an
	// unlistable subagent directory.
	Run *SubagentRun
}

// AccountingInput is what a reader states for token accounting: each model
// call once per log, in log order, the coverage gaps, and the running total a
// log records. Readers fill it from the same parsed values as the usage fields
// above.
type AccountingInput struct {
	Calls []AccountedCall
	Gaps  []AccountedGap
	// Cumulative is the log's highest running total with the reader's proof
	// that it covers the log's own work, or nil when the log records none.
	// Accounting rejects it when the proof is empty.
	Cumulative *accounting.Cumulative
	// RunCumulatives holds the running total of each included run's log,
	// scoped to its run, under the same proof rule as Cumulative.
	RunCumulatives []accounting.Cumulative
}

// build returns the accounting of the input, with each reason that comes from
// a run naming the run. Calls and gaps left unplaced stay so, which only the
// scopes made of whole logs can total.
func (in AccountingInput) build() *accounting.Accounting {
	var b accounting.Builder
	for _, c := range in.Calls {
		if c.Run != nil {
			c.Usage = runUsage(c.Run, c.Usage)
		}
		b.AddModelCall(c.ModelCall)
	}
	for _, g := range in.Gaps {
		if g.Run != nil {
			g.Reason = runReason(g.Run, g.Reason)
		}
		b.AddGap(g.Gap)
	}
	if in.Cumulative != nil {
		b.AddCumulative(*in.Cumulative)
	}
	for _, c := range in.RunCumulatives {
		b.AddCumulative(c)
	}
	return b.Build()
}

// runReason is reason naming run, unless it already does.
func runReason(run *SubagentRun, reason string) string {
	name := "subagent run " + run.ID
	if strings.Contains(reason, name) {
		return reason
	}
	return name + ": " + reason
}

// runUsage is u, a call of run, with the reason of each absent field naming run.
func runUsage(run *SubagentRun, u accounting.Usage) accounting.Usage {
	for _, a := range []*accounting.Amount{&u.Input, &u.UncachedInput, &u.CachedInput, &u.CacheWriteInput,
		&u.Output, &u.ReasoningOutput, &u.Total} {
		if v := a.Value(); v.Basis == accounting.Unavailable {
			*a = accounting.Absent(runReason(run, v.Reason))
		}
	}
	return u
}

// runsUnavailableReason explains why the included runs cannot be counted, or
// is empty when they can. A gap on a run log without a position hides the
// whole log, so whether it holds an included run is unknown; a positioned gap
// lies within a run that is included.
func (in AccountingInput) runsUnavailableReason() string {
	for _, g := range in.Gaps {
		if g.Scope != accounting.MainLog() && g.Position == (accounting.Position{}) {
			return g.Reason
		}
	}
	return ""
}

// Session is everything a provider reader extracted from a session's logs.
type Session struct {
	ID           string
	Agent        string
	CWD          string
	AgentVersion string
	Logs         []string
	// Thread reports a session the coding agent started on another
	// session's behalf, such as a subagent or review thread. Listings and
	// Last skip it.
	Thread bool

	// OwnWorkUnavailableReason explains why the session's own turns, tool
	// calls, failures and tokens cannot be separated from inherited history.
	// When set, those findings and the coverage turn counts are unavailable.
	OwnWorkUnavailableReason string

	// TracksObservedActivity reports whether the reader tracks turn endpoints.
	TracksObservedActivity bool

	RecordsRead    int
	RecordsSkipped int
	First, Last    *logref.Ref

	Turns []*Turn
	// Responses holds per-response usage, one entry per distinct response.
	Responses []UsageRecord
	// MainThreadResponses holds distinct model responses from the selected log.
	MainThreadResponses []ModelResponse
	// Cumulative is the highest running total for the selected log.
	Cumulative *UsageRecord
	// UsageUnavailableReason explains why the session's token usage cannot
	// be totaled, such as a subagent log that cannot be read.
	UsageUnavailableReason string
	// SubagentRuns holds attached runs and their usage evidence.
	SubagentRuns []*SubagentRun
	// ReasoningUnavailableReason explains why reasoning output token counts
	// are missing even though other usage is recorded.
	ReasoningUnavailableReason string
	// Accounting is the reader's token accounting input.
	Accounting AccountingInput

	ToolCalls    []ToolCall
	ToolOutcomes []ToolOutcome
	// ToolActivityUnavailableReason explains a gap in tool calls or outcomes.
	ToolActivityUnavailableReason string
	// ToolResultsLinked reports that the reader links every tool outcome it
	// can to its call through CallID.
	ToolResultsLinked bool
	// DenialsUnavailableReason explains why the source records no
	// permission denial signal.
	DenialsUnavailableReason string
	// CallResponsesUnavailableReason explains why tool calls carry no
	// ResponseID.
	CallResponsesUnavailableReason string

	// Costs holds source-reported cost estimates, one per distinct response.
	Costs []CostRecord
	// CostSnapshot takes precedence over per-response costs when present.
	CostSnapshot *CostSnapshot
	// CostUnavailableReason explains why the source records no cost estimate.
	CostUnavailableReason string

	// Queued holds records that queue developer input for a later turn.
	// Queued injected input is not developer input and is left out.
	Queued []logref.Ref
	// Cutoff, when set, is the start of the turn that requested this
	// current-conversation analysis. The session holds only records before it.
	Cutoff *Cutoff
}

func (s *Session) toolActivityUnavailableReason() string {
	if s.OwnWorkUnavailableReason != "" {
		return s.OwnWorkUnavailableReason
	}
	return s.ToolActivityUnavailableReason
}

// Cutoff is the start record of the turn that requested a
// current-conversation analysis.
type Cutoff struct {
	TurnID string
	logref.Ref
}

// RequestTurn returns the turn of a live session that requested its
// current-conversation analysis: the last developer turn, which must have a
// recorded start, no established outcome, and no input queued after its start.
// Otherwise it returns why the cutoff cannot be established.
func RequestTurn(s *Session) (*Turn, string) {
	var t *Turn
	for i := len(s.Turns) - 1; i >= 0 && t == nil; i-- {
		if !s.Turns[i].Injected {
			t = s.Turns[i]
		}
	}
	if t == nil || t.Started == nil {
		return nil, "the live log records no start for the request turn"
	}
	if t.Completed != nil || t.Aborted != nil {
		return nil, "the live log's last turn already has an established outcome, so it is not the request turn"
	}
	for _, q := range s.Queued {
		if q.Line > t.Started.Line {
			return nil, fmt.Sprintf("input was queued after the request turn started (%s line %d), so where the request turn starts is unclear", q.Record, q.Line)
		}
	}
	return t, ""
}
