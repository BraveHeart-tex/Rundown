package cli_test

import (
	"os"
	"strings"
	"testing"
)

var growthMeasurements = []string{"largest_context_growth_tokens", "largest_context_growth_call_id",
	"largest_carried_tokens", "largest_carried_call_id", "carried_tokens_total", "context_resets"}

// mainUsage gives the subagents fixture's msg_3 usage, which it lacks, so the
// main log alone does not make growth unavailable.
var mainUsage = []string{`"input":{}}]}}`,
	`"input":{}}],"usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}`}

// Catches an issuing response counted once per attempt it issued.
func TestRetryOverheadCountsAnIssuingResponseOnce(t *testing.T) {
	// msg_2 (120 tokens) issued Read's attempt toolu_3 and Bash's toolu_4;
	// msg_3 (3000), msg_4 (400) and msg_5 (50) issued one each.
	f := findFinding(t, overviewJSON(t, nil, claudeRepeatedLog), "failed-attempts")
	assertMeasurement(t, f, "retry_overhead_tokens", 3570, "hypothesis")
}

// Catches a sum that skips an issuing response it cannot count, understating
// the overhead and the savings.
func TestRetryOverheadNeedsEveryIssuingResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rewrite []string
		reason  string
	}{
		{"without usage", []string{
			`,"usage":{"input_tokens":20,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":380,"output_tokens_details":{"thinking_tokens":0}}`, ""},
			"no record of the response reports usage"},
		// A <synthetic> record is no model call, so its id resolves to none.
		{"unresolved", []string{`"id":"msg_4","type":"message","role":"assistant","model":"claude-sanitized"`,
			`"id":"msg_4","type":"message","role":"assistant","model":"<synthetic>"`},
			`no model call "msg_4" in the main thread log`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// msg_4 issued Bash's attempt toolu_6, in the group next-step chooses.
			o := overviewJSON(t, nil, rewriteLog(t, claudeRepeatedLog, tc.rewrite...))
			for _, m := range []struct{ finding, name string }{
				{"failed-attempts", "retry_overhead_tokens"}, {"next-step", "potential_savings_tokens"},
			} {
				f := findFinding(t, o, m.finding)
				assertUnavailable(t, f, m.name)
				if got := findMeasurement(t, f, m.name).Reason; got != tc.reason {
					t.Errorf("%s reason = %q, want %q", m.name, got, tc.reason)
				}
			}
		})
	}
}

// Catches a sequence with a gap read as complete, so growth is attributed
// across work the log does not show.
func TestContextGrowthNeedsCompleteSequences(t *testing.T) {
	for _, tc := range []struct {
		name   string
		log    func(t *testing.T) string
		reason func(log string) string
	}{
		{"unreadable run-log line", func(t *testing.T) string {
			return subagentSession(t, map[string][]string{"main": mainUsage,
				"a1": {`"agentId":"a1"}` + "\n", `"agentId":"a1"}` + "\nnot json\n"}})
		}, func(log string) string {
			dir := strings.TrimSuffix(log, ".jsonl") + "/subagents/agent-a1.jsonl"
			return "subagent run a1: " + dir + " line 2 is not a Claude Code log record"
		}},
		{"unreadable main-log line", func(t *testing.T) string { return "testdata/claude/uneven.jsonl" },
			func(log string) string { return log + " line 8 is not a Claude Code log record" }},
		{"inline sidechain call", func(t *testing.T) string {
			log := writeGrowthLog(t, []growthStep{{input: 10000, call: "toolu_a"}, {input: 30000}})
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			side := `{"type":"assistant","isSidechain":true,"timestamp":"2026-11-05T10:00:09Z","message":{"id":"msg_side","usage":{"input_tokens":50,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":50}}}` + "\n"
			if err := os.WriteFile(log, append(data, side...), 0o644); err != nil {
				t.Fatal(err)
			}
			return log
		}, func(string) string {
			return "the call is an inline sidechain record in the main log, so the work it belongs to is unknown"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := tc.log(t)
			f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
			want := tc.reason(log)
			for _, name := range growthMeasurements {
				assertUnavailable(t, f, name)
				if got := findMeasurement(t, f, name).Reason; got != want {
					t.Errorf("%s reason = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// Catches a run's response dropped from its sequence because session totals
// count its message id in the main log.
func TestContextGrowthKeepsARunResponseDeduplicatedFromTotals(t *testing.T) {
	growth := func(a1 ...string) (finding, measurement) {
		log := subagentSession(t, map[string][]string{"main": mainUsage, "a1": a1})
		f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
		return f, findMeasurement(t, f, "largest_context_growth_tokens")
	}
	_, own := growth(`"cache_read_input_tokens":500`, `"cache_read_input_tokens":90500`)
	// Run a1's msg_s2, renamed to the main log's msg_2, counts once in
	// session totals, in the main log, and stays an endpoint in a1.
	f, renamed := growth(`"id":"msg_s2"`, `"id":"msg_2"`, `"cache_read_input_tokens":500`, `"cache_read_input_tokens":90500`)
	if own.Basis != "derived" || renamed.Basis != "derived" || renamed.Value != own.Value {
		t.Fatalf("largest growth = %v %s, want run a1's %v %s", renamed.Value, renamed.Basis, own.Value, own.Basis)
	}
	if !strings.Contains(f.Summary, "in subagent run a1 added") {
		t.Errorf("summary = %q, want it to name subagent run a1", f.Summary)
	}
}

// Catches next-step taking its token denominator from anywhere but the
// session total, so a carried result competes on an unknown share.
func TestNextStepNeedsTheSessionTokenTotal(t *testing.T) {
	// msg_7, which carries Read's result, records no output tokens: its input,
	// and so the growth, stays known, but the session total does not.
	o := overviewJSON(t, nil, rewriteLog(t, claudeNextStepLog, `,"output_tokens":920`, ""))
	assertUnavailable(t, findFinding(t, o, "token-usage"), "total_tokens")
	assertMeasurement(t, findFinding(t, o, "tool-hotspots"), "largest_carried_tokens", 1050, "hypothesis")
	f := findFinding(t, o, "next-step")
	if got := findMeasurement(t, f, "suggestion_kind").Value; got != "failures" {
		t.Errorf("suggestion_kind = %v, want failures over the carried result; summary %q", got, f.Summary)
	}
	assertUnavailable(t, f, "suggestion_share")
	if got, want := findMeasurement(t, f, "suggestion_share").Reason, "output_tokens is missing from the response"; got != want {
		t.Errorf("suggestion_share reason = %q, want %q", got, want)
	}
	assertMeasurement(t, f, "potential_savings_tokens", 70, "hypothesis")
}
