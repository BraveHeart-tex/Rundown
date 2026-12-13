package cli_test

import (
	"fmt"
	"strings"
	"testing"
)

const growthHead = `"isSidechain":false,"userType":"external","cwd":"/work/example","sessionId":"7c1a0000-0000-4000-8000-000000000090","version":"2.1.300","gitBranch":"main"`

// growthLog is a one-turn Claude Code log. Each step is a response with the
// given cache-read input; a step with a call id issues that Read call and is
// followed by its result. A negative input writes a response without usage,
// and the model "<synthetic>" writes a zero-input synthetic response.
type growthStep struct {
	input int
	call  string
	model string
}

func writeGrowthLog(t *testing.T, steps []growthStep) string {
	t.Helper()
	lines := []string{`{"parentUuid":null,` + growthHead + `,"type":"user","message":{"role":"user","content":"Read the files."},"uuid":"u0","timestamp":"2026-11-05T10:00:00.000Z","promptId":"p1"}`}
	for i, step := range steps {
		n := i + 1
		content := `[{"type":"text","text":"sanitized"}]`
		stop := "end_turn"
		if step.call != "" {
			content = fmt.Sprintf(`[{"type":"tool_use","id":"%s","name":"Read","input":{"file_path":"/work/example/%s.md"}}]`, step.call, step.call)
			stop = "tool_use"
		}
		model := cmpOr(step.model, "claude-sanitized")
		usage := fmt.Sprintf(`,"usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":%d,"output_tokens":1}`, step.input)
		if step.input < 0 {
			usage = ""
		}
		lines = append(lines, fmt.Sprintf(`{"parentUuid":"u0",%s,"type":"assistant","message":{"id":"msg_%d","type":"message","role":"assistant","model":"%s","content":%s,"stop_reason":"%s"%s},"requestId":"req_%d","uuid":"a%d","timestamp":"2026-11-05T10:00:%02d.000Z"}`,
			growthHead, n, model, content, stop, usage, n, n, 2*n))
		if step.call != "" {
			lines = append(lines, fmt.Sprintf(`{"parentUuid":"a%d",%s,"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"%s","content":"sanitized file body"}]},"uuid":"r%d","timestamp":"2026-11-05T10:00:%02d.000Z"}`,
				n, growthHead, step.call, n, 2*n+1))
		}
	}
	return writeLog(t, "growth.jsonl", lines)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Catches growth attributed to the wrong result or taken from anything but
// the inputs around it, and carried tokens counting the wrong responses.
func TestClaudeToolHotspotsMeasureContextGrowth(t *testing.T) {
	log := writeGrowthLog(t, []growthStep{{input: 10000, call: "toolu_big"}, {input: 50000}, {input: 52000}, {input: 54000}})
	f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
	assertMeasurement(t, f, "largest_context_growth_tokens", 40000, "derived")
	assertValue(t, f, "largest_context_growth_call_id", "toolu_big", "recorded")
	assertMeasurement(t, f, "largest_carried_tokens", 80000, "hypothesis")
	assertValue(t, f, "largest_carried_call_id", "toolu_big", "recorded")
	assertMeasurement(t, f, "carried_tokens_total", 80000, "hypothesis")
	assertMeasurement(t, f, "context_resets", 0, "derived")
	if want := `Largest context growth: Read "/work/example/toolu_big.md" added 40000 tokens, carried by 2 later responses.`; !strings.Contains(f.Summary, want) {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
}

// Catches a drop in input attributed as growth or left uncounted, and a
// zero-input synthetic response counted as a reset or ending a step.
func TestClaudeToolHotspotsCountContextResets(t *testing.T) {
	log := writeGrowthLog(t, []growthStep{
		{input: 10000, call: "toolu_a"},
		{input: 30000, call: "toolu_b"},
		{input: 0, model: "<synthetic>"},
		{input: 35000, call: "toolu_c"},
		{input: 5000},
		{input: 6000},
	})
	f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
	assertMeasurement(t, f, "context_resets", 1, "derived")
	assertMeasurement(t, f, "largest_context_growth_tokens", 20000, "derived")
	assertValue(t, f, "largest_context_growth_call_id", "toolu_a", "recorded")
	// toolu_a: 20000 x 3 later responses; toolu_b, across the synthetic
	// response: 5000 x 2; toolu_c precedes the reset and attributes nothing.
	assertMeasurement(t, f, "carried_tokens_total", 70000, "hypothesis")
}

// Catches growth measured across a response whose input is unknown.
func TestClaudeToolHotspotsContextGrowthNeedsUsage(t *testing.T) {
	log := writeGrowthLog(t, []growthStep{{input: 10000, call: "toolu_a"}, {input: -1}, {input: 30000}})
	f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
	for _, name := range []string{"largest_context_growth_tokens", "largest_context_growth_call_id", "largest_carried_tokens", "largest_carried_call_id", "carried_tokens_total", "context_resets"} {
		assertUnavailable(t, f, name)
		if m := findMeasurement(t, f, name); m.Reason != "at least one model response has no recorded token usage" {
			t.Errorf("%s reason = %q", name, m.Reason)
		}
	}
	assertValue(t, f, "largest_result_call_id", "toolu_a", "recorded")
}

// Catches a subagent run's responses keyed to the main thread, so a run's
// results attribute nothing or match a main-thread step.
func TestClaudeToolHotspotsMeasureContextGrowthInSubagentRuns(t *testing.T) {
	// msg_s2 now reads 90500 cached tokens: 90501 after msg_s1's 505.
	log := subagentSession(t, map[string][]string{"a1": {`"cache_read_input_tokens":500`, `"cache_read_input_tokens":90500`}})
	// The main log's msg_3 records no usage, which would make growth unavailable.
	copyFile(t, rewriteLog(t, log, `"input":{}}]}}`,
		`"input":{}}],"usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}`), log)
	f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
	growth := findMeasurement(t, f, "largest_context_growth_tokens")
	id := findMeasurement(t, f, "largest_context_growth_call_id")
	if growth.Basis != "derived" || (id.Value != "toolu_s1" && id.Value != "toolu_read") {
		t.Fatalf("largest growth = %v on %v, want a subagent run a1 call", growth.Value, id.Value)
	}
	if !strings.Contains(f.Summary, "in subagent run a1 added") {
		t.Errorf("summary = %q, want it to name subagent run a1", f.Summary)
	}
}

// Catches growth measured across a subagent-run response whose input is
// unknown, which a run's usage-only responses would otherwise skip.
func TestClaudeToolHotspotsContextGrowthNeedsSubagentRunUsage(t *testing.T) {
	// A response without usage between run a1's msg_s1 and msg_s2.
	mid := `{"parentUuid":null,"isSidechain":true,"sessionId":"7c1a0000-0000-4000-8000-000000000010","type":"assistant","message":{"id":"msg_s_mid","type":"message","role":"assistant","model":"claude-sanitized","content":[{"type":"text","text":"sanitized"}],"stop_reason":"end_turn"},"uuid":"s4b","timestamp":"2026-11-03T09:00:07.500Z","agentId":"a1"}`
	log := subagentSession(t, map[string][]string{"a1": {
		`"uuid":"s4","timestamp":"2026-11-03T09:00:07.000Z","agentId":"a1"}`,
		`"uuid":"s4","timestamp":"2026-11-03T09:00:07.000Z","agentId":"a1"}` + "\n" + mid,
	}})
	// The main log's msg_3 records no usage, which would make growth unavailable.
	copyFile(t, rewriteLog(t, log, `"input":{}}]}}`,
		`"input":{}}],"usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}`), log)
	f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
	for _, name := range []string{"largest_context_growth_tokens", "largest_context_growth_call_id", "largest_carried_tokens", "largest_carried_call_id", "carried_tokens_total", "context_resets"} {
		assertUnavailable(t, f, name)
		if m := findMeasurement(t, f, name); m.Reason != "subagent run a1 has at least one model response with no recorded token usage" {
			t.Errorf("%s reason = %q", name, m.Reason)
		}
	}
}
