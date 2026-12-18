package analysis

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
)

// maxHotspots caps the calls each tool-hotspots ranking names.
const maxHotspots = 3

// hotspot is a tool call with its first linked result.
type hotspot struct {
	call     *ToolCall
	result   *ToolOutcome
	duration time.Duration
	timed    bool
	// recorded marks a duration the result recorded, not a timestamp gap.
	recorded bool
	// slowest and largest are 1-based ranks, or 0 when unranked.
	slowest, largest int
}

// toolHotspots names the slowest tool calls, by the duration each linked
// result records or else the time from the call record to the result
// record, and the largest tool results, by the characters of their text
// content. Image blocks are counted apart. It also attributes the context
// growth between responses to the results in between.
func toolHotspots(s *Session, acct *accounting.Accounting) Finding {
	f := Finding{ID: "tool-hotspots", Title: "Tool hotspots"}
	if reason := hotspotsUnavailableReason(s); reason != "" {
		f.Summary = "Tool hotspots are unavailable: " + reason + "."
		f.Measurements = []Measurement{
			unavailable("timed_calls", "calls", reason),
			unavailable("untimed_calls", "calls", reason),
			unavailable("slowest_call_ms", "ms", reason),
			unavailable("slowest_call_id", "", reason),
			unavailable("slowest_call_tool", "", reason),
			unavailable("result_chars_total", "chars", reason),
			unavailable("largest_result_chars", "chars", reason),
			unavailable("largest_result_call_id", "", reason),
			unavailable("image_results", "results", reason),
			unavailable("image_result_bytes", "bytes", reason),
		}
		f.Measurements = append(f.Measurements, unavailableContextGrowth(reason)...)
		return f
	}

	results, spots := linkHotspots(s)
	var charsTotal, imageBytes int64
	images := 0
	for i := range s.ToolOutcomes {
		o := &s.ToolOutcomes[i]
		if o.StatusOnly || o.CallID != "" && results[callKey{o.Log, o.CallID}] != o {
			continue
		}
		charsTotal += o.ResultChars
		if o.ResultImages > 0 {
			images++
		}
		imageBytes += o.ResultImageBytes
	}
	timed := 0
	for _, h := range spots {
		if h.timed {
			timed++
		}
	}

	slowest := rankHotspots(spots, func(h *hotspot) (int64, bool) { return h.duration.Milliseconds(), h.timed })
	largest := rankHotspots(spots, func(h *hotspot) (int64, bool) {
		if h.result == nil {
			return 0, false
		}
		return h.result.ResultChars, h.result.ResultChars > 0
	})
	for i, h := range slowest {
		h.slowest = i + 1
	}
	for i, h := range largest {
		h.largest = i + 1
	}

	f.Measurements = []Measurement{
		{Name: "timed_calls", Value: timed, Unit: "calls", Basis: Derived},
		{Name: "untimed_calls", Value: len(spots) - timed, Unit: "calls", Basis: Derived},
	}
	if len(slowest) == 0 {
		const reason = "no tool call has a timestamped linked result"
		f.Measurements = append(f.Measurements,
			unavailable("slowest_call_ms", "ms", reason),
			unavailable("slowest_call_id", "", reason),
			unavailable("slowest_call_tool", "", reason))
	} else {
		top := slowest[0]
		basis := Derived
		if top.recorded {
			basis = Recorded
		}
		f.Measurements = append(f.Measurements,
			Measurement{Name: "slowest_call_ms", Value: top.duration.Milliseconds(), Unit: "ms", Basis: basis},
			hotspotCallID("slowest_call_id", top),
			Measurement{Name: "slowest_call_tool", Value: top.call.Name, Unit: "", Basis: Recorded})
	}
	f.Measurements = append(f.Measurements, Measurement{Name: "result_chars_total", Value: charsTotal, Unit: "chars", Basis: Derived})
	if len(largest) == 0 {
		const reason = "no linked tool result has text content"
		f.Measurements = append(f.Measurements,
			unavailable("largest_result_chars", "chars", reason),
			unavailable("largest_result_call_id", "", reason))
	} else {
		top := largest[0]
		f.Measurements = append(f.Measurements,
			Measurement{Name: "largest_result_chars", Value: top.result.ResultChars, Unit: "chars", Basis: Derived},
			hotspotCallID("largest_result_call_id", top))
	}
	f.Measurements = append(f.Measurements,
		Measurement{Name: "image_results", Value: images, Unit: "results", Basis: Derived},
		Measurement{Name: "image_result_bytes", Value: imageBytes, Unit: "bytes", Basis: Derived})

	growth := measureContextGrowth(s, acct, results)
	top, carried := topGrowth(growth, spots)
	f.Measurements = append(f.Measurements, contextGrowthMeasurements(growth, top, carried)...)

	f.Summary = hotspotsSummary(slowest, largest, images, imageBytes)
	if text := growthSummary(growth, spots, top, carried); text != "" {
		f.Summary += " " + text
	}
	notes, responses := growthNotes(growth, spots, top, carried)
	f.evidence = append(f.evidence, responses...)
	for _, h := range spots {
		ranked := h.slowest > 0 || h.largest > 0
		note := notes[h.result]
		if !ranked && note == "" {
			continue
		}
		label := h.evidenceLabel()
		if ranked {
			f.evidence = append(f.evidence, evidence(h.call.Ref, label+": call record; "+h.rankings()))
		}
		detail := label + ": result record"
		for _, part := range []string{h.rankings(), note} {
			if part != "" {
				detail += "; " + part
			}
		}
		f.evidence = append(f.evidence, evidence(h.result.Ref, detail))
	}
	slices.SortStableFunc(f.evidence, func(a, b EvidenceItem) int {
		if a.Log == b.Log {
			return cmp.Compare(a.Line, b.Line)
		}
		return cmp.Compare(slices.Index(s.Logs, a.Log), slices.Index(s.Logs, b.Log))
	})
	return f
}

// hotspotsUnavailableReason explains why tool hotspots cannot be measured, or
// is empty when they can.
func hotspotsUnavailableReason(s *Session) string {
	reason := s.toolActivityUnavailableReason()
	if reason == "" && !s.ToolResultsLinked {
		reason = "this source's tool results are not linked to their calls"
	}
	return reason
}

// linkHotspots links each tool call to its first result record, other than
// status-only records. It times the call by the duration the result records,
// or else by the gap between both records when they are timestamped in
// order. Each result counts once, from its first record, as in
// failed-attempts.
func linkHotspots(s *Session) (map[callKey]*ToolOutcome, []*hotspot) {
	results := map[callKey]*ToolOutcome{}
	for i := range s.ToolOutcomes {
		o := &s.ToolOutcomes[i]
		key := callKey{o.Log, o.CallID}
		if _, seen := results[key]; o.CallID != "" && !o.StatusOnly && !seen {
			results[key] = o
		}
	}
	spots := make([]*hotspot, 0, len(s.ToolCalls))
	for i := range s.ToolCalls {
		c := &s.ToolCalls[i]
		h := &hotspot{call: c}
		if c.ID != "" {
			h.result = results[callKey{c.Log, c.ID}]
		}
		switch r := h.result; {
		case r == nil:
		case r.DurationMS != nil:
			h.duration, h.timed, h.recorded = time.Duration(*r.DurationMS)*time.Millisecond, true, true
		case !c.Timestamp.IsZero() && !r.Timestamp.IsZero() && !r.Timestamp.Before(c.Timestamp):
			h.duration, h.timed = r.Timestamp.Sub(c.Timestamp), true
		}
		spots = append(spots, h)
	}
	return results, spots
}

// rankHotspots returns at most maxHotspots calls with a value, highest first;
// ties keep log order.
func rankHotspots(spots []*hotspot, value func(*hotspot) (int64, bool)) []*hotspot {
	var ranked []*hotspot
	for _, h := range spots {
		if _, ok := value(h); ok {
			ranked = append(ranked, h)
		}
	}
	slices.SortStableFunc(ranked, func(a, b *hotspot) int {
		va, _ := value(a)
		vb, _ := value(b)
		return cmp.Compare(vb, va)
	})
	return ranked[:min(len(ranked), maxHotspots)]
}

func hotspotCallID(name string, h *hotspot) Measurement {
	if h.call.ID == "" {
		return unavailable(name, "", "the call has no recorded id")
	}
	return Measurement{Name: name, Value: h.call.ID, Unit: "", Basis: Recorded}
}

func hotspotsSummary(slowest, largest []*hotspot, images int, imageBytes int64) string {
	var parts []string
	if len(slowest) == 0 {
		parts = append(parts, "No tool call has a timed result.")
	} else {
		items := make([]string, len(slowest))
		gaps := 0
		for i, h := range slowest {
			items[i] = h.summaryLabel("took " + formatMS(h.duration.Milliseconds()))
			if !h.recorded {
				gaps++
			}
		}
		text := "Slowest calls: " + strings.Join(items, ", ")
		switch gaps {
		case 0:
		case len(slowest):
			text += "; durations include any permission-prompt wait"
		default:
			text += "; durations from record timestamps include any permission-prompt wait"
		}
		parts = append(parts, text+".")
	}
	if len(largest) == 0 {
		parts = append(parts, "No tool result has text content.")
	} else {
		items := make([]string, len(largest))
		for i, h := range largest {
			items[i] = h.summaryLabel(fmt.Sprintf("returned %d characters", h.result.ResultChars))
		}
		parts = append(parts, "Largest results: "+strings.Join(items, ", ")+".")
	}
	if images > 0 {
		parts = append(parts, fmt.Sprintf("%d results carried images of %d encoded bytes in all.", images, imageBytes))
	}
	return strings.Join(parts, " ")
}

// named reads `<tool> "<input>"[ in subagent run <id>]`.
func (h *hotspot) named() string {
	label := h.call.Name
	if input := h.input(); input != "" {
		label += fmt.Sprintf(" %q", input)
	}
	if h.call.Run != nil {
		label += " in subagent run " + h.call.Run.ID
	}
	return label
}

// summaryLabel reads `<tool> "<input>" <what>[ in subagent run <id>]`.
func (h *hotspot) summaryLabel(what string) string {
	label := h.call.Name
	if input := h.input(); input != "" {
		label += fmt.Sprintf(" %q", input)
	}
	label += " " + what
	if h.call.Run != nil {
		label += " in subagent run " + h.call.Run.ID
	}
	return label
}

func (h *hotspot) evidenceLabel() string {
	label := h.call.Name + " call " + h.call.ID
	if h.call.Run != nil {
		label += " in subagent run " + h.call.Run.ID
	}
	if input := h.input(); input != "" {
		label += fmt.Sprintf(" (%s)", input)
	}
	return label
}

// input is the call's captured input, home directory shortened and capped,
// or empty when the source captured none.
func (h *hotspot) input() string {
	if h.call.Input == "" || h.call.Input == h.call.Name {
		return ""
	}
	home, _ := os.UserHomeDir()
	return failureText(h.call.Input, strings.TrimRight(home, string(os.PathSeparator)))
}

func (h *hotspot) rankings() string {
	var parts []string
	if h.slowest > 0 {
		parts = append(parts, fmt.Sprintf("slowest %d (%s)", h.slowest, formatMS(h.duration.Milliseconds())))
	}
	if h.largest > 0 {
		parts = append(parts, fmt.Sprintf("largest %d (%d characters)", h.largest, h.result.ResultChars))
	}
	return strings.Join(parts, "; ")
}
