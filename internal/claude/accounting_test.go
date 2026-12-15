package claude_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/claude"
)

const fixtures = "../cli/testdata/claude"

// accountingOf builds the accounting a session's reader input describes.
func accountingOf(s *analysis.Session) *accounting.Accounting {
	var b accounting.Builder
	for _, c := range s.Accounting.Calls {
		b.AddModelCall(c.ModelCall)
	}
	for _, g := range s.Accounting.Gaps {
		b.AddGap(g.Gap)
	}
	return b.Build()
}

// inTurn builds the accounting of s with the placement of every call and gap
// the reader leaves unset in turn t, as the placement step would.
func inTurn(s *analysis.Session, t accounting.TurnKey) *accounting.Accounting {
	var b accounting.Builder
	for _, c := range s.Accounting.Calls {
		if c.Placement == (accounting.Placement{}) {
			c.Placement = accounting.InTurn(t)
		}
		b.AddModelCall(c.ModelCall)
	}
	for _, g := range s.Accounting.Gaps {
		if g.Placement == (accounting.Placement{}) {
			g.Placement = accounting.InTurn(t)
		}
		b.AddGap(g.Gap)
	}
	return b.Build()
}

func callByID(t *testing.T, s *analysis.Session, id string) analysis.AccountedCall {
	t.Helper()
	for _, c := range s.Accounting.Calls {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no model call %q in %d calls", id, len(s.Accounting.Calls))
	return analysis.AccountedCall{}
}

// want asserts one amount: present with n and basis, or absent.
func want(t *testing.T, name string, a accounting.Amount, n int64, basis accounting.Basis) {
	t.Helper()
	if v := a.Value(); v.Basis != basis || (basis != accounting.Unavailable && v.N != n) {
		t.Errorf("%s = %+v, want %d %s", name, v, n, basis)
	}
}

func TestReadCollapsesRecordsOfOneResponseIntoOneCall(t *testing.T) {
	path := writeLog(t, `{"type":"user","sessionId":"s1","timestamp":"2026-11-02T09:00:00Z","promptId":"t1","message":{"content":"Start"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_a","usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:02Z","message":{"id":"msg_a","usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":9}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:03Z","message":{"id":"msg_a","content":[{"type":"text","text":"no usage here"}]}}
{"type":"assistant","timestamp":"2026-11-02T09:00:04Z","requestId":"req_b","message":{"usage":{"input_tokens":2,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:05Z","message":{"model":"claude-sanitized","usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":3}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:06Z","message":{"model":"claude-sanitized","usage":{"input_tokens":4,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":4}}}
`)
	s, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	calls := s.Accounting.Calls
	if len(calls) != 4 {
		t.Fatalf("got %d calls, want 4: one per response, and a line id per call without a message or request id", len(calls))
	}
	for i, w := range []struct {
		id          string
		sessionWide bool
		line        int
		output      int64
	}{
		{"msg_a", true, 3, 9}, // the last record that reports usage, not the later one without
		{"req_b", true, 5, 2},
		{"line:6", false, 6, 3},
		{"line:7", false, 7, 4},
	} {
		c := calls[i]
		if c.ID != w.id || c.SessionWide != w.sessionWide || c.Ref.Line != w.line || c.Scope != accounting.MainLog() || c.Run != nil {
			t.Errorf("call %d = id %q session-wide %v line %d scope %v, want %+v", i, c.ID, c.SessionWide, c.Ref.Line, c.Scope, w)
		}
		want(t, w.id+" output", c.Usage.Output, w.output, accounting.Recorded)
	}
	if calls[0].Turn != s.Turns[0] || calls[0].TurnUnlinkedReason != "" {
		t.Errorf("call turn = %v (%q), want the request's turn", calls[0].Turn, calls[0].TurnUnlinkedReason)
	}
}

func TestReadStatesEachUsageFieldOfACall(t *testing.T) {
	path := writeLog(t, `{"type":"assistant","sessionId":"s1","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_missing","usage":{"input_tokens":5,"cache_read_input_tokens":7,"output_tokens":11}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:02Z","message":{"id":"msg_zero","usage":{"input_tokens":5,"cache_creation_input_tokens":0,"cache_read_input_tokens":7,"output_tokens":11,"output_tokens_details":{"thinking_tokens":3}}}}
`)
	s, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	missing := callByID(t, s, "msg_missing").Usage
	want(t, "missing uncached", missing.UncachedInput, 5, accounting.Recorded)
	want(t, "missing cached", missing.CachedInput, 7, accounting.Recorded)
	want(t, "missing output", missing.Output, 11, accounting.Recorded)
	for name, a := range map[string]accounting.Amount{"cache writes": missing.CacheWriteInput, "input": missing.Input, "total": missing.Total} {
		want(t, "missing "+name, a, 0, accounting.Unavailable)
		if r := a.Value().Reason; !strings.Contains(r, "cache_creation_input_tokens is missing") {
			t.Errorf("missing %s reason = %q, want it to name cache_creation_input_tokens", name, r)
		}
	}
	want(t, "missing reasoning", missing.ReasoningOutput, 0, accounting.Unavailable)

	zero := callByID(t, s, "msg_zero").Usage
	want(t, "zero cache writes", zero.CacheWriteInput, 0, accounting.Recorded)
	want(t, "zero input", zero.Input, 12, accounting.Derived)
	want(t, "zero total", zero.Total, 23, accounting.Derived)
	want(t, "zero reasoning", zero.ReasoningOutput, 3, accounting.Recorded)

	// Reasoning is absent for the one call alone: the other fields still total.
	totals := accountingOf(s).Totals(accounting.Session())
	if totals.ReasoningOutput.Basis != accounting.Unavailable || totals.Output.Basis == accounting.Unavailable {
		t.Errorf("session totals = %+v, want reasoning unavailable and output available", totals.Tokens)
	}
	if only := accountingOf(&analysis.Session{Accounting: analysis.AccountingInput{Calls: s.Accounting.Calls[1:]}}).Totals(accounting.Session()); only.ReasoningOutput.N != 3 {
		t.Errorf("reasoning of the call that records it = %+v, want 3", only.ReasoningOutput)
	}
}

func TestReadKeepsInlineSidechainCallsInTheMainLogWithUnknownPlacement(t *testing.T) {
	path := writeLog(t, `{"type":"user","sessionId":"s1","timestamp":"2026-11-02T09:00:00Z","promptId":"t1","message":{"content":"Start"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_main","usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}
{"type":"assistant","isSidechain":true,"timestamp":"2026-11-02T09:00:02Z","message":{"id":"msg_side_used","usage":{"input_tokens":2,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}}
{"type":"assistant","isSidechain":true,"timestamp":"2026-11-02T09:00:03Z","message":{"id":"msg_side_bare","content":[{"type":"text","text":"x"}]}}
`)
	s, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Accounting.Calls) != 3 {
		t.Fatalf("got %d calls, want 3", len(s.Accounting.Calls))
	}
	main := callByID(t, s, "msg_main")
	if main.Placement != (accounting.Placement{}) {
		t.Errorf("main-thread call placement = %+v, want it left unset", main.Placement)
	}
	for _, id := range []string{"msg_side_used", "msg_side_bare"} {
		c := callByID(t, s, id)
		if c.Scope != accounting.MainLog() || c.Run != nil || c.Placement == (accounting.Placement{}) || !strings.Contains(c.TurnUnlinkedReason, "inline sidechain") {
			t.Errorf("%s = scope %v run %v placement %+v turn reason %q, want a main-log call with unknown placement and a reason", id, c.Scope, c.Run, c.Placement, c.TurnUnlinkedReason)
		}
	}
	if v := callByID(t, s, "msg_side_bare").Usage.Output.Value(); v.Basis != accounting.Unavailable {
		t.Errorf("call without usage output = %+v, want absent", v)
	}
	// Unknown placement holds every turn's totals back, not the session's.
	// The placement step is not this reader's: put every call it leaves unset in the turn.
	if v := inTurn(s, "t1").Totals(accounting.Turn("t1")).Output; v.Basis != accounting.Unavailable || !strings.Contains(v.Reason, "inline sidechain") {
		t.Errorf("turn output = %+v, want unavailable for the inline sidechain call", v)
	}

	// A sidechain record in a subagent log is that run's own call.
	runs, err := claude.Read(filepath.Join(fixtures, "subagents/7c1a0000-0000-4000-8000-000000000010.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range runs.Accounting.Calls {
		if c.Run == nil {
			continue
		}
		if c.Scope != accounting.RunLog(accounting.RunKey(c.Run.ID)) || c.Placement != (accounting.Placement{}) || c.TurnUnlinkedReason != "" {
			t.Errorf("run call %s = scope %v placement %+v turn reason %q, want its run's log and no placement", c.ID, c.Scope, c.Placement, c.TurnUnlinkedReason)
		}
	}
	if c := callByID(t, runs, "msg_s1"); c.Run == nil || c.Run.ID != "a1" || !c.SessionWide {
		t.Errorf("run call msg_s1 = %+v, want a1's session-wide call", c)
	}
}

// Catches a record Claude Code wrote itself counted as a run's model call, or
// replacing the usage of the real response that shares its id.
func TestReadLeavesSyntheticRecordsOutOfARunsCalls(t *testing.T) {
	path := writeLog(t, `{"type":"user","sessionId":"s1","timestamp":"2026-11-02T09:00:00Z","promptId":"t1","message":{"content":"Start"}}
`)
	dir := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const zero = `"model":"<synthetic>","usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}`
	run := `{"type":"assistant","isSidechain":true,"sessionId":"s1","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_notice",` + zero + `}}
{"type":"assistant","isSidechain":true,"sessionId":"s1","timestamp":"2026-11-02T09:00:02Z","message":{"id":"msg_shared",` + zero + `}}
{"type":"assistant","isSidechain":true,"sessionId":"s1","timestamp":"2026-11-02T09:00:03Z","message":{"id":"msg_shared","model":"claude-sanitized","usage":{"input_tokens":5,"cache_creation_input_tokens":0,"cache_read_input_tokens":7,"output_tokens":11,"output_tokens_details":{"thinking_tokens":3}}}}
{"type":"assistant","isSidechain":true,"sessionId":"s1","timestamp":"2026-11-02T09:00:04Z","message":{"id":"msg_shared",` + zero + `}}
`
	if err := os.WriteFile(filepath.Join(dir, "agent-a1.jsonl"), []byte(run), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Accounting.Calls) != 1 {
		t.Errorf("got %d calls, want only msg_shared", len(s.Accounting.Calls))
	}
	c := callByID(t, s, "msg_shared")
	if c.Run == nil || c.Run.ID != "a1" || c.Ref.Line != 3 {
		t.Errorf("msg_shared = scope %v line %d, want run a1's call at its real record, line 3", c.Scope, c.Ref.Line)
	}
	want(t, "total", c.Usage.Total, 23, accounting.Derived)
	want(t, "reasoning", c.Usage.ReasoningOutput, 3, accounting.Recorded)
}

func TestReadDeclaresGapsAtTheirNarrowestScope(t *testing.T) {
	// A subagent log that cannot be read is a gap on its run.
	unreadable, err := claude.Read(filepath.Join(fixtures, "unreadable-subagent/7c1a0000-0000-4000-8000-000000000011.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(unreadable.Accounting.Gaps) != 1 {
		t.Fatalf("got %d gaps, want 1: %+v", len(unreadable.Accounting.Gaps), unreadable.Accounting.Gaps)
	}
	g := unreadable.Accounting.Gaps[0]
	if g.Scope != accounting.RunLog("b1") || g.Run == nil || g.Run.ID != "b1" || !strings.Contains(g.Reason, "cannot be read") {
		t.Errorf("unreadable run gap = %+v", g)
	}
	acct := accountingOf(unreadable)
	if v := acct.Totals(accounting.MainThread()).Total; v.Basis == accounting.Unavailable {
		t.Errorf("main-thread total = %+v, want available beside an unreadable run", v)
	}
	if v := acct.Totals(accounting.Session()).Total; v.Basis != accounting.Unavailable {
		t.Errorf("session total = %+v, want unavailable with a run unread", v)
	}

	// A subagent directory that cannot be listed is a gap on a run log of its own.
	main := filepath.Join(t.TempDir(), "session.jsonl")
	log := `{"type":"assistant","sessionId":"s1","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_1","usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}` + "\n"
	if err := os.WriteFile(main, []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(strings.TrimSuffix(main, ".jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(strings.TrimSuffix(main, ".jsonl"), "subagents"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	unlistable, err := claude.Read(main)
	if err != nil {
		t.Fatal(err)
	}
	if len(unlistable.Accounting.Gaps) != 1 {
		t.Fatalf("got %d gaps, want 1: %+v", len(unlistable.Accounting.Gaps), unlistable.Accounting.Gaps)
	}
	g = unlistable.Accounting.Gaps[0]
	if g.Scope == accounting.MainLog() || g.Run != nil || g.Placement == (accounting.Placement{}) || !strings.Contains(g.Reason, "cannot be listed") {
		t.Errorf("unlistable directory gap = %+v, want a run-scoped gap with unknown placement", g)
	}
	acct = accountingOf(unlistable)
	if v := acct.Totals(accounting.MainThread()).Total; v.Basis == accounting.Unavailable {
		t.Errorf("main-thread total = %+v, want available beside an unlistable directory", v)
	}
	if v := acct.Totals(accounting.Session()).Total; v.Basis != accounting.Unavailable {
		t.Errorf("session total = %+v, want unavailable", v)
	}

	// A skipped record is a gap on its own log's scope.
	uneven, err := claude.Read(filepath.Join(fixtures, "uneven.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(uneven.Accounting.Gaps) != 1 {
		t.Fatalf("got %d gaps, want 1: %+v", len(uneven.Accounting.Gaps), uneven.Accounting.Gaps)
	}
	g = uneven.Accounting.Gaps[0]
	if g.Scope != accounting.MainLog() || g.Position != accounting.At(8) || g.Ref.Line != 8 || g.Placement != (accounting.Placement{}) || !strings.Contains(g.Reason, "line 8") {
		t.Errorf("skipped record gap = %+v", g)
	}
}

func TestReadBeforeExcludesLaterRunsAndDeclaresUnplaceableOnes(t *testing.T) {
	path := filepath.Join(fixtures, "subagents/7c1a0000-0000-4000-8000-000000000010.jsonl")
	runsOf := func(s *analysis.Session) (calls map[string]int, gaps map[string]analysis.AccountedGap) {
		calls, gaps = map[string]int{}, map[string]analysis.AccountedGap{}
		for _, c := range s.Accounting.Calls {
			if c.Run != nil {
				calls[c.Run.ID]++
			}
		}
		for _, g := range s.Accounting.Gaps {
			if g.Run != nil {
				gaps[g.Run.ID] = g
			}
		}
		return calls, gaps
	}

	// The Agent call that spawned a1 is line 2. Without a cutoff both runs
	// count, the unlinked one included, with no gap.
	all, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	calls, gaps := runsOf(all)
	if calls["a1"] == 0 || calls["a2"] == 0 || len(gaps) != 0 {
		t.Errorf("without a cutoff: calls %v gaps %v, want both runs' calls and no gap", calls, gaps)
	}

	// A cutoff at line 2 stops before that call: a1 was spawned at or after
	// it and adds nothing, and a2 cannot be placed against the cutoff.
	before, err := claude.ReadBefore(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	calls, gaps = runsOf(before)
	if calls["a1"] != 0 || calls["a2"] != 0 {
		t.Errorf("before the spawn: calls %v, want none of either run's", calls)
	}
	if _, ok := gaps["a1"]; ok {
		t.Errorf("run a1 spawned after the cutoff is a gap: %+v", gaps["a1"])
	}
	g, ok := gaps["a2"]
	if !ok || g.Scope != accounting.RunLog("a2") || g.Placement == (accounting.Placement{}) || !strings.Contains(g.Reason, "undetermined") {
		t.Fatalf("run a2 gap = %+v (%v), want a gap of undetermined inclusion with unknown placement", g, ok)
	}
	if v := inTurn(before, "t").Totals(accounting.Turn("t")).Total; v.Basis != accounting.Unavailable || !strings.Contains(v.Reason, "undetermined") {
		t.Errorf("turn total = %+v, want unavailable while a2's inclusion is undetermined", v)
	}

	// A cutoff after the spawn keeps a1.
	after, err := claude.ReadBefore(path, 3)
	if err != nil {
		t.Fatal(err)
	}
	if calls, _ = runsOf(after); calls["a1"] == 0 {
		t.Errorf("after the spawn: calls %v, want a1's calls", calls)
	}
}
