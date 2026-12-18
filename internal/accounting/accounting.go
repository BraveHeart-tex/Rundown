// Package accounting totals token usage per accounting scope and refuses
// partial sums. Callers add model calls, coverage gaps and cumulative values
// to a Builder, then Build an immutable Accounting to query.
//
// A total is available only when every model call in its scope supplies the
// summed field and no coverage gap or unknown placement could hide work from
// that scope, or when an accepted cumulative value covers the scope's log.
// Otherwise it is unavailable with the first reason found, in the order the
// work was added.
//
// A model call may declare an identity unique within its log or across the
// session. Totals count a session-wide identity once, in the first log in
// session order that holds it: the main log, then run logs in the order their
// first call or gap was added. Response sets and sequences see each log's own
// calls, duplicates included.
package accounting

import (
	"fmt"

	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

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

func (l LogScope) String() string {
	if l.isRun {
		return fmt.Sprintf("run %s", l.run)
	}
	return "main thread"
}

// Position orders gaps and cumulative values within one log. The zero value
// is no position.
type Position struct {
	n     int64
	known bool
}

// At is position n in its log. A higher n lies later.
func At(n int64) Position { return Position{n: n, known: true} }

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

// Value returns the amount, or unavailable with the reader's reason.
func (a Amount) Value() Value {
	if !a.present {
		return Value{Basis: Unavailable, Reason: orDefault(a.reason, "not supplied")}
	}
	return Value{N: a.n, Basis: a.basis}
}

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
	// ID is the call's identity, empty when the log records none. A call
	// without one never deduplicates.
	ID string
	// SessionWide declares ID unique across the session, so the same ID in
	// another log is the same call. Otherwise ID is unique within its log.
	SessionWide bool
	Usage       Usage
}

// Gap is work a log could hold that the reader could not account for, such as
// an unreadable record. It invalidates every total whose scope contains it, or
// could contain it when its placement is unknown, and rejects a cumulative in
// its log unless it is positioned before that cumulative.
type Gap struct {
	Scope     LogScope
	Placement Placement
	Position  Position
	Ref       logref.Ref
	Reason    string
}

// Cumulative is a usage value a log records as a running total of its own
// model calls. When accepted it replaces the per-call sum of each field it
// supplies, for its log's scope and the scopes composed of logs, and for the
// turn, pre-turn or unassigned scope its Placement names.
type Cumulative struct {
	Scope LogScope
	// Placement says where all of the log's work lies, as it does for a run.
	// Leave it unset for a log whose work spans placements, such as the main
	// thread: turn, pre-turn and unassigned scopes then stay per-call.
	Placement Placement
	Position  Position
	Ref       logref.Ref
	// Proof is the reader's statement of why the value covers every model
	// call its log records. A cumulative without one is rejected.
	Proof string
	Usage Usage
}

type item struct {
	scope       LogScope
	placement   Placement
	position    Position
	ref         logref.Ref
	id          string
	sessionWide bool
	usage       Usage
	gap         bool
	reason      string
	// duplicate marks a call whose identity another call owns.
	duplicate bool
}

// Builder collects model calls, gaps and cumulative values. Its zero value is
// ready to use.
type Builder struct {
	items       []item
	cumulatives map[LogScope]Cumulative
}

// AddModelCall adds one model call.
func (b *Builder) AddModelCall(c ModelCall) {
	b.items = append(b.items, item{scope: c.Scope, placement: c.Placement, ref: c.Ref, id: c.ID,
		sessionWide: c.SessionWide, usage: c.Usage})
}

// AddGap adds one coverage gap.
func (b *Builder) AddGap(g Gap) {
	b.items = append(b.items, item{scope: g.Scope, placement: g.Placement, position: g.Position, ref: g.Ref,
		gap: true, reason: orDefault(g.Reason, "coverage gap")})
}

// AddCumulative sets its log's cumulative value, replacing any added before.
func (b *Builder) AddCumulative(c Cumulative) {
	if b.cumulatives == nil {
		b.cumulatives = map[LogScope]Cumulative{}
	}
	b.cumulatives[c.Scope] = c
}

type callKey struct {
	log LogScope
	id  string
}

// identity is the deduplication key of a call: its ID within its log, or its
// ID alone when declared session-wide.
type identity struct {
	callKey
	sessionWide bool
}

func (it item) identity() identity {
	if it.sessionWide {
		return identity{callKey: callKey{id: it.id}, sessionWide: true}
	}
	return identity{callKey: callKey{it.scope, it.id}}
}

// Build returns an Accounting of everything added so far. Later additions to
// the Builder do not change it.
func (b *Builder) Build() *Accounting {
	a := &Accounting{
		items:      append([]item(nil), b.items...),
		calls:      map[callKey]int{},
		cumulative: map[LogScope]runningTotal{},
	}
	// Session order: the main log, then run logs by their first call or gap.
	rank := map[LogScope]int{MainLog(): 0}
	for _, it := range a.items {
		if _, ok := rank[it.scope]; !ok {
			rank[it.scope] = len(rank)
		}
	}
	// Each identity's owner is its first call in session order.
	owner := map[identity]int{}
	for i, it := range a.items {
		if it.gap || it.id == "" {
			continue
		}
		if _, ok := a.calls[callKey{it.scope, it.id}]; !ok {
			a.calls[callKey{it.scope, it.id}] = i
		}
		if j, ok := owner[it.identity()]; !ok || rank[it.scope] < rank[a.items[j].scope] {
			owner[it.identity()] = i
		}
	}
	for i := range a.items {
		it := &a.items[i]
		it.duplicate = !it.gap && it.id != "" && owner[it.identity()] != i
	}
	for log, c := range b.cumulatives {
		if a.accepts(c) {
			a.cumulative[log] = runningTotal{placement: c.Placement, usage: c.Usage.fields()}
		}
	}
	return a
}

// accepts reports whether c is proven to cover its log's own work: the reader
// proves it, every gap in its log lies before it, and no call in its log is
// counted in another log.
func (a *Accounting) accepts(c Cumulative) bool {
	if c.Proof == "" {
		return false
	}
	for _, it := range a.items {
		if it.scope != c.Scope {
			continue
		}
		if it.duplicate {
			return false
		}
		if it.gap && !(it.position.known && c.Position.known && it.position.n < c.Position.n) {
			return false
		}
	}
	return true
}

// runningTotal is an accepted cumulative: its log's placement and usage.
type runningTotal struct {
	placement Placement
	usage     [fieldCount]Amount
}

// Accounting is the built, immutable record of a session's model calls, gaps
// and accepted cumulative values.
type Accounting struct {
	items []item
	// calls maps each log's identities to their first call.
	calls map[callKey]int
	// cumulative holds each log's accepted cumulative value.
	cumulative map[LogScope]runningTotal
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
	// runsOnly leaves the main thread's work out of the scope.
	runsOnly bool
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

// RunsOnly is the part of s that runs did. Main-thread work lies outside it,
// even when that work's placement is unknown.
func (s Scope) RunsOnly() Scope {
	s.runsOnly = true
	return s
}

type membership int

const (
	outside membership = iota
	inside
	mayBeInside
)

// byLog reports whether s is made of whole logs, so a log's cumulative value
// can stand in for its calls.
func (s Scope) byLog() bool { return s.kind <= scopeRun }

// holds reports whether work of log l placed at p lies in s.
func (s Scope) holds(l LogScope, p Placement) membership {
	if s.runsOnly && !l.isRun {
		return outside
	}
	switch s.kind {
	case scopeSession:
		return inside
	case scopeMainThread:
		return when(!l.isRun)
	case scopeAllRuns:
		return when(l.isRun)
	case scopeRun:
		return when(l.isRun && l.run == s.run)
	}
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

// Value is one measurement: a recorded or derived amount, or unavailable with
// a reason.
type Value struct {
	N      int64
	Basis  Basis
	Reason string
}

// Tokens is token usage per field.
type Tokens struct {
	Input           Value
	UncachedInput   Value
	CachedInput     Value
	CacheWriteInput Value
	Output          Value
	ReasoningOutput Value
	Total           Value
}

func tokens(v [fieldCount]Value) Tokens {
	return Tokens{Input: v[0], UncachedInput: v[1], CachedInput: v[2], CacheWriteInput: v[3],
		Output: v[4], ReasoningOutput: v[5], Total: v[6]}
}

func (t Tokens) fields() [fieldCount]Value {
	return [fieldCount]Value{t.Input, t.UncachedInput, t.CachedInput, t.CacheWriteInput, t.Output, t.ReasoningOutput, t.Total}
}

// Totals is a scope's token usage per field, its counts and provenance.
type Totals struct {
	Tokens
	// Responses counts the model calls that supply any usage field.
	Responses Value
	// ModelCalls counts every model call in the scope.
	ModelCalls Value
	// Sources are the refs of the scope's model calls, in the order added.
	Sources []logref.Ref
}

// tally accumulates per-call sums, counts and the first reason each is
// unavailable.
type tally struct {
	sums        [fieldCount]int64
	parts       [fieldCount]int
	recorded    [fieldCount]bool
	reasons     [fieldCount]string
	calls       int64
	responses   int64
	countReason string
	sources     []logref.Ref
}

func (t *tally) block(reason string, covered [fieldCount]bool) {
	t.countReason = orDefault(t.countReason, reason)
	for f := range t.reasons {
		if !covered[f] {
			t.reasons[f] = orDefault(t.reasons[f], reason)
		}
	}
}

func (t *tally) add(it item, covered [fieldCount]bool) {
	t.calls++
	t.sources = append(t.sources, it.ref)
	supplied := false
	for f, amt := range it.usage.fields() {
		if amt.present {
			supplied = true
		}
		if covered[f] {
			continue
		}
		if !amt.present {
			t.reasons[f] = orDefault(t.reasons[f], orDefault(amt.reason, fieldNames[f]+" not supplied"))
			continue
		}
		t.sums[f] += amt.n
		t.parts[f]++
	}
	if supplied {
		t.responses++
	}
}

func (t *tally) totals() Totals {
	var v [fieldCount]Value
	for f := range v {
		switch {
		case t.reasons[f] != "":
			v[f] = Value{Basis: Unavailable, Reason: t.reasons[f]}
		case t.recorded[f] && t.parts[f] == 1:
			v[f] = Value{N: t.sums[f], Basis: Recorded}
		default:
			v[f] = Value{N: t.sums[f], Basis: Derived}
		}
	}
	return Totals{
		Tokens:     tokens(v),
		Responses:  count(t.responses, t.countReason),
		ModelCalls: count(t.calls, t.countReason),
		Sources:    t.sources,
	}
}

// Totals sums each usage field and counts model calls over scope s, counting
// each identity once. An accepted cumulative value replaces its log's per-call
// sum of each field it supplies; a field one such value alone supplies keeps
// that field's basis. In a turn, pre-turn or unassigned scope only a cumulative
// of known placement does so, and its log's work then counts in no other such
// scope. The result shares no storage with the Accounting.
func (a *Accounting) Totals(s Scope) Totals {
	if s.byLog() {
		return a.totals(s, a.cumulative)
	}
	placed := map[LogScope]runningTotal{}
	for l, c := range a.cumulative {
		if c.placement.kind != placementUnknown {
			placed[l] = c
		}
	}
	return a.totals(s, placed)
}

// PerCallTotals is Totals with every cumulative value ignored: the sum of the
// scope's own model calls, under the same completeness rule.
func (a *Accounting) PerCallTotals(s Scope) Totals { return a.totals(s, nil) }

// totals sums scope s with each log in cumulative taking its value for the
// fields it supplies.
func (a *Accounting) totals(s Scope, cumulative map[LogScope]runningTotal) Totals {
	var t tally
	for _, it := range a.items {
		if it.duplicate {
			continue
		}
		var covered [fieldCount]bool
		for f, amt := range cumulative[it.scope].usage {
			covered[f] = amt.present
		}
		switch s.holds(it.scope, it.placement) {
		case outside:
			continue
		case mayBeInside:
			if it.gap {
				t.block(it.reason, covered)
			} else {
				t.block(it.placement.unknownReason(), covered)
			}
			continue
		}
		if it.gap {
			t.block(it.reason, covered)
			continue
		}
		t.add(it, covered)
	}
	for l, c := range cumulative {
		if s.holds(l, c.placement) != inside {
			continue
		}
		for f, amt := range c.usage {
			if amt.present {
				t.sums[f] += amt.n
				t.parts[f]++
				t.recorded[f] = amt.basis == Recorded
			}
		}
	}
	return t.totals()
}

// CallID names one model call by its log and identity.
type CallID struct {
	Log LogScope
	ID  string
}

// ResponseSet sums the named model calls, each once however often it is
// named, and counts them. A name no call in its log carries makes every value
// unavailable. Each log's own calls are seen, so a call deduplicated from
// totals still resolves in its log.
func (a *Accounting) ResponseSet(ids []CallID) Totals {
	var t tally
	var none [fieldCount]bool
	seen := map[callKey]bool{}
	for _, id := range ids {
		k := callKey{id.Log, id.ID}
		if seen[k] {
			continue
		}
		seen[k] = true
		i, ok := a.calls[k]
		if !ok {
			t.block(fmt.Sprintf("no model call %q in the %s log", id.ID, id.Log), none)
			continue
		}
		t.add(a.items[i], none)
	}
	return t.totals()
}

// Step is one entry of a log sequence: a model call, or a gap with its reason.
type Step struct {
	Gap bool
	Ref logref.Ref
	// ID and Usage describe a model call.
	ID    string
	Usage Usage
	// Reason explains a gap.
	Reason string
}

func step(it item) Step {
	if it.gap {
		return Step{Gap: true, Ref: it.ref, Reason: it.reason}
	}
	return Step{Ref: it.ref, ID: it.id, Usage: it.usage}
}

// TurnSequence lists turn t's main-log model calls and gaps in log order,
// duplicates included. Main-log work whose placement is unknown is listed as a
// gap, since it may lie in the turn.
func (a *Accounting) TurnSequence(t TurnKey) []Step { return a.mainSequence(Turn(t)) }

// PreTurnSequence lists the main-log model calls and gaps placed before any
// turn, as TurnSequence does for a turn.
func (a *Accounting) PreTurnSequence() []Step { return a.mainSequence(PreTurn()) }

func (a *Accounting) mainSequence(s Scope) []Step {
	var steps []Step
	for _, it := range a.items {
		if it.scope.isRun {
			continue
		}
		switch s.holds(it.scope, it.placement) {
		case inside:
			steps = append(steps, step(it))
		case mayBeInside:
			s := step(it)
			if !it.gap {
				s = Step{Gap: true, Ref: it.ref, Reason: it.placement.unknownReason()}
			}
			steps = append(steps, s)
		}
	}
	return steps
}

// RunSequence lists run k's own model calls and gaps in log order, duplicates
// included.
func (a *Accounting) RunSequence(k RunKey) []Step {
	var steps []Step
	for _, it := range a.items {
		if it.scope == RunLog(k) {
			steps = append(steps, step(it))
		}
	}
	return steps
}

// Remainder is the session's unexplained token usage per field: the session
// total minus its mutually exclusive constituents, pre-turn work, each turn
// and unassigned work. It is unavailable when any of them is, or when the
// constituents exceed the session total.
func (a *Accounting) Remainder() Tokens {
	parts := []Tokens{a.Totals(PreTurn()).Tokens, a.Totals(UnassignedWork()).Tokens}
	seen := map[TurnKey]bool{}
	addTurn := func(p Placement) {
		if p.kind == placementTurn && !seen[p.turn] {
			seen[p.turn] = true
			parts = append(parts, a.Totals(Turn(p.turn)).Tokens)
		}
	}
	for _, it := range a.items {
		addTurn(it.placement)
	}
	for _, c := range a.cumulative {
		addTurn(c.placement)
	}
	session := a.Totals(Session()).fields()
	var v [fieldCount]Value
	for f := range v {
		v[f] = remainder(f, session[f], parts)
	}
	return tokens(v)
}

func remainder(f int, session Value, parts []Tokens) Value {
	if session.Basis == Unavailable {
		return session
	}
	n := session.N
	for _, p := range parts {
		pv := p.fields()[f]
		if pv.Basis == Unavailable {
			return pv
		}
		n -= pv.N
	}
	if n < 0 {
		return Value{Basis: Unavailable, Reason: fmt.Sprintf(
			"%s of turns, pre-turn and unassigned work exceed the session total by %d", fieldNames[f], -n)}
	}
	return Value{N: n, Basis: Derived}
}

func count(n int64, reason string) Value {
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
