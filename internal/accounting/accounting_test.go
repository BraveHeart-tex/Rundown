package accounting

import (
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

func ref(line int) logref.Ref { return logref.Ref{Log: "main.jsonl", Line: line} }

// full returns usage with every field present, each equal to n.
func full(n int64) Usage {
	a := Present(n, Recorded)
	return Usage{Input: a, UncachedInput: a, CachedInput: a, CacheWriteInput: a, Output: a, ReasoningOutput: a, Total: a}
}

func call(scope LogScope, placement Placement, line int, usage Usage) ModelCall {
	return ModelCall{Scope: scope, Placement: placement, Ref: ref(line), Usage: usage}
}

func wantValue(t *testing.T, name string, got Value, n int64) {
	t.Helper()
	if got.Basis != Derived || got.N != n || got.Reason != "" {
		t.Errorf("%s = %+v, want %d derived", name, got, n)
	}
}

func wantUnavailable(t *testing.T, name string, got Value, reason string) {
	t.Helper()
	if got.Basis != Unavailable || got.N != 0 || got.Reason != reason {
		t.Errorf("%s = %+v, want unavailable with reason %q", name, got, reason)
	}
}

func TestScopeTotalsSumEachFieldAndKeepExplicitZero(t *testing.T) {
	var b Builder
	t1, t2 := TurnKey("t1"), TurnKey("t2")
	missing := full(5)
	missing.CacheWriteInput = Absent("cache_creation_input_tokens missing from msg_2")
	zero := full(3)
	zero.CacheWriteInput = Present(0, Recorded)
	b.AddModelCall(call(MainLog(), InTurn(t1), 1, full(10)))
	b.AddModelCall(call(MainLog(), InTurn(t1), 2, missing))
	b.AddModelCall(call(MainLog(), InTurn(t2), 3, zero))
	b.AddModelCall(call(MainLog(), InTurn(t2), 4, zero))
	a := b.Build()

	one := a.Totals(Turn(t1))
	wantUnavailable(t, "turn 1 cache writes", one.CacheWriteInput, "cache_creation_input_tokens missing from msg_2")
	wantValue(t, "turn 1 output", one.Output, 15)
	wantValue(t, "turn 1 total", one.Total, 15)

	two := a.Totals(Turn(t2))
	wantValue(t, "turn 2 cache writes", two.CacheWriteInput, 0)
	wantValue(t, "turn 2 output", two.Output, 6)

	session := a.Totals(Session())
	wantUnavailable(t, "session cache writes", session.CacheWriteInput, "cache_creation_input_tokens missing from msg_2")
	wantValue(t, "session input", session.Input, 21)
	if len(session.Sources) != 4 || session.Sources[1] != ref(2) {
		t.Errorf("session sources = %v, want the four calls in order", session.Sources)
	}

	unset := full(1)
	unset.ReasoningOutput = Amount{}
	var c Builder
	c.AddModelCall(call(MainLog(), BeforeTurns(), 1, unset))
	wantUnavailable(t, "unset reasoning", c.Build().Totals(Session()).ReasoningOutput, "reasoning_output_tokens not supplied")
}

func TestRunsCountOnceInTheirPlacement(t *testing.T) {
	var b Builder
	t1, t2 := TurnKey("t1"), TurnKey("t2")
	r1, r2, r3, r4 := RunKey("r1"), RunKey("r2"), RunKey("r3"), RunKey("r4")
	b.AddModelCall(call(MainLog(), BeforeTurns(), 1, full(1)))
	b.AddModelCall(call(MainLog(), InTurn(t1), 2, full(2)))
	b.AddModelCall(call(RunLog(r1), InTurn(t1), 3, full(10)))
	b.AddModelCall(call(RunLog(r1), InTurn(t1), 4, full(20)))
	b.AddModelCall(call(MainLog(), InTurn(t2), 5, full(4)))
	b.AddModelCall(call(RunLog(r2), InTurn(t2), 6, full(100)))
	b.AddModelCall(call(RunLog(r3), BeforeTurns(), 7, full(1000)))
	b.AddModelCall(call(RunLog(r4), Unassigned("no spawning turn for r4"), 8, full(10000)))
	a := b.Build()

	for name, tc := range map[string]struct {
		scope Scope
		total int64
	}{
		"session":     {Session(), 11137},
		"main thread": {MainThread(), 7},
		"all runs":    {AllRuns(), 11130},
		"run 1":       {Run(r1), 30},
		"run 4":       {Run(r4), 10000},
		"turn 1":      {Turn(t1), 32},
		"turn 2":      {Turn(t2), 104},
		"pre-turn":    {PreTurn(), 1001},
		"unassigned":  {UnassignedWork(), 10000},
	} {
		wantValue(t, name+" total", a.Totals(tc.scope).Total, tc.total)
	}
	placed := a.Totals(Turn(t1)).Total.N + a.Totals(Turn(t2)).Total.N + a.Totals(PreTurn()).Total.N + a.Totals(UnassignedWork()).Total.N
	if placed != a.Totals(Session()).Total.N {
		t.Errorf("turns, pre-turn and unassigned sum to %d, want the session total %d", placed, a.Totals(Session()).Total.N)
	}
}

func TestUnknownPlacementInvalidatesPlacedScopes(t *testing.T) {
	var b Builder
	t1 := TurnKey("t1")
	b.AddModelCall(call(MainLog(), InTurn(t1), 1, full(2)))
	b.AddModelCall(call(RunLog("r1"), Unassigned("no spawning turn"), 2, full(3)))
	b.AddModelCall(call(MainLog(), Unknown("inline sidechain response"), 3, full(5)))
	a := b.Build()

	for name, scope := range map[string]Scope{"turn 1": Turn(t1), "other turn": Turn("t9"), "pre-turn": PreTurn(), "unassigned": UnassignedWork()} {
		got := a.Totals(scope)
		wantUnavailable(t, name+" total", got.Total, "inline sidechain response")
		wantUnavailable(t, name+" model calls", got.ModelCalls, "inline sidechain response")
	}
	wantValue(t, "session total", a.Totals(Session()).Total, 10)
	wantValue(t, "main thread total", a.Totals(MainThread()).Total, 7)
	wantValue(t, "run total", a.Totals(Run("r1")).Total, 3)
}

func TestGapsInvalidateScopesThatCouldContainThem(t *testing.T) {
	t1, t2 := TurnKey("t1"), TurnKey("t2")
	build := func(gap Gap) *Accounting {
		var b Builder
		b.AddModelCall(call(MainLog(), BeforeTurns(), 1, full(1)))
		b.AddModelCall(call(MainLog(), InTurn(t1), 2, full(2)))
		b.AddModelCall(call(RunLog("r1"), InTurn(t1), 3, full(4)))
		b.AddModelCall(call(RunLog("r2"), InTurn(t2), 4, full(8)))
		b.AddModelCall(call(RunLog("r3"), Unassigned("no spawning turn"), 5, full(16)))
		b.AddGap(gap)
		return b.Build()
	}

	known := build(Gap{Scope: RunLog("r1"), Placement: InTurn(t1), Ref: ref(9), Reason: "unreadable line 9 in r1"})
	for name, scope := range map[string]Scope{"run 1": Run("r1"), "turn 1": Turn(t1), "all runs": AllRuns(), "session": Session()} {
		wantUnavailable(t, name+" total", known.Totals(scope).Total, "unreadable line 9 in r1")
	}
	for name, tc := range map[string]struct {
		scope Scope
		total int64
	}{"main thread": {MainThread(), 3}, "turn 2": {Turn(t2), 8}, "run 2": {Run("r2"), 8}, "pre-turn": {PreTurn(), 1}, "unassigned": {UnassignedWork(), 16}} {
		wantValue(t, name+" total", known.Totals(tc.scope).Total, tc.total)
	}

	unknown := build(Gap{Scope: RunLog("r1"), Placement: Unknown("r1 spawn not found"), Reason: "unreadable line 9 in r1"})
	for name, scope := range map[string]Scope{"run 1": Run("r1"), "all runs": AllRuns(), "session": Session(), "turn 1": Turn(t1), "turn 2": Turn(t2), "pre-turn": PreTurn(), "unassigned": UnassignedWork()} {
		wantUnavailable(t, name+" total", unknown.Totals(scope).Total, "unreadable line 9 in r1")
	}
	wantValue(t, "unknown-case main thread total", unknown.Totals(MainThread()).Total, 3)
	wantValue(t, "unknown-case run 2 total", unknown.Totals(Run("r2")).Total, 8)
}

func TestCountsModelCallsAndResponses(t *testing.T) {
	none := Usage{Input: Absent("no usage"), UncachedInput: Absent("no usage"), CachedInput: Absent("no usage"),
		CacheWriteInput: Absent("no usage"), Output: Absent("no usage"), ReasoningOutput: Absent("no usage"), Total: Absent("no usage")}
	var b Builder
	b.AddModelCall(call(MainLog(), InTurn("t1"), 1, full(1)))
	b.AddModelCall(call(MainLog(), InTurn("t1"), 2, none))
	b.AddModelCall(call(RunLog("r1"), InTurn("t1"), 3, full(1)))
	a := b.Build()

	got := a.Totals(Turn("t1"))
	wantValue(t, "model calls", got.ModelCalls, 3)
	wantValue(t, "responses", got.Responses, 2)
	wantUnavailable(t, "total", got.Total, "no usage")

	b.AddGap(Gap{Scope: RunLog("r1"), Placement: InTurn("t1"), Reason: "r1 log truncated"})
	gapped := b.Build()
	got = gapped.Totals(Turn("t1"))
	wantUnavailable(t, "gapped model calls", got.ModelCalls, "r1 log truncated")
	wantUnavailable(t, "gapped responses", got.Responses, "r1 log truncated")
	wantValue(t, "main thread model calls", gapped.Totals(MainThread()).ModelCalls, 2)
	wantValue(t, "main thread responses", gapped.Totals(MainThread()).Responses, 1)
}

func TestBuiltResultIsIsolated(t *testing.T) {
	var b Builder
	b.AddModelCall(call(MainLog(), InTurn("t1"), 1, full(1)))
	a := b.Build()
	b.AddModelCall(call(MainLog(), InTurn("t1"), 2, full(5)))
	b.AddGap(Gap{Scope: MainLog(), Placement: Unknown("?"), Reason: "late gap"})

	first := a.Totals(Session())
	wantValue(t, "total after later additions", first.Total, 1)
	wantValue(t, "model calls after later additions", first.ModelCalls, 1)

	first.Sources[0] = ref(99)
	first.Sources = append(first.Sources, ref(100))
	again := a.Totals(Session())
	if len(again.Sources) != 1 || again.Sources[0] != ref(1) {
		t.Errorf("sources after mutating an earlier result = %v, want [%v]", again.Sources, ref(1))
	}
}
