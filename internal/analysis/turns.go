package analysis

import (
	"sort"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// TurnReport contains resource rows for an already covered session, including
// any attached runs admitted by session resolution.
type TurnReport struct {
	Rows       []TurnRow
	Unassigned UnassignedRunUsage
	Reason     string

	// accounting is the session's accounting with its work placed in the rows.
	accounting *accounting.Accounting
}

type TurnRow struct {
	ID               string
	Kind             string
	Start            *logref.Ref
	Outcome          string
	Completion       Measurement
	ObservedActivity Measurement
	Tokens           TokenSplit
	ModelCalls       Measurement
	ToolCalls        Measurement
	FailedCalls      Measurement
	SubagentRuns     Measurement
	SubagentTokens   Measurement

	activityEnd     *logref.Ref
	largestResponse *responseTotal
}

type UnassignedRunUsage struct {
	Runs   Measurement
	Tokens Measurement
	Reason string
}

// BuildTurnReport summarizes covered work for turn-level consumers.
func BuildTurnReport(s *Session) TurnReport {
	placer := newTurnPlacer(s)
	acct := placer.place(s).build()
	report := TurnReport{accounting: acct}
	if reason := s.OwnWorkUnavailableReason; reason != "" {
		report.Reason = reason
		return report
	}
	rows := make([]TurnRow, 1, len(s.Turns)+1)
	rows[0] = unattributedRow()
	resources := make([]turnResources, len(s.Turns)+1)
	modelReason := countTurnModelCalls(s, placer, resources)
	toolReason, failureReason := countTurnTools(s, placer.ownership, resources)
	unassigned, unassignedReason := countTurnRuns(s, placer, resources)
	runReason := firstReason(s.ToolActivityUnavailableReason, unreadRecords(s))
	report.Unassigned = UnassignedRunUsage{
		Runs:   derivedCount("subagent_runs", "runs", unassigned, runReason),
		Tokens: accounted("subagent_total_tokens", "tokens", acct.Totals(accounting.UnassignedWork().RunsOnly()).Total),
		Reason: firstReason(unassignedReason, runReason),
	}
	for _, turn := range s.Turns {
		rows = append(rows, turnRow(s, turn))
	}
	callTotals := make(map[logref.Ref]int64, len(s.Accounting.Calls))
	for _, c := range s.Accounting.Calls {
		if total := c.Usage.Total.Value(); total.Basis != accounting.Unavailable {
			callTotals[c.Ref] = total.N
		}
	}
	for i := range rows {
		resource := resources[i]
		totals := acct.Totals(rowScope(i))
		rows[i].Tokens = tokenSplit(totals.Tokens)
		rows[i].largestResponse = largestResponse(totals.Sources, callTotals)
		rows[i].ModelCalls = derivedCount("model_calls", "calls", resource.models, modelReason)
		rows[i].ToolCalls = derivedCount("tool_calls", "calls", resource.tools, toolReason)
		rows[i].FailedCalls = derivedCount("failed_calls", "calls", resource.failed, failureReason)
		rows[i].SubagentRuns = derivedCount("subagent_runs", "runs", resource.runs, runReason)
		rows[i].SubagentTokens = accounted("subagent_total_tokens", "tokens", acct.Totals(rowScope(i).RunsOnly()).Total)
	}
	report.Rows = rows[1:]
	if resources[0].models > 0 || resources[0].tools > 0 || resources[0].runs > 0 {
		report.Rows = rows
	}
	return report
}

type turnResources struct {
	models int64
	tools  int64
	failed int64
	runs   int64
}

// responseTotal is one model response's total tokens.
type responseTotal struct {
	logref.Ref
	Total int64
}

// largestResponse returns the first of the calls at refs with the highest
// total, or nil when none has one.
func largestResponse(refs []logref.Ref, totals map[logref.Ref]int64) *responseTotal {
	var largest *responseTotal
	for _, ref := range refs {
		if total, ok := totals[ref]; ok && (largest == nil || total > largest.Total) {
			largest = &responseTotal{Ref: ref, Total: total}
		}
	}
	return largest
}

// countTurnModelCalls counts each row's main-thread calls and returns why the
// counts are unavailable: main-log work that is unread or in no known turn. A
// main-log call whose placement the reader set, an inline sidechain, is not a
// main-thread call.
func countTurnModelCalls(s *Session, placer turnPlacer, resources []turnResources) string {
	var reason string
	for _, g := range s.Accounting.Gaps {
		if g.Scope == accounting.MainLog() {
			reason = firstReason(reason, g.Reason)
		}
	}
	for _, c := range s.Accounting.Calls {
		if c.Scope != accounting.MainLog() || c.Placement != (accounting.Placement{}) {
			continue
		}
		if i, unplaced := placer.mainCallRow(c); i >= 0 {
			resources[i].models++
		} else {
			reason = firstReason(reason, unplaced)
		}
	}
	return reason
}

func countTurnTools(s *Session, ownership turnOwnership, resources []turnResources) (toolReason, failureReason string) {
	toolReason = firstReason(s.ToolActivityUnavailableReason, unreadRecords(s))
	// Child-log failures have their own scopes. Only main-log calls are
	// included in the turn's call and failed-call measurements.
	main := Session{Agent: s.Agent, ToolResultsLinked: s.ToolResultsLinked}
	for _, call := range s.ToolCalls {
		if call.Run != nil {
			continue
		}
		main.ToolCalls = append(main.ToolCalls, call)
		if i := ownership.row(call.Ref, call.Turn); i >= 0 {
			resources[i].tools++
		} else {
			toolReason = firstReason(toolReason, "tool call has no unique covered turn span")
		}
	}
	if toolReason != "" {
		return toolReason, toolReason
	}
	for _, outcome := range s.ToolOutcomes {
		if len(s.Logs) == 0 || outcome.Log == s.Logs[0] {
			main.ToolOutcomes = append(main.ToolOutcomes, outcome)
		}
	}
	failures, failureReason := linkedFailures(&main)
	for _, failure := range failures {
		i := ownership.row(failure.call.Ref, failure.call.Turn)
		resources[i].failed++
	}
	return toolReason, failureReason
}

func unreadRecords(s *Session) string {
	if s.RecordsSkipped > 0 {
		return "some covered log records could not be read"
	}
	return ""
}

type turnStart struct {
	line int
	row  int
}

type turnOwnership struct {
	rows   map[*Turn]int
	starts map[string][]turnStart
}

func newTurnOwnership(turns []*Turn) turnOwnership {
	ownership := turnOwnership{rows: make(map[*Turn]int), starts: make(map[string][]turnStart)}
	for i, turn := range turns {
		ownership.rows[turn] = i + 1
		if turn.Started != nil && turn.Started.Line > 0 {
			ref := turn.Started
			ownership.starts[ref.Log] = append(ownership.starts[ref.Log], turnStart{ref.Line, i + 1})
		}
	}
	for _, starts := range ownership.starts {
		sort.Slice(starts, func(i, j int) bool { return starts[i].line < starts[j].line })
	}
	return ownership
}

// row uses a proven link first, then log order. Zero denotes pre-turn work.
func (o turnOwnership) row(ref logref.Ref, turn *Turn) int {
	if turn != nil {
		if i, ok := o.rows[turn]; ok {
			return i
		}
		return -1
	}
	if ref.Log == "" || ref.Line <= 0 {
		return -1
	}
	starts := o.starts[ref.Log]
	i := sort.Search(len(starts), func(i int) bool { return starts[i].line > ref.Line })
	switch {
	case i == 0:
		if len(starts) == 0 && len(o.rows) != 0 {
			return -1
		}
		return 0
	case i >= 2 && starts[i-2].line == starts[i-1].line:
		return -1
	default:
		return starts[i-1].row
	}
}

func unattributedRow() TurnRow {
	const reason = "pre-turn work has no turn timing"
	return TurnRow{
		Kind:             "unattributed",
		Completion:       unavailable("completion_duration_ms", "ms", reason),
		ObservedActivity: unavailable("observed_activity_ms", "ms", reason),
	}
}

func firstReason(reasons ...string) string {
	for _, reason := range reasons {
		if reason != "" {
			return reason
		}
	}
	return ""
}

func turnRow(s *Session, turn *Turn) TurnRow {
	row := TurnRow{ID: turn.ID, Start: turn.Started, activityEnd: turn.ActivityEnd, Kind: "developer", Outcome: "without-outcome"}
	if turn.Injected {
		row.Kind = "injected"
	}
	switch {
	case turn.Completed != nil:
		row.Outcome = "completed"
		row.Completion = unavailable("completion_duration_ms", "ms", "the completed turn has no available duration")
		if turn.DurationMS != nil {
			row.Completion = Measurement{Name: "completion_duration_ms", Unit: "ms", Value: *turn.DurationMS, Basis: turn.DurationBasis}
		}
	case turn.Aborted != nil:
		row.Outcome = "interrupted"
		row.Completion = unavailable("completion_duration_ms", "ms", "the turn was interrupted")
	default:
		row.Completion = unavailable("completion_duration_ms", "ms", "the turn has no recorded outcome")
	}
	activityReason := missingActivity(turn)
	if !s.TracksObservedActivity {
		activityReason = "observed activity endpoints are unavailable for this log source"
	}
	var activityMS int64
	if activityReason == "" {
		activityMS = turn.ActivityEnd.Timestamp.Sub(turn.Started.Timestamp).Milliseconds()
	}
	row.ObservedActivity = derivedCount("observed_activity_ms", "ms", activityMS, activityReason)
	return row
}

func derivedCount(name, unit string, value int64, reason string) Measurement {
	if reason != "" {
		return unavailable(name, unit, reason)
	}
	return Measurement{Name: name, Unit: unit, Basis: Derived, Value: value}
}
