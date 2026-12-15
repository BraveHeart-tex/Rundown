package analysis_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/claude"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

func record(line int) *logref.Ref {
	return &logref.Ref{Log: "main", Line: line, Timestamp: time.Unix(int64(line), 0)}
}

func expectMeasure(t *testing.T, m analysis.Measurement, basis analysis.Basis, value any, reason string) {
	t.Helper()
	if m.Basis != basis || m.Value != value || !strings.Contains(m.Reason, reason) ||
		(basis == analysis.Unavailable && m.Reason == "") {
		t.Errorf("measurement = %+v, want %s %v with reason containing %q", m, basis, value, reason)
	}
}

func TestTurnRowsKeepTimingIndependent(t *testing.T) {
	recorded, derived := int64(150), int64(2000)
	developer := &analysis.Turn{ID: "first", Started: record(1), Completed: record(2), DurationMS: &recorded, DurationBasis: analysis.Recorded}
	injected := &analysis.Turn{ID: "notification", Injected: true, Started: record(3), Completed: record(5), DurationMS: &derived, DurationBasis: analysis.Derived}
	open := &analysis.Turn{ID: "open", Started: record(6), ActivityEnd: record(8)}
	report := analysis.BuildTurnReport(&analysis.Session{Agent: "claude-code", TracksObservedActivity: true, Turns: []*analysis.Turn{developer, injected, open}})
	if len(report.Rows) != 3 {
		t.Fatalf("rows = %+v", report.Rows)
	}
	a, b, c := report.Rows[0], report.Rows[1], report.Rows[2]
	if a.ID != "first" || a.Kind != "developer" || a.Start == nil || *a.Start != *developer.Started ||
		a.Outcome != "completed" || b.Kind != "injected" || c.Outcome != "without-outcome" {
		t.Fatalf("unexpected turn identity or outcomes: %+v", report.Rows)
	}
	expectMeasure(t, a.Completion, analysis.Recorded, recorded, "")
	expectMeasure(t, b.Completion, analysis.Derived, derived, "")
	expectMeasure(t, c.Completion, analysis.Unavailable, nil, "outcome")
	expectMeasure(t, c.ObservedActivity, analysis.Derived, int64(2000), "")
}

func TestTurnRowsAttributeDistinctModelCallsAndTokenSplit(t *testing.T) {
	records := []string{
		`"type":"token_usage_record","payload":{"response_id":"startup","usage":{"total_tokens":4}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"first"}`,
		`"type":"token_usage_record","payload":{"response_id":"one","usage":{"input_tokens":15,"cached_input_tokens":5,"cache_write_input_tokens":7,"output_tokens":11,"total_tokens":26}}`,
		`"type":"token_usage_record","payload":{"response_id":"one","usage":{"input_tokens":15,"cached_input_tokens":5,"cache_write_input_tokens":7,"output_tokens":11,"total_tokens":26}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"second"}`,
		`"type":"token_usage_record","payload":{"response_id":"two","turn_id":"first","usage":{"input_tokens":12,"cached_input_tokens":4,"cache_write_input_tokens":6,"output_tokens":8,"total_tokens":20}}`,
	}
	s := readTurnRollout(t, records...)

	report := analysis.BuildTurnReport(s)
	if len(report.Rows) != 3 || report.Rows[0].Kind != "unattributed" {
		t.Fatalf("rows = %+v, want pre-turn work followed by two turns", report.Rows)
	}
	expectMeasure(t, report.Rows[0].Tokens.Total, analysis.Derived, int64(4), "")
	row := report.Rows[1]
	expectMeasure(t, row.ModelCalls, analysis.Derived, int64(2), "")
	expectMeasure(t, row.Tokens.UncachedInput, analysis.Derived, int64(5), "")
	expectMeasure(t, row.Tokens.CachedInput, analysis.Derived, int64(9), "")
	expectMeasure(t, row.Tokens.CacheWriteInput, analysis.Derived, int64(13), "")
	expectMeasure(t, row.Tokens.Output, analysis.Derived, int64(19), "")
	expectMeasure(t, row.Tokens.Total, analysis.Derived, int64(46), "")
	expectMeasure(t, report.Rows[2].ModelCalls, analysis.Derived, int64(0), "")
	if rows := analysis.BuildTurnReport(readTurnRollout(t, records[1:]...)).Rows; len(rows) != 2 || rows[0].ID != "first" {
		t.Fatalf("rows = %+v, want only the real turns", rows)
	}
}

func readTurnRollout(t *testing.T, records ...string) *analysis.Session {
	t.Helper()
	var log strings.Builder
	for i, record := range records {
		fmt.Fprintf(&log, "{\"timestamp\":\"2026-11-01T10:00:00Z\",\"ordinal\":%d,%s}\n", i, record)
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(log.String()), 0600); err != nil {
		t.Fatal(err)
	}
	session, err := codex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func TestTurnRowsCountFailedCallsByTheOwningCall(t *testing.T) {
	first := &analysis.Turn{ID: "first", Started: record(1)}
	second := &analysis.Turn{ID: "second", Started: record(4)}
	s := &analysis.Session{
		Agent: "codex", ToolResultsLinked: true, Turns: []*analysis.Turn{first, second},
		ToolCalls: []analysis.ToolCall{
			{Ref: *record(2), ID: "failed", Name: "exec"},
			{Ref: *record(5), ID: "success", Name: "exec", Turn: second},
		},
		ToolOutcomes: []analysis.ToolOutcome{
			{Ref: *record(6), CallID: "failed", Failed: true},
			{Ref: *record(7), CallID: "failed", Failed: true, FromOutput: true},
		},
	}
	rows := analysis.BuildTurnReport(s).Rows
	expectMeasure(t, rows[0].ToolCalls, analysis.Derived, int64(1), "")
	expectMeasure(t, rows[0].FailedCalls, analysis.Derived, int64(1), "")
	expectMeasure(t, rows[1].ToolCalls, analysis.Derived, int64(1), "")
	expectMeasure(t, rows[1].FailedCalls, analysis.Derived, int64(0), "")

	s.ToolCalls = append(s.ToolCalls, analysis.ToolCall{Ref: *record(3), ID: "failed", Name: "exec"})
	rows = analysis.BuildTurnReport(s).Rows
	expectMeasure(t, rows[0].ToolCalls, analysis.Derived, int64(2), "")
	expectMeasure(t, rows[0].FailedCalls, analysis.Unavailable, nil, "unique recorded tool call")
}

// accountedCall is a model call of run, or of the main thread when run is nil.
func accountedCall(ref logref.Ref, turn *analysis.Turn, run *analysis.SubagentRun, usage accounting.Usage) analysis.AccountedCall {
	scope := accounting.MainLog()
	if run != nil {
		scope = accounting.RunLog(accounting.RunKey(run.ID))
	}
	return analysis.AccountedCall{Turn: turn, Run: run, ModelCall: accounting.ModelCall{Scope: scope, Ref: ref, Usage: usage}}
}

// tokens is usage that records every field.
func tokens(uncached, cached, cacheWrite, output int64) accounting.Usage {
	n := func(v int64) accounting.Amount { return accounting.Present(v, accounting.Recorded) }
	input := uncached + cached + cacheWrite
	return accounting.Usage{Input: n(input), UncachedInput: n(uncached), CachedInput: n(cached), CacheWriteInput: n(cacheWrite),
		Output: n(output), ReasoningOutput: n(0), Total: n(input + output)}
}

func TestTurnRowsSeparateLinkedPreTurnAndUnassignedRunUsage(t *testing.T) {
	first := &analysis.Turn{ID: "first", Started: record(3)}
	second := &analysis.Turn{ID: "second", Started: record(7)}
	linked := &analysis.SubagentRun{ID: "linked", RootTurn: first, Turn: second}
	unknown := &analysis.SubagentRun{ID: "unknown", RootTurnUnavailableReason: "root spawn is ambiguous"}
	preTurn := &analysis.SubagentRun{ID: "startup", RootSpawn: record(2)}
	s := &analysis.Session{
		Agent: "codex", Logs: []string{"main"}, Turns: []*analysis.Turn{first, second},
		SubagentRuns: []*analysis.SubagentRun{linked, unknown, preTurn},
		Accounting: analysis.AccountingInput{
			Calls: []analysis.AccountedCall{
				accountedCall(*record(4), first, nil, tokens(1, 1, 1, 1)),
				// The linked run's own call is superseded by its running total.
				accountedCall(logref.Ref{Log: "linked", Line: 1}, nil, linked, tokens(0, 0, 0, 3)),
				accountedCall(logref.Ref{Log: "unknown", Line: 1}, nil, unknown, tokens(0, 0, 0, 50)),
				accountedCall(logref.Ref{Log: "startup", Line: 1}, nil, preTurn, tokens(0, 0, 0, 8)),
			},
			RunCumulatives: []accounting.Cumulative{{Scope: accounting.RunLog("linked"), Proof: "test", Usage: tokens(2, 4, 6, 8)}},
		},
	}
	report := analysis.BuildTurnReport(s)
	if len(report.Rows) != 3 || report.Rows[0].Kind != "unattributed" {
		t.Fatalf("rows = %+v, want an unattributed row for the proven pre-turn spawn", report.Rows)
	}
	pre, a, b := report.Rows[0], report.Rows[1], report.Rows[2]
	expectMeasure(t, pre.SubagentRuns, analysis.Derived, int64(1), "")
	expectMeasure(t, pre.Tokens.Total, analysis.Derived, int64(8), "")
	expectMeasure(t, a.SubagentRuns, analysis.Derived, int64(1), "")
	expectMeasure(t, a.SubagentTokens, analysis.Recorded, int64(20), "")
	expectMeasure(t, a.Tokens.Total, analysis.Derived, int64(24), "")
	expectMeasure(t, a.Tokens.UncachedInput, analysis.Derived, int64(3), "")
	expectMeasure(t, a.Tokens.CachedInput, analysis.Derived, int64(5), "")
	expectMeasure(t, a.Tokens.CacheWriteInput, analysis.Derived, int64(7), "")
	expectMeasure(t, a.Tokens.Output, analysis.Derived, int64(9), "")
	expectMeasure(t, a.ModelCalls, analysis.Derived, int64(1), "")
	expectMeasure(t, b.SubagentRuns, analysis.Derived, int64(0), "")
	expectMeasure(t, b.Tokens.Total, analysis.Derived, int64(0), "")
	expectMeasure(t, report.Unassigned.Runs, analysis.Derived, int64(1), "")
	expectMeasure(t, report.Unassigned.Tokens, analysis.Derived, int64(50), "")
	if !strings.Contains(report.Unassigned.Reason, "root spawn is ambiguous") {
		t.Errorf("unassigned reason = %q", report.Unassigned.Reason)
	}
}

func TestTurnRowsKeepMissingMeasurementEvidenceExplicit(t *testing.T) {
	s := readTurnRollout(t,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"a"}`,
		`"type":"token_usage_record","payload":{"response_id":"no-cache-write","turn_id":"a","usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"b"}`,
		`"type":"token_usage_record","payload":{"response_id":"no-usage","turn_id":"b"}`,
	)
	rows := analysis.BuildTurnReport(s).Rows
	expectMeasure(t, rows[0].Tokens.UncachedInput, analysis.Unavailable, nil, "cache_write_input_tokens")
	expectMeasure(t, rows[0].Tokens.CacheWriteInput, analysis.Unavailable, nil, "cache_write_input_tokens")
	expectMeasure(t, rows[0].Tokens.Total, analysis.Derived, int64(7), "")
	expectMeasure(t, rows[1].ModelCalls, analysis.Derived, int64(1), "")
	expectMeasure(t, rows[1].Tokens.Total, analysis.Unavailable, nil, "reports usage")

	path := filepath.Join(t.TempDir(), "claude.jsonl")
	log := `{"type":"user","sessionId":"s","promptId":"a","timestamp":"2026-11-01T10:00:00Z","message":{"content":"Run."}}
{"type":"assistant","timestamp":"2026-11-01T10:00:01Z","message":{"id":"msg_1","usage":{"input_tokens":4,"cache_read_input_tokens":0,"output_tokens":5}}}
`
	if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	row := analysis.BuildTurnReport(s).Rows[0]
	expectMeasure(t, row.Tokens.CacheWriteInput, analysis.Unavailable, nil, "cache_creation_input_tokens")
	expectMeasure(t, row.Tokens.Total, analysis.Unavailable, nil, "cache_creation_input_tokens")
	expectMeasure(t, row.Tokens.Output, analysis.Derived, int64(5), "")

	s.OwnWorkUnavailableReason = "inherited history boundary is unknown"
	report := analysis.BuildTurnReport(s)
	if report.Reason != s.OwnWorkUnavailableReason || len(report.Rows) != 0 {
		t.Errorf("report = %+v, want reason and no covered rows", report)
	}
}
