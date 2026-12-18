package analysis

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// callKey names a tool call by its log and the source's call id.
type callKey struct{ log, id string }

// runLog is the accounting log of run, or the main log for nil.
func runLog(run *SubagentRun) accounting.LogScope {
	if run == nil {
		return accounting.MainLog()
	}
	return accounting.RunLog(accounting.RunKey(run.ID))
}

// contextStep runs from one model response to the next distinct response in
// the same turn or subagent run. Responses whose input totals zero are not
// endpoints.
type contextStep struct {
	from, to endpoint
	// growth is to's input minus from's input.
	growth int64
	// later counts the endpoints after to in the same turn or run.
	later int
	// results holds the step's linked tool results in record order.
	results []*ToolOutcome
	// joint marks a step holding an image result, attributed as a whole to
	// its first result.
	joint bool
}

// endpoint is a model response that bounds a context step.
type endpoint struct {
	ref   logref.Ref
	id    string
	input int64
}

// resultGrowth is one tool result's share of its step's context growth.
type resultGrowth struct {
	step   *contextStep
	tokens int64
}

func (g resultGrowth) carried() int64 { return g.tokens * int64(g.step.later) }

// contextGrowth attributes context growth between responses to the tool
// results returned in between.
type contextGrowth struct {
	reason string
	resets int
	// byResult holds the attributed share of each result. A joint step's
	// share belongs to its first result alone.
	byResult map[*ToolOutcome]resultGrowth
}

// measureContextGrowth reads its responses from acct, the session's accounting
// with its work placed in turns: pre-turn work and each turn on the main
// thread, and each subagent run, is one sequence of endpoints in log order. A
// gap in a sequence, such as an unreadable record or main-log work of unknown
// placement, makes growth unavailable, since the sequence is incomplete.
func measureContextGrowth(s *Session, acct *accounting.Accounting, results map[callKey]*ToolOutcome) contextGrowth {
	g := contextGrowth{byResult: map[*ToolOutcome]resultGrowth{}}
	if s.CallResponsesUnavailableReason != "" {
		g.reason = s.CallResponsesUnavailableReason
		return g
	}

	type sequence struct {
		log   accounting.LogScope
		steps []accounting.Step
	}
	sequences := []sequence{{accounting.MainLog(), acct.PreTurnSequence()}}
	for i := range s.Turns {
		sequences = append(sequences, sequence{accounting.MainLog(), acct.TurnSequence(turnKey(i + 1))})
	}
	for _, run := range s.SubagentRuns {
		sequences = append(sequences, sequence{runLog(run), acct.RunSequence(accounting.RunKey(run.ID))})
	}

	// steps maps an issuing response to the step that follows it.
	steps := map[accounting.CallID]*contextStep{}
	for _, seq := range sequences {
		var endpoints []endpoint
		for _, st := range seq.steps {
			if st.Gap {
				g.reason = st.Reason
				return g
			}
			input := st.Usage.Input.Value()
			if input.Basis == accounting.Unavailable {
				g.reason = input.Reason
				return g
			}
			if w := st.Usage.CacheWriteInput.Value(); w.Basis == accounting.Unavailable {
				g.reason = w.Reason
				return g
			}
			if input.N > 0 {
				endpoints = append(endpoints, endpoint{st.Ref, st.ID, input.N})
			}
		}
		for i := 0; i+1 < len(endpoints); i++ {
			from, to := endpoints[i], endpoints[i+1]
			step := &contextStep{from: from, to: to, growth: to.input - from.input, later: len(endpoints) - i - 2}
			if step.growth < 0 {
				// Compaction or a cache reset: nothing is attributed.
				g.resets++
				continue
			}
			steps[accounting.CallID{Log: seq.log, ID: from.id}] = step
		}
	}

	var attributed []*contextStep
	for i := range s.ToolCalls {
		c := &s.ToolCalls[i]
		if c.ID == "" || c.ResponseID == "" {
			continue
		}
		result := results[callKey{c.Log, c.ID}]
		step := steps[accounting.CallID{Log: runLog(c.Run), ID: c.ResponseID}]
		if result == nil || step == nil || slices.Contains(step.results, result) {
			continue
		}
		if len(step.results) == 0 {
			attributed = append(attributed, step)
		}
		step.results = append(step.results, result)
	}
	for _, step := range attributed {
		slices.SortStableFunc(step.results, func(a, b *ToolOutcome) int { return cmp.Compare(a.Line, b.Line) })
		var chars int64
		for _, r := range step.results {
			step.joint = step.joint || r.ResultImages > 0
			chars += r.ResultChars
		}
		switch {
		case step.joint || len(step.results) == 1:
			g.byResult[step.results[0]] = resultGrowth{step, step.growth}
		case chars == 0:
			for _, r := range step.results {
				g.byResult[r] = resultGrowth{step, step.growth / int64(len(step.results))}
			}
		default:
			for _, r := range step.results {
				g.byResult[r] = resultGrowth{step, step.growth * r.ResultChars / chars}
			}
		}
	}
	return g
}

// contextGrowthMeasurements appends the growth and carried-token
// measurements. top and carried name the results with the largest growth and
// the most carried tokens, or are nil when no result added context.
func contextGrowthMeasurements(g contextGrowth, top, carried *hotspot) []Measurement {
	if g.reason != "" {
		return unavailableContextGrowth(g.reason)
	}
	var total int64
	for _, share := range g.byResult {
		total += share.carried()
	}
	var ms []Measurement
	if top == nil {
		const reason = "no linked tool result is followed by context growth"
		ms = append(ms,
			unavailable("largest_context_growth_tokens", "tokens", reason),
			unavailable("largest_context_growth_call_id", "", reason))
	} else {
		ms = append(ms,
			Measurement{Name: "largest_context_growth_tokens", Value: g.byResult[top.result].tokens, Unit: "tokens", Basis: Derived},
			hotspotCallID("largest_context_growth_call_id", top))
	}
	if carried == nil {
		const reason = "no tool result's context growth is carried by a later response"
		ms = append(ms,
			unavailable("largest_carried_tokens", "tokens", reason),
			unavailable("largest_carried_call_id", "", reason))
	} else {
		ms = append(ms,
			Measurement{Name: "largest_carried_tokens", Value: g.byResult[carried.result].carried(), Unit: "tokens", Basis: Hypothesis},
			hotspotCallID("largest_carried_call_id", carried))
	}
	return append(ms,
		Measurement{Name: "carried_tokens_total", Value: total, Unit: "tokens", Basis: Hypothesis},
		Measurement{Name: "context_resets", Value: g.resets, Unit: "steps", Basis: Derived})
}

func unavailableContextGrowth(reason string) []Measurement {
	return []Measurement{
		unavailable("largest_context_growth_tokens", "tokens", reason),
		unavailable("largest_context_growth_call_id", "", reason),
		unavailable("largest_carried_tokens", "tokens", reason),
		unavailable("largest_carried_call_id", "", reason),
		unavailable("carried_tokens_total", "tokens", reason),
		unavailable("context_resets", "steps", reason),
	}
}

// topGrowth returns the spots whose results have the largest positive growth
// and the most positive carried tokens; ties keep log order.
func topGrowth(g contextGrowth, spots []*hotspot) (top, carried *hotspot) {
	for _, h := range spots {
		share, ok := g.byResult[h.result]
		if !ok || h.result == nil {
			continue
		}
		if share.tokens > 0 && (top == nil || share.tokens > g.byResult[top.result].tokens) {
			top = h
		}
		if c := share.carried(); c > 0 && (carried == nil || c > g.byResult[carried.result].carried()) {
			carried = h
		}
	}
	return top, carried
}

// growthSummary names the step behind the largest growth, every result in a
// joint step, and the most carried result when it differs.
func growthSummary(g contextGrowth, spots []*hotspot, top, carried *hotspot) string {
	if g.reason != "" || top == nil {
		return ""
	}
	share := g.byResult[top.result]
	who := top.named() + " added"
	if share.step.joint && len(share.step.results) > 1 {
		names := make([]string, 0, len(share.step.results))
		for _, r := range share.step.results {
			if h := spotFor(spots, r); h != nil {
				names = append(names, h.named())
			}
		}
		who = strings.Join(names, " and ") + " together added"
	}
	text := fmt.Sprintf("Largest context growth: %s %d tokens, carried by %d later responses.", who, share.tokens, share.step.later)
	if carried != nil && carried != top {
		c := g.byResult[carried.result]
		text += fmt.Sprintf(" Most carried: %s added %d tokens, carried by %d later responses.", carried.named(), c.tokens, c.step.later)
	}
	return text
}

func spotFor(spots []*hotspot, r *ToolOutcome) *hotspot {
	for _, h := range spots {
		if h.result == r {
			return h
		}
	}
	return nil
}

// growthNotes gives the evidence note for each result in the steps behind
// top and carried, and the evidence for those steps' later responses.
func growthNotes(g contextGrowth, spots []*hotspot, top, carried *hotspot) (map[*ToolOutcome]string, []EvidenceItem) {
	notes := map[*ToolOutcome]string{}
	var items []EvidenceItem
	var cited []*contextStep
	for _, h := range []*hotspot{top, carried} {
		if h == nil {
			continue
		}
		step := g.byResult[h.result].step
		if slices.Contains(cited, step) {
			continue
		}
		cited = append(cited, step)
		ids := make([]string, len(step.results))
		for i, r := range step.results {
			ids[i] = r.CallID
		}
		for _, r := range step.results {
			share, ok := g.byResult[r]
			var note string
			switch {
			case step.joint:
				note = fmt.Sprintf("context growth %d tokens jointly with %s (image result)", step.growth, strings.Join(slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == r.CallID }), ", "))
			case ok:
				note = fmt.Sprintf("context growth %d of the step's %d tokens", share.tokens, step.growth)
			}
			note += fmt.Sprintf("; carried by %d later responses", step.later)
			if ok {
				note += fmt.Sprintf(" (%d tokens)", share.carried())
			}
			notes[r] = note
		}
		items = append(items, evidence(step.to.ref, fmt.Sprintf("response %s input %d tokens, %d more than response %s; context growth after %s",
			step.to.id, step.to.input, step.growth, step.from.id, strings.Join(ids, ", "))))
	}
	return notes, items
}
