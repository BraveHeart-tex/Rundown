package analysis_test

import (
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
)

// growthSession builds a one-turn Claude Code session from responses with the
// given input tokens, recorded at lines 10, 20, 30, ... and named r1, r2, ....
func growthSession(inputs ...int64) *analysis.Session {
	turn := &analysis.Turn{ID: "t1", Started: record(1)}
	s := &analysis.Session{Agent: "claude-code", Logs: []string{"main"}, ToolResultsLinked: true, Turns: []*analysis.Turn{turn}}
	for i, input := range inputs {
		id := "r" + string(rune('1'+i))
		usage := &analysis.UsageRecord{Ref: *record(10 * (i + 1)), ResponseID: id, Usage: analysis.TokenUsage{Input: input, Total: input}, Turn: turn}
		s.MainThreadResponses = append(s.MainThreadResponses, analysis.ModelResponse{Ref: usage.Ref, ResponseID: id, Usage: usage, Turn: turn})
		s.Responses = append(s.Responses, *usage)
		call := accountedCall(usage.Ref, turn, nil, tokens(input, 0, 0, 0))
		call.ID = id
		s.Accounting.Calls = append(s.Accounting.Calls, call)
	}
	return s
}

// addResult adds a call issued by response and its text result at line.
func addResult(s *analysis.Session, id, response string, callLine, line int, chars int64, images int) {
	s.ToolCalls = append(s.ToolCalls, analysis.ToolCall{Ref: *record(callLine), Name: "Read", ID: id, Turn: s.Turns[0], ResponseID: response, Input: id + ".md"})
	s.ToolOutcomes = append(s.ToolOutcomes, analysis.ToolOutcome{Ref: *record(line), Kind: "tool_result", CallID: id, ResultChars: chars, ResultImages: images, ResultImageBytes: int64(images) * 100})
}

func hotspots(t *testing.T, s *analysis.Session) *analysis.Finding {
	t.Helper()
	f, ok := analysis.Build(s, "").Finding("tool-hotspots")
	if !ok {
		t.Fatal("no tool-hotspots finding")
	}
	return f
}

func measurement(t *testing.T, f *analysis.Finding, name string) analysis.Measurement {
	t.Helper()
	for _, m := range f.Measurements {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("%s has no measurement %s", f.ID, name)
	return analysis.Measurement{}
}

// Catches growth split evenly, or given whole to one result, when a step
// holds two text results.
func TestContextGrowthSplitsTextResultsByCharacters(t *testing.T) {
	s := growthSession(1000, 5000, 5100)
	addResult(s, "small", "r1", 10, 11, 100, 0)
	addResult(s, "large", "r1", 10, 12, 300, 0)
	f := hotspots(t, s)
	expectMeasure(t, measurement(t, f, "largest_context_growth_tokens"), analysis.Derived, int64(3000), "")
	expectMeasure(t, measurement(t, f, "largest_context_growth_call_id"), analysis.Recorded, "large", "")
	// 3000 and 1000 tokens, each carried by the one later response.
	expectMeasure(t, measurement(t, f, "carried_tokens_total"), analysis.Hypothesis, int64(4000), "")
	items, _ := f.Evidence(0)
	var small string
	for _, item := range items {
		if item.Line == 11 {
			small = item.Detail
		}
	}
	if !strings.Contains(small, "context growth 1000 of the step's 4000 tokens") {
		t.Errorf("small result evidence = %q, want its 1000-token share", small)
	}
}

// Catches an image result's growth split by characters it does not have, or a
// joint step whose other result goes unnamed.
func TestContextGrowthAttributesImageStepsJointly(t *testing.T) {
	s := growthSession(1000, 9000, 9500)
	addResult(s, "shot", "r1", 10, 11, 0, 1)
	addResult(s, "notes", "r1", 10, 12, 50, 0)
	f := hotspots(t, s)
	expectMeasure(t, measurement(t, f, "largest_context_growth_tokens"), analysis.Derived, int64(8000), "")
	expectMeasure(t, measurement(t, f, "largest_context_growth_call_id"), analysis.Recorded, "shot", "")
	expectMeasure(t, measurement(t, f, "largest_carried_tokens"), analysis.Hypothesis, int64(8000), "")
	if want := `Read "shot.md" and Read "notes.md" together added 8000 tokens`; !strings.Contains(f.Summary, want) {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	items, _ := f.Evidence(0)
	want := map[int]string{
		11: "context growth 8000 tokens jointly with notes (image result)",
		12: "context growth 8000 tokens jointly with shot (image result)",
		20: "response r2 input 9000 tokens, 8000 more than response r1; context growth after shot, notes",
	}
	for _, item := range items {
		if w, ok := want[item.Line]; ok {
			if !strings.Contains(item.Detail, w) {
				t.Errorf("line %d detail = %q, want %q", item.Line, item.Detail, w)
			}
			delete(want, item.Line)
		}
	}
	if len(want) > 0 {
		t.Errorf("evidence %+v lacks lines %v", items, want)
	}
}

// Catches a result placed by its record position instead of its issuing
// response, and a result with no issuing response or no later response
// attributed growth or failing the finding.
func TestContextGrowthFollowsTheIssuingResponse(t *testing.T) {
	s := growthSession(1000, 41000, 42000)
	// r1's records run from line 10 to 15; its result sits at line 13.
	s.MainThreadResponses[0].Usage.Ref = *record(15)
	s.Accounting.Calls[0].Ref = *record(15)
	addResult(s, "between", "r1", 10, 13, 400, 0)
	addResult(s, "unlinked", "", 20, 21, 900, 0)
	addResult(s, "last", "r3", 30, 31, 900, 0)
	f := hotspots(t, s)
	expectMeasure(t, measurement(t, f, "largest_context_growth_tokens"), analysis.Derived, int64(40000), "")
	expectMeasure(t, measurement(t, f, "largest_context_growth_call_id"), analysis.Recorded, "between", "")
	expectMeasure(t, measurement(t, f, "carried_tokens_total"), analysis.Hypothesis, int64(40000), "")
	expectMeasure(t, measurement(t, f, "largest_result_call_id"), analysis.Recorded, "unlinked", "")
	items, _ := f.Evidence(0)
	for _, item := range items {
		if (item.Line == 21 || item.Line == 31) && strings.Contains(item.Detail, "context growth") {
			t.Errorf("line %d was attributed growth: %q", item.Line, item.Detail)
		}
	}
}
