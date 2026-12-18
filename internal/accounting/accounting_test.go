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

func wantRecorded(t *testing.T, name string, got Value, n int64) {
	t.Helper()
	if got.Basis != Recorded || got.N != n || got.Reason != "" {
		t.Errorf("%s = %+v, want %d recorded", name, got, n)
	}
}

func idCall(scope LogScope, placement Placement, line int, id string, sessionWide bool, usage Usage) ModelCall {
	c := call(scope, placement, line, usage)
	c.ID, c.SessionWide = id, sessionWide
	return c
}

// Catches double counting of a call two logs share, or merging of calls that
// only share an ID within different logs.
func TestIdentitiesCountOnceInTheirScopeOwnedByTheFirstLog(t *testing.T) {
	var b Builder
	t1, t2 := TurnKey("t1"), TurnKey("t2")
	r1, r2 := RunKey("r1"), RunKey("r2")
	// r1's copy is added first, yet the main log comes first in session order.
	b.AddModelCall(idCall(RunLog(r1), InTurn(t2), 1, "msg_1", true, full(1)))
	b.AddModelCall(idCall(RunLog(r1), InTurn(t2), 2, "req_1", false, full(10)))
	b.AddModelCall(idCall(RunLog(r1), InTurn(t2), 3, "", false, full(100)))
	b.AddModelCall(idCall(MainLog(), InTurn(t1), 4, "msg_1", true, full(1)))
	b.AddModelCall(idCall(MainLog(), InTurn(t1), 5, "", false, full(1000)))
	b.AddModelCall(idCall(RunLog(r2), InTurn(t2), 6, "req_1", false, full(20)))
	b.AddModelCall(idCall(RunLog(r2), InTurn(t2), 7, "", false, full(100)))
	a := b.Build()

	for name, tc := range map[string]struct {
		scope Scope
		total int64
		calls int64
	}{
		"session":     {Session(), 1231, 6},
		"main thread": {MainThread(), 1001, 2},
		"run 1":       {Run(r1), 110, 2},
		"run 2":       {Run(r2), 120, 2},
		"all runs":    {AllRuns(), 230, 4},
		"turn 1":      {Turn(t1), 1001, 2},
		"turn 2":      {Turn(t2), 230, 4},
	} {
		got := a.Totals(tc.scope)
		wantValue(t, name+" total", got.Total, tc.total)
		wantValue(t, name+" model calls", got.ModelCalls, tc.calls)
	}
	if got := a.Totals(Run(r1)).Sources; len(got) != 2 || got[0] != ref(2) {
		t.Errorf("run 1 sources = %v, want lines 2 and 3 without the main log's msg_1", got)
	}
}

// Catches a cumulative that is ignored, loses its recorded basis, or double
// counts work another log owns.
func TestProvenCumulativeSetsItsLogTotals(t *testing.T) {
	build := func(c Cumulative) *Accounting {
		var b Builder
		b.AddModelCall(idCall(MainLog(), InTurn("t1"), 1, "msg_1", true, full(10)))
		b.AddModelCall(idCall(RunLog("r1"), InTurn("t1"), 2, "msg_1", true, full(10)))
		b.AddModelCall(idCall(RunLog("r1"), InTurn("t1"), 3, "msg_2", true, full(5)))
		b.AddCumulative(c)
		return b.Build()
	}
	proven := build(Cumulative{Scope: MainLog(), Position: At(1), Proof: "thread total counts every turn", Usage: full(40)})
	wantRecorded(t, "main thread total", proven.Totals(MainThread()).Total, 40)
	wantValue(t, "main thread model calls", proven.Totals(MainThread()).ModelCalls, 1)
	wantValue(t, "session total", proven.Totals(Session()).Total, 45)
	wantValue(t, "turn total", proven.Totals(Turn("t1")).Total, 15)
	wantValue(t, "session per-call total", proven.PerCallTotals(Session()).Total, 15)

	split := full(40)
	split.UncachedInput = Present(30, Derived)
	mixed := build(Cumulative{Scope: MainLog(), Position: At(1), Proof: "thread total", Usage: split}).Totals(MainThread())
	wantRecorded(t, "main thread input", mixed.Input, 40)
	wantValue(t, "main thread uncached input", mixed.UncachedInput, 30)

	unproven := build(Cumulative{Scope: MainLog(), Position: At(1), Usage: full(40)})
	wantValue(t, "unproven main thread total", unproven.Totals(MainThread()).Total, 10)

	overlapping := build(Cumulative{Scope: RunLog("r1"), Position: At(3), Proof: "run total", Usage: full(15)})
	wantValue(t, "overlapping run total", overlapping.Totals(Run("r1")).Total, 5)
	wantValue(t, "overlapping session total", overlapping.Totals(Session()).Total, 15)
}

// Catches a cumulative that survives work it cannot have counted, or one that
// a gap it already covers rejects.
func TestGapOrderDecidesWhetherACumulativeCoversIt(t *testing.T) {
	build := func(gap Position) *Accounting {
		var b Builder
		b.AddModelCall(call(MainLog(), InTurn("t1"), 1, full(10)))
		b.AddGap(Gap{Scope: MainLog(), Placement: InTurn("t1"), Position: gap, Reason: "unreadable record"})
		b.AddCumulative(Cumulative{Scope: MainLog(), Position: At(5), Proof: "thread total", Usage: full(40)})
		return b.Build()
	}
	before := build(At(3))
	wantRecorded(t, "gap before: main thread total", before.Totals(MainThread()).Total, 40)
	wantRecorded(t, "gap before: session total", before.Totals(Session()).Total, 40)
	wantUnavailable(t, "gap before: model calls", before.Totals(MainThread()).ModelCalls, "unreadable record")
	wantUnavailable(t, "gap before: per-call total", before.PerCallTotals(Session()).Total, "unreadable record")
	wantUnavailable(t, "gap before: turn total", before.Totals(Turn("t1")).Total, "unreadable record")

	for name, pos := range map[string]Position{"gap after": At(7), "gap without position": {}} {
		wantUnavailable(t, name+": main thread total", build(pos).Totals(MainThread()).Total, "unreadable record")
	}
}

// Catches a response set that counts a repeated name twice or sums over a call
// it could not resolve or that lacks the field.
func TestResponseSetSumsNamedCalls(t *testing.T) {
	missing := full(4)
	missing.CacheWriteInput = Absent("cache_creation_input_tokens missing from msg_2")
	var b Builder
	b.AddModelCall(idCall(MainLog(), InTurn("t1"), 1, "msg_1", true, full(3)))
	b.AddModelCall(idCall(MainLog(), InTurn("t1"), 2, "msg_2", true, missing))
	b.AddModelCall(idCall(RunLog("r1"), InTurn("t1"), 3, "msg_1", true, full(3)))
	a := b.Build()

	set := a.ResponseSet([]CallID{{MainLog(), "msg_1"}, {MainLog(), "msg_2"}, {MainLog(), "msg_1"}})
	wantValue(t, "total", set.Total, 7)
	wantValue(t, "model calls", set.ModelCalls, 2)
	wantUnavailable(t, "cache writes", set.CacheWriteInput, "cache_creation_input_tokens missing from msg_2")

	wantValue(t, "run's own copy", a.ResponseSet([]CallID{{RunLog("r1"), "msg_1"}}).Total, 3)

	unresolved := a.ResponseSet([]CallID{{MainLog(), "msg_1"}, {MainLog(), "msg_9"}})
	wantUnavailable(t, "unresolved total", unresolved.Total, `no model call "msg_9" in the main thread log`)
	wantUnavailable(t, "unresolved model calls", unresolved.ModelCalls, `no model call "msg_9" in the main thread log`)
}

// Catches a sequence that mixes logs, drops a call deduplicated from totals,
// or hides a gap.
func TestSequencesListEachLogsOwnCallsAndGaps(t *testing.T) {
	var b Builder
	b.AddModelCall(idCall(MainLog(), InTurn("t1"), 1, "msg_1", true, full(1)))
	b.AddModelCall(idCall(RunLog("r1"), InTurn("t1"), 2, "msg_1", true, full(1)))
	b.AddModelCall(idCall(MainLog(), InTurn("t1"), 3, "msg_2", true, full(2)))
	b.AddGap(Gap{Scope: RunLog("r1"), Placement: InTurn("t1"), Ref: ref(4), Reason: "unreadable line 4 in r1"})
	b.AddModelCall(idCall(RunLog("r1"), InTurn("t1"), 5, "msg_3", true, full(3)))
	b.AddModelCall(idCall(MainLog(), InTurn("t2"), 6, "msg_4", true, full(4)))
	a := b.Build()

	turn := a.TurnSequence("t1")
	if len(turn) != 2 || turn[0].ID != "msg_1" || turn[1].ID != "msg_2" || turn[1].Usage.Total.Value() != (Value{N: 2, Basis: Recorded}) {
		t.Errorf("turn 1 sequence = %+v, want main-log msg_1 then msg_2", turn)
	}
	if pre := a.PreTurnSequence(); len(pre) != 0 {
		t.Errorf("pre-turn sequence = %+v, want none", pre)
	}
	run := a.RunSequence("r1")
	want := []Step{{Ref: ref(2), ID: "msg_1", Usage: full(1)}, {Gap: true, Ref: ref(4), Reason: "unreadable line 4 in r1"},
		{Ref: ref(5), ID: "msg_3", Usage: full(3)}}
	if len(run) != len(want) {
		t.Fatalf("run 1 sequence = %+v, want %+v", run, want)
	}
	for i := range want {
		if run[i] != want[i] {
			t.Errorf("run 1 step %d = %+v, want %+v", i, run[i], want[i])
		}
	}
}

// Catches a pre-turn sequence that drops pre-turn calls, takes a turn's, or
// hides main-log work of unknown placement.
func TestPreTurnSequenceListsPreTurnCallsAndUnknownWork(t *testing.T) {
	var b Builder
	b.AddModelCall(idCall(MainLog(), BeforeTurns(), 1, "msg_1", true, full(1)))
	b.AddModelCall(idCall(MainLog(), InTurn("t1"), 2, "msg_2", true, full(2)))
	b.AddModelCall(idCall(MainLog(), Unknown("inline sidechain"), 3, "msg_3", true, full(3)))
	b.AddModelCall(idCall(RunLog("r1"), BeforeTurns(), 4, "msg_4", true, full(4)))
	pre := b.Build().PreTurnSequence()
	want := []Step{{Ref: ref(1), ID: "msg_1", Usage: full(1)}, {Gap: true, Ref: ref(3), Reason: "inline sidechain"}}
	if len(pre) != len(want) {
		t.Fatalf("pre-turn sequence = %+v, want %+v", pre, want)
	}
	for i := range want {
		if pre[i] != want[i] {
			t.Errorf("pre-turn step %d = %+v, want %+v", i, pre[i], want[i])
		}
	}
}

// Catches a remainder that hides unexplained work, reports a negative amount,
// or is computed over an unavailable constituent.
func TestRemainderExplainsTheSessionTotal(t *testing.T) {
	build := func(cumulative int64, gap bool) *Accounting {
		var b Builder
		b.AddModelCall(call(MainLog(), BeforeTurns(), 1, full(1)))
		b.AddModelCall(call(MainLog(), InTurn("t1"), 2, full(2)))
		b.AddModelCall(call(RunLog("r1"), Unassigned("no spawning turn"), 3, full(4)))
		if gap {
			b.AddGap(Gap{Scope: MainLog(), Placement: InTurn("t1"), Position: At(1), Reason: "unreadable record"})
		}
		if cumulative > 0 {
			b.AddCumulative(Cumulative{Scope: MainLog(), Position: At(9), Proof: "thread total", Usage: full(cumulative)})
		}
		return b.Build()
	}
	wantValue(t, "complete remainder", build(0, false).Remainder().Total, 0)
	wantValue(t, "complete remainder input", build(0, false).Remainder().Input, 0)
	wantValue(t, "cumulative remainder", build(10, false).Remainder().Total, 7)
	wantUnavailable(t, "negative remainder", build(1, false).Remainder().Total,
		"total_tokens of turns, pre-turn and unassigned work exceed the session total by 2")
	wantUnavailable(t, "constituent unavailable", build(10, true).Remainder().Total, "unreadable record")
}

// Catches a run's running total that its turn ignores, which understates the
// turn and leaves the difference in the session remainder, or one that counts
// in a second placed scope.
func TestPlacedRunCumulativeSetsItsTurnTotal(t *testing.T) {
	t1 := TurnKey("t1")
	build := func(extra ...func(*Builder)) *Accounting {
		var b Builder
		b.AddModelCall(call(MainLog(), InTurn(t1), 1, full(2)))
		b.AddModelCall(call(RunLog("r1"), InTurn(t1), 2, full(10)))
		usage := full(40)
		usage.ReasoningOutput = Absent("not in the running total")
		b.AddCumulative(Cumulative{Scope: RunLog("r1"), Placement: InTurn(t1), Position: At(5), Proof: "run total", Usage: usage})
		for _, add := range extra {
			add(&b)
		}
		return b.Build()
	}
	a := build()
	wantValue(t, "turn total", a.Totals(Turn(t1)).Total, 42)
	wantValue(t, "turn field the running total omits", a.Totals(Turn(t1)).ReasoningOutput, 12)
	wantValue(t, "turn model calls", a.Totals(Turn(t1)).ModelCalls, 2)
	wantValue(t, "turn per-call total", a.PerCallTotals(Turn(t1)).Total, 12)
	wantRecorded(t, "turn's runs total", a.Totals(Turn(t1).RunsOnly()).Total, 40)
	wantValue(t, "other turn total", a.Totals(Turn("t2")).Total, 0)
	wantValue(t, "remainder", a.Remainder().Total, 0)

	// A turn only a running total names still explains the session total.
	only := build(func(b *Builder) {
		b.AddCumulative(Cumulative{Scope: RunLog("r2"), Placement: InTurn("t2"), Proof: "run total", Usage: full(7)})
	})
	wantRecorded(t, "cumulative-only turn total", only.Totals(Turn("t2")).Total, 7)
	wantValue(t, "cumulative-only remainder", only.Remainder().Total, 0)

	// A gap the running total precedes rejects it, so the turn falls back to
	// its calls, which are incomplete where the gap lies.
	gapIn := func(p Placement) func(*Builder) {
		return func(b *Builder) {
			b.AddGap(Gap{Scope: RunLog("r1"), Placement: p, Position: At(7), Reason: "unreadable record"})
		}
	}
	wantUnavailable(t, "rejected: turn total", build(gapIn(InTurn(t1))).Totals(Turn(t1)).Total, "unreadable record")
	wantValue(t, "rejected, calls complete: turn total", build(gapIn(BeforeTurns())).Totals(Turn(t1)).Total, 12)
}

// Catches a main-thread running total that a turn takes for its own.
func TestUnplacedCumulativeLeavesTurnsPerCall(t *testing.T) {
	var b Builder
	b.AddModelCall(call(MainLog(), InTurn("t1"), 1, full(2)))
	b.AddModelCall(call(MainLog(), InTurn("t2"), 2, full(3)))
	b.AddCumulative(Cumulative{Scope: MainLog(), Position: At(5), Proof: "thread total", Usage: full(40)})
	a := b.Build()
	wantValue(t, "turn 1 total", a.Totals(Turn("t1")).Total, 2)
	wantValue(t, "turn 2 total", a.Totals(Turn("t2")).Total, 3)
	wantValue(t, "remainder", a.Remainder().Total, 35)
}

// Catches a runs-only total that counts or is blocked by main-thread work, or
// that hides run work it cannot place.
func TestRunsOnlyTotalsPlacedRunsWithoutMainThreadWork(t *testing.T) {
	var b Builder
	b.AddModelCall(call(MainLog(), InTurn("t1"), 1, full(1)))
	b.AddModelCall(call(MainLog(), BeforeTurns(), 2, full(1)))
	b.AddModelCall(call(MainLog(), Unknown("inline sidechain response"), 3, full(1)))
	b.AddModelCall(call(RunLog("r1"), InTurn("t1"), 4, full(10)))
	b.AddModelCall(call(RunLog("r2"), InTurn("t1"), 5, full(20)))
	b.AddModelCall(call(RunLog("r3"), BeforeTurns(), 6, full(100)))
	b.AddModelCall(call(RunLog("r4"), Unassigned("no spawning turn"), 7, full(500)))
	scopes := map[string]struct {
		scope Scope
		total int64
	}{
		"turn":       {Turn("t1"), 30},
		"pre-turn":   {PreTurn(), 100},
		"unassigned": {UnassignedWork(), 500},
	}
	a := b.Build()
	for name, tc := range scopes {
		wantValue(t, name+" runs total", a.Totals(tc.scope.RunsOnly()).Total, tc.total)
		wantUnavailable(t, name+" total", a.Totals(tc.scope).Total, "inline sidechain response")
	}

	b.AddModelCall(call(RunLog("r5"), Unknown("run r5 cannot be placed"), 9, full(1)))
	a = b.Build()
	for name, tc := range scopes {
		wantUnavailable(t, name+" runs total with an unplaced run", a.Totals(tc.scope.RunsOnly()).Total, "run r5 cannot be placed")
	}
}
