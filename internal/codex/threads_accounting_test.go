package codex_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

const (
	rootThread   = "01a20000-0000-7000-8000-000000000001"
	earlyThread  = "01a20000-0000-7000-8000-000000000030"
	nestedThread = "01a20000-0000-7000-8000-000000000031"
)

// accountingOf builds the accounting of s as the placement step would receive
// it, with every running total the readers state.
func accountingOf(s *analysis.Session) *accounting.Accounting {
	var b accounting.Builder
	for _, c := range s.Accounting.Calls {
		b.AddModelCall(c.ModelCall)
	}
	for _, g := range s.Accounting.Gaps {
		b.AddGap(g.Gap)
	}
	if s.Accounting.Cumulative != nil {
		b.AddCumulative(*s.Accounting.Cumulative)
	}
	for _, c := range s.Accounting.RunCumulatives {
		b.AddCumulative(c)
	}
	return b.Build()
}

// coverageGaps returns the gaps of s other than the unknown calls of logs that
// record only a running total, as the token_count fixtures do.
func coverageGaps(s *analysis.Session) []analysis.AccountedGap {
	var gaps []analysis.AccountedGap
	for _, g := range s.Accounting.Gaps {
		if !strings.Contains(g.Reason, "records no token_usage_record") {
			gaps = append(gaps, g)
		}
	}
	return gaps
}

func wantTotal(t *testing.T, name string, v accounting.Value, n int64) {
	t.Helper()
	if v.Basis == accounting.Unavailable || v.N != n {
		t.Errorf("%s = %+v, want %d", name, v, n)
	}
}

func wantUnavailable(t *testing.T, name string, v accounting.Value, reasonPart string) {
	t.Helper()
	if v.Basis != accounting.Unavailable || !strings.Contains(v.Reason, reasonPart) {
		t.Errorf("%s = %+v, want unavailable with a reason naming %q", name, v, reasonPart)
	}
}

// threadFile copies a thread fixture to a new rollout, replacing its thread id
// and appending extra lines.
func threadFile(t *testing.T, fixture, oldID, newID string, extra ...string) string {
	t.Helper()
	data, err := os.ReadFile(codexFixture(fixture))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), oldID, newID, 1)
	text += strings.Join(extra, "\n") + "\n"
	path := filepath.Join(t.TempDir(), fixture)
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestThreadsBecomeRunsAndAnUnverifiableThreadIsAGapOnItsRunOnly(t *testing.T) {
	root := read(t, codexFixture("spawn-root.jsonl"))
	early := codexFixture("spawn-early.jsonl")
	nested := codexFixture("spawn-nested-early.jsonl")
	// A thread with an unreadable record cannot be included.
	const skippedID = "01a20000-0000-7000-8000-0000000000aa"
	skipped := threadFile(t, "spawn-nested-late.jsonl", "01a20000-0000-7000-8000-000000000034", skippedID, "not json")
	codex.ReadThreads(root, []string{early, nested, skipped})

	if len(root.SubagentRuns) != 2 {
		t.Fatalf("runs = %d, want the thread and its nested thread only", len(root.SubagentRuns))
	}
	for id, wantTotalTokens := range map[string]int64{earlyThread: 200, nestedThread: 400} {
		var run *analysis.SubagentRun
		for _, r := range root.SubagentRuns {
			if r.ID == id {
				run = r
			}
		}
		if run == nil {
			t.Fatalf("no run for thread %s", id)
		}
		c := root.Accounting.RunCumulatives
		var found bool
		for _, cum := range c {
			if cum.Scope == accounting.RunLog(accounting.RunKey(id)) {
				found = true
				if cum.Ref.Log != run.Log || cum.Proof == "" {
					t.Errorf("run %s running total = %+v, want its own log with a proof", id, cum)
				}
				wantAmount(t, "run "+id+" running total", cum.Usage.Total, wantTotalTokens, accounting.Recorded)
			}
		}
		if !found {
			t.Errorf("run %s has no running total in %+v", id, c)
		}
	}

	gaps := coverageGaps(root)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want only the unverifiable thread's", gaps)
	}
	g := gaps[0]
	if g.Scope != accounting.RunLog(skippedID) || g.Placement != (accounting.Placement{}) || g.Ref.Log != skipped ||
		!strings.Contains(g.Reason, "1 records could not be read") {
		t.Errorf("gap = %+v, want an unplaced gap on run %s naming its unreadable record", g, skippedID)
	}

	// The fixture's spawning thread is missing, so no root spawn is provable.
	if g.Run == nil || g.Run.ID != skippedID || g.Run.Log != skipped || g.Run.RootTurn != nil ||
		!strings.Contains(g.Run.RootTurnUnavailableReason, "immediate parent rollout could not be verified") {
		t.Errorf("gap run = %+v, want run %s with the reason its root turn is unresolved", g.Run, skippedID)
	}

	a := accountingOf(root)
	wantTotal(t, "main thread", a.Totals(accounting.MainThread()).Total, 900)
	wantTotal(t, "included run", a.Totals(accounting.Run(earlyThread)).Total, 200)
	wantTotal(t, "nested run", a.Totals(accounting.Run(nestedThread)).Total, 400)
	wantUnavailable(t, "unverifiable run", a.Totals(accounting.Run(skippedID)).Total, "1 records could not be read")
	wantUnavailable(t, "all runs", a.Totals(accounting.AllRuns()).Total, "1 records could not be read")
	wantUnavailable(t, "session", a.Totals(accounting.Session()).Total, "1 records could not be read")
}

// Catches the spawning turn of an excluded thread being lost, which would make
// every turn's totals unavailable instead of its own.
func TestExcludedThreadGapLinksItsSpawningTurn(t *testing.T) {
	root := read(t, codexFixture("spawn-root.jsonl"))
	early := codexFixture("spawn-early.jsonl")
	const skippedID = "01a20000-0000-7000-8000-0000000000aa"
	skipped := threadFile(t, "spawn-nested-early.jsonl", nestedThread, skippedID, "not json")
	codex.ReadThreads(root, []string{early, skipped})

	if len(root.SubagentRuns) != 1 || root.SubagentRuns[0].ID != earlyThread {
		t.Fatalf("runs = %+v, want the readable thread only", root.SubagentRuns)
	}
	gaps := coverageGaps(root)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want only the excluded thread's", gaps)
	}
	run := gaps[0].Run
	if run == nil || run.ID != skippedID || run.Log != skipped || run.CallID != "call_nested_early" {
		t.Fatalf("gap run = %+v, want run %s with its spawning call", run, skippedID)
	}
	if run.RootTurn != root.Turns[0] || run.RootTurnUnavailableReason != "" {
		t.Errorf("gap root turn = %+v, reason = %q, want the session's turn-root", run.RootTurn, run.RootTurnUnavailableReason)
	}
	if gaps[0].Placement != (accounting.Placement{}) {
		t.Errorf("gap placement = %+v, want it left unset", gaps[0].Placement)
	}
}

func TestUnreadableThreadMetadataAndARepeatedThreadIdAreGapsOfUnknownPlacement(t *testing.T) {
	root := read(t, codexFixture("spawn-root.jsonl"))
	early := codexFixture("spawn-early.jsonl")
	dir := t.TempDir()
	unreadable := filepath.Join(dir, "no-meta.jsonl")
	if err := os.WriteFile(unreadable, []byte("{\"type\":\"event_msg\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	repeated := threadFile(t, "spawn-early.jsonl", "01a20000-0000-7000-8000-000000000030", earlyThread)
	codex.ReadThreads(root, []string{unreadable, early, repeated})

	if len(root.SubagentRuns) != 1 || root.SubagentRuns[0].ID != earlyThread {
		t.Fatalf("runs = %+v, want the first rollout of the repeated thread only", root.SubagentRuns)
	}
	gaps := coverageGaps(root)
	if len(gaps) != 2 {
		t.Fatalf("gaps = %+v, want one per unreadable and repeated rollout", gaps)
	}
	for i, tc := range []struct{ log, reason string }{
		{unreadable, "no readable session_meta record"},
		{repeated, "multiple rollouts record thread " + earlyThread},
	} {
		g := gaps[i]
		if g.Ref != (logref.Ref{Log: tc.log}) || g.Placement != accounting.Unknown(g.Reason) || !strings.Contains(g.Reason, tc.reason) {
			t.Errorf("gap %d = %+v, want a gap of unknown placement on %s naming %q", i, g, tc.log, tc.reason)
		}
	}

	a := accountingOf(root)
	// The main thread's own log is complete; everything that could hold a
	// missing thread's work, and every turn that could hold it, is not.
	wantTotal(t, "main thread", a.Totals(accounting.MainThread()).Total, 900)
	wantUnavailable(t, "session", a.Totals(accounting.Session()).Total, "no readable session_meta record")
	wantUnavailable(t, "all runs", a.Totals(accounting.AllRuns()).Total, "no readable session_meta record")
	wantUnavailable(t, "a turn", a.Totals(accounting.Turn("turn-root")).Total, "")
}

func TestThreadSpawnedAfterTheCutoffAddsNothingAndAnUnplaceableThreadIsAGap(t *testing.T) {
	rootLog := codexFixture("spawn-root.jsonl")
	early := codexFixture("spawn-early.jsonl")
	late := codexFixture("spawn-late.jsonl")
	nestedLate := codexFixture("spawn-nested-late.jsonl")
	nested := codexFixture("spawn-nested-early.jsonl")
	cut := func(t *testing.T) *analysis.Session {
		t.Helper()
		s, err := codex.ReadBefore(rootLog, 6)
		if err != nil {
			t.Fatal(err)
		}
		s.Cutoff = &analysis.Cutoff{TurnID: "turn-request", Ref: logref.Ref{Log: rootLog, Line: 6}}
		return s
	}

	s := cut(t)
	codex.ReadThreads(s, []string{early, late, nestedLate, nested})
	if len(s.SubagentRuns) != 2 {
		t.Fatalf("runs = %d, want the early thread and its nested thread", len(s.SubagentRuns))
	}
	if gaps := coverageGaps(s); len(gaps) != 0 {
		t.Errorf("gaps = %+v, want none: threads spawned after the cutoff add nothing", gaps)
	}
	a := accountingOf(s)
	wantTotal(t, "session", a.Totals(accounting.Session()).Total, 100+200+400)
	wantTotal(t, "runs", a.Totals(accounting.AllRuns()).Total, 200+400)

	// Without its parent's rollout the nested thread cannot be placed.
	s = cut(t)
	codex.ReadThreads(s, []string{nested})
	gaps := coverageGaps(s)
	if len(s.SubagentRuns) != 0 || len(gaps) != 1 {
		t.Fatalf("runs = %d, gaps = %+v, want no run and one gap", len(s.SubagentRuns), gaps)
	}
	g := gaps[0]
	if g.Ref.Log != nested || g.Placement != accounting.Unknown(g.Reason) ||
		!strings.Contains(g.Reason, "Codex thread "+nestedThread+" cannot be placed before the request turn") {
		t.Errorf("gap = %+v, want a gap of unknown placement on %s naming the thread", g, nested)
	}
	a = accountingOf(s)
	wantTotal(t, "main thread", a.Totals(accounting.MainThread()).Total, 100)
	wantUnavailable(t, "session", a.Totals(accounting.Session()).Total, "cannot be placed before the request turn")
	wantUnavailable(t, "a turn", a.Totals(accounting.Turn("turn-early")).Total, "")
}
