package analysis

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// callKey names a tool call by its log and the source's call id.
type callKey struct{ log, id string }

// contextStep runs from one model response to the next distinct response in
// the same turn or subagent run. Responses whose input totals zero, such as
// <synthetic> records, are not endpoints.
type contextStep struct {
	from, to *UsageRecord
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

func measureContextGrowth(s *Session, results map[callKey]*ToolOutcome) contextGrowth {
	g := contextGrowth{byResult: map[*ToolOutcome]resultGrowth{}}
	if s.CallResponsesUnavailableReason != "" {
		g.reason = s.CallResponsesUnavailableReason
		return g
	}

	// Each turn on the main thread, and each subagent run, is one sequence of
	// endpoints in log order. A record's Run names its sequence's run, or is
	// nil on the main thread.
	var sequences [][]*UsageRecord
	byTurn := map[*Turn]int{}
	for i := range s.MainThreadResponses {
		r := &s.MainThreadResponses[i]
		if r.Usage == nil {
			g.reason = "at least one model response has no recorded token usage"
			return g
		}
		if r.TurnUnlinkedReason != "" {
			// An unplaced response ends no step and starts none.
			sequences = append(sequences, []*UsageRecord{r.Usage})
			continue
		}
		seq, ok := byTurn[r.Turn]
		if !ok {
			seq = len(sequences)
			byTurn[r.Turn] = seq
			sequences = append(sequences, nil)
		}
		sequences[seq] = append(sequences[seq], r.Usage)
	}
	for _, run := range s.SubagentRuns {
		if run.ResponsesWithoutUsage > 0 {
			g.reason = "subagent run " + run.ID + " has at least one model response with no recorded token usage"
			return g
		}
		var seq []*UsageRecord
		for i := range run.Responses {
			seq = append(seq, &run.Responses[i])
		}
		sequences = append(sequences, seq)
	}

	// steps maps an issuing response to the step that follows it.
	type responseKey struct {
		run *SubagentRun
		id  string
	}
	steps := map[responseKey]*contextStep{}
	for _, seq := range sequences {
		var endpoints []*UsageRecord
		for _, r := range seq {
			if r.Usage.CacheWriteMissing {
				g.reason = "at least one model response omits cache write tokens"
				return g
			}
			if r.Usage.Input > 0 {
				endpoints = append(endpoints, r)
			}
		}
		for i := 0; i+1 < len(endpoints); i++ {
			from, to := endpoints[i], endpoints[i+1]
			step := &contextStep{from: from, to: to, growth: to.Usage.Input - from.Usage.Input, later: len(endpoints) - i - 2}
			if step.growth < 0 {
				// Compaction or a cache reset: nothing is attributed.
				g.resets++
				continue
			}
			steps[responseKey{from.Run, from.ResponseID}] = step
		}
	}

	var attributed []*contextStep
	for i := range s.ToolCalls {
		c := &s.ToolCalls[i]
		if c.ID == "" || c.ResponseID == "" {
			continue
		}
		result := results[callKey{c.Log, c.ID}]
		step := steps[responseKey{c.Run, c.ResponseID}]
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
		items = append(items, evidence(step.to.Ref, fmt.Sprintf("response %s input %d tokens, %d more than response %s; context growth after %s",
			step.to.ResponseID, step.to.Usage.Input, step.growth, step.from.ResponseID, strings.Join(ids, ", "))))
	}
	return notes, items
}
