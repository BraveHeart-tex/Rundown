// Package accounting totals token usage per accounting scope and refuses
// partial sums. Callers add model calls and coverage gaps to a Builder, then
// Build an immutable Accounting to query.
//
// A total is available only when every model call in its scope supplies the
// summed field and no coverage gap or unknown placement could hide work from
// that scope. Otherwise it is unavailable with the first reason found, in the
// order the work was added.
package accounting

import "github.com/BraveHeart-tex/Rundown/internal/logref"

// Basis states where a value comes from.
type Basis string

const (
	Recorded    Basis = "recorded"
	Derived     Basis = "derived"
	Unavailable Basis = "unavailable"
)

// TurnKey identifies one turn. The caller assigns it.
type TurnKey string

// RunKey identifies one subagent run. The caller assigns it.
type RunKey string

// LogScope is the log a model call or gap belongs to: the main thread or one
// run. The zero value is the main thread.
type LogScope struct {
	run   RunKey
	isRun bool
}

// MainLog is the main thread's log scope.
func MainLog() LogScope { return LogScope{} }

// RunLog is the log scope of run k.
func RunLog(k RunKey) LogScope { return LogScope{run: k, isRun: true} }

type placementKind int

const (
	placementUnknown placementKind = iota
	placementTurn
	placementPreTurn
	placementUnassigned
)

// Placement says where work lies relative to the session's turns. The zero
// value is unknown placement.
type Placement struct {
	kind   placementKind
	turn   TurnKey
	reason string
}

// InTurn places work in turn t.
func InTurn(t TurnKey) Placement { return Placement{kind: placementTurn, turn: t} }

// BeforeTurns places work before any turn.
func BeforeTurns() Placement { return Placement{kind: placementPreTurn} }

// Unassigned places work in no turn, such as a run without a proven spawning
// turn. It counts only in the UnassignedWork scope.
func Unassigned(reason string) Placement {
	return Placement{kind: placementUnassigned, reason: orDefault(reason, "work not assigned to a turn")}
}

// Unknown marks work whose placement cannot be decided. Every scope that could
// hold it, each turn, pre-turn and unassigned work, becomes unavailable.
func Unknown(reason string) Placement {
	return Placement{kind: placementUnknown, reason: orDefault(reason, "placement unknown")}
}

func (p Placement) unknownReason() string { return orDefault(p.reason, "placement not supplied") }

// Amount is one usage field of one model call: present with its basis, or
// absent with the reader's reason. Present zero differs from absent. The zero
// value is absent.
type Amount struct {
	n       int64
	basis   Basis
	present bool
	reason  string
}

// Present is a field the reader resolved to n with the given basis.
func Present(n int64, basis Basis) Amount { return Amount{n: n, basis: basis, present: true} }

// Absent is a field the source log does not supply.
func Absent(reason string) Amount { return Amount{reason: reason} }

// Usage is the token usage of one model call, field by field.
type Usage struct {
	Input           Amount
	UncachedInput   Amount
	CachedInput     Amount
	CacheWriteInput Amount
	Output          Amount
	ReasoningOutput Amount
	Total           Amount
}

var fieldNames = [...]string{"input_tokens", "uncached_input_tokens", "cached_input_tokens",
	"cache_write_input_tokens", "output_tokens", "reasoning_output_tokens", "total_tokens"}

const fieldCount = len(fieldNames)

func (u Usage) fields() [fieldCount]Amount {
	return [fieldCount]Amount{u.Input, u.UncachedInput, u.CachedInput, u.CacheWriteInput, u.Output, u.ReasoningOutput, u.Total}
}

// ModelCall is one request to a model, as one log records it.
type ModelCall struct {
	Scope     LogScope
	Placement Placement
	Ref       logref.Ref
	Usage     Usage
}

// Gap is work a log could hold that the reader could not account for, such as
// an unreadable record. It invalidates every total whose scope contains it, or
// could contain it when its placement is unknown.
type Gap struct {
	Scope     LogScope
	Placement Placement
	Ref       logref.Ref
	Reason    string
}

type item struct {
	scope     LogScope
	placement Placement
	ref       logref.Ref
	usage     [fieldCount]Amount
	gap       bool
	reason    string
}

// Builder collects model calls and gaps. Its zero value is ready to use.
type Builder struct {
	items []item
}

// AddModelCall adds one model call.
func (b *Builder) AddModelCall(c ModelCall) {
	b.items = append(b.items, item{scope: c.Scope, placement: c.Placement, ref: c.Ref, usage: c.Usage.fields()})
}

// AddGap adds one coverage gap.
func (b *Builder) AddGap(g Gap) {
	b.items = append(b.items, item{scope: g.Scope, placement: g.Placement, ref: g.Ref, gap: true,
		reason: orDefault(g.Reason, "coverage gap")})
}

// Build returns an Accounting of everything added so far. Later additions to
// the Builder do not change it.
func (b *Builder) Build() *Accounting {
	return &Accounting{items: append([]item(nil), b.items...)}
}

// Accounting is the built, immutable record of a session's model calls and gaps.
type Accounting struct {
	items []item
}

type scopeKind int

const (
	scopeSession scopeKind = iota
	scopeMainThread
	scopeAllRuns
	scopeRun
	scopeTurn
	scopePreTurn
	scopeUnassigned
)

// Scope is an accounting scope to total.
type Scope struct {
	kind scopeKind
	run  RunKey
	turn TurnKey
}

// Session is every model call in the session.
func Session() Scope { return Scope{kind: scopeSession} }

// MainThread is every model call in the main thread's log.
func MainThread() Scope { return Scope{kind: scopeMainThread} }

// AllRuns is every model call in any run's log.
func AllRuns() Scope { return Scope{kind: scopeAllRuns} }

// Run is every model call in run k's log.
func Run(k RunKey) Scope { return Scope{kind: scopeRun, run: k} }

// Turn is every model call placed in turn t, the runs placed in it included.
func Turn(t TurnKey) Scope { return Scope{kind: scopeTurn, turn: t} }

// PreTurn is every model call placed before any turn.
func PreTurn() Scope { return Scope{kind: scopePreTurn} }

// UnassignedWork is every model call placed unassigned.
func UnassignedWork() Scope { return Scope{kind: scopeUnassigned} }

type membership int

const (
	outside membership = iota
	inside
	mayBeInside
)

func (s Scope) holds(it item) membership {
	switch s.kind {
	case scopeSession:
		return inside
	case scopeMainThread:
		return when(!it.scope.isRun)
	case scopeAllRuns:
		return when(it.scope.isRun)
	case scopeRun:
		return when(it.scope.isRun && it.scope.run == s.run)
	}
	p := it.placement
	if p.kind == placementUnknown {
		return mayBeInside
	}
	switch s.kind {
	case scopeTurn:
		return when(p.kind == placementTurn && p.turn == s.turn)
	case scopePreTurn:
		return when(p.kind == placementPreTurn)
	default:
		return when(p.kind == placementUnassigned)
	}
}

func when(ok bool) membership {
	if ok {
		return inside
	}
	return outside
}

// Value is one total: a derived sum or count, or unavailable with a reason.
type Value struct {
	N      int64
	Basis  Basis
	Reason string
}

// Totals is a scope's token usage per field, its counts and provenance.
type Totals struct {
	Input           Value
	UncachedInput   Value
	CachedInput     Value
	CacheWriteInput Value
	Output          Value
	ReasoningOutput Value
	Total           Value
	// Responses counts the model calls that supply any usage field.
	Responses Value
	// ModelCalls counts every model call in the scope.
	ModelCalls Value
	// Sources are the refs of the scope's model calls, in the order added.
	Sources []logref.Ref
}

// Totals sums each usage field and counts model calls over scope s. The
// result shares no storage with the Accounting.
func (a *Accounting) Totals(s Scope) Totals {
	var sums [fieldCount]int64
	var reasons [fieldCount]string
	var calls, responses int64
	var countReason string
	var sources []logref.Ref
	block := func(reason string) {
		countReason = orDefault(countReason, reason)
		for f := range reasons {
			reasons[f] = orDefault(reasons[f], reason)
		}
	}
	for _, it := range a.items {
		switch s.holds(it) {
		case outside:
			continue
		case mayBeInside:
			if it.gap {
				block(it.reason)
			} else {
				block(it.placement.unknownReason())
			}
			continue
		}
		if it.gap {
			block(it.reason)
			continue
		}
		calls++
		sources = append(sources, it.ref)
		supplied := false
		for f, amt := range it.usage {
			if !amt.present {
				reasons[f] = orDefault(reasons[f], orDefault(amt.reason, fieldNames[f]+" not supplied"))
				continue
			}
			supplied = true
			sums[f] += amt.n
		}
		if supplied {
			responses++
		}
	}
	var v [fieldCount]Value
	for f := range v {
		v[f] = value(sums[f], reasons[f])
	}
	return Totals{
		Input: v[0], UncachedInput: v[1], CachedInput: v[2], CacheWriteInput: v[3],
		Output: v[4], ReasoningOutput: v[5], Total: v[6],
		Responses:  value(responses, countReason),
		ModelCalls: value(calls, countReason),
		Sources:    sources,
	}
}

func value(n int64, reason string) Value {
	if reason != "" {
		return Value{Basis: Unavailable, Reason: reason}
	}
	return Value{N: n, Basis: Derived}
}

func orDefault(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}
