package cli_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	finishedMsg3Usage = `"stop_reason":"tool_use","usage":{"input_tokens":2,"cache_creation_input_tokens":100,"cache_read_input_tokens":1200,"output_tokens":30,"output_tokens_details":{"thinking_tokens":0},"service_tier":"standard"}`
	runMsgS1Usage     = `"stop_reason":"end_turn","usage":{"input_tokens":5,"cache_creation_input_tokens":500,"cache_read_input_tokens":0,"output_tokens":30,"output_tokens_details":{"thinking_tokens":5},"service_tier":"standard"}`
)

// completeParent gives the subagents fixture's msg_3, the one main-thread call
// without usage, 1011 tokens, so the main log's usage is complete.
var completeParent = []string{`"message":{"id":"msg_3",`,
	`"message":{"id":"msg_3","usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":1000,"output_tokens":10,"output_tokens_details":{"thinking_tokens":0}},`}

// writeEdited writes the result of edit on log to a temp file.
func writeEdited(t *testing.T, log string, edit func(string) string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return writeLog(t, "edited.jsonl", []string{strings.TrimSuffix(edit(string(data)), "\n")})
}

// withoutUnreadableLines copies log without the lines that are not JSON, so a
// test of its usage is not a test of the coverage gap they leave.
func withoutUnreadableLines(t *testing.T, log string) string {
	t.Helper()
	return writeEdited(t, log, func(s string) string {
		lines := strings.Split(s, "\n")
		kept := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return l != "" && !json.Valid([]byte(l)) })
		if len(kept) == len(lines) {
			t.Fatalf("%s has no unreadable line", log)
		}
		return strings.Join(kept, "\n")
	})
}

// tokenWant is one expected token-usage measurement. Without a basis it is
// unavailable with a reason containing reason.
type tokenWant struct {
	name   string
	value  float64
	basis  string
	reason string
}

func assertTokens(t *testing.T, f finding, want []tokenWant) {
	t.Helper()
	for _, w := range want {
		if w.basis != "" {
			assertMeasurement(t, f, w.name, w.value, w.basis)
			continue
		}
		assertUnavailable(t, f, w.name)
		if r := findMeasurement(t, f, w.name).Reason; !strings.Contains(r, w.reason) {
			t.Errorf("%s reason = %q, want it to contain %q", w.name, r, w.reason)
		}
	}
}

// Catches a token total that sums only the calls that happen to record usage,
// and a gap that spreads to a scope that cannot hold it.
func TestOverviewNeverReportsAPartialTokenTotal(t *testing.T) {
	const noUsage = "no record of the response reports usage"
	for _, tc := range []struct {
		name string
		log  func(t *testing.T) string
		want []tokenWant
	}{
		{"main-thread call without usage", func(t *testing.T) string {
			return rewriteLog(t, claudeFinishedLog, finishedMsg3Usage, `"stop_reason":"tool_use"`)
		}, []tokenWant{
			{name: "total_tokens", reason: noUsage},
			{name: "per_response_total_tokens", reason: noUsage},
			{name: "main_thread_total_tokens", reason: noUsage},
			{name: "responses", value: 4, basis: "derived"},
			{name: "model_calls", value: 5, basis: "derived"},
		}},
		{"subagent-run call without usage", func(t *testing.T) string {
			// msg_s1 records its usage on two lines.
			return subagentSession(t, map[string][]string{"main": completeParent,
				"a1": {runMsgS1Usage, `"stop_reason":"end_turn"`, runMsgS1Usage, `"stop_reason":"end_turn"`}})
		}, []tokenWant{
			{name: "total_tokens", reason: noUsage},
			{name: "subagent_total_tokens", reason: noUsage},
			{name: "main_thread_total_tokens", value: 3206, basis: "derived"},
			{name: "subagent_runs", value: 2, basis: "derived"},
		}},
		{"no model call", func(t *testing.T) string {
			return writeLog(t, "idle.jsonl", []string{
				`{"type":"user","sessionId":"7c1a0000-0000-4000-8000-000000000012","uuid":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"content":"Run the tests."}}`,
			})
		}, []tokenWant{
			{name: "total_tokens", basis: "derived"},
			{name: "responses", basis: "derived"},
			{name: "model_calls", basis: "derived"},
		}},
		{"skipped record", func(*testing.T) string { return claudeUnevenLog }, []tokenWant{
			{name: "total_tokens", reason: "is not a Claude Code log record"},
			{name: "per_response_total_tokens", reason: "is not a Claude Code log record"},
			{name: "responses", reason: "is not a Claude Code log record"},
			{name: "model_calls", reason: "is not a Claude Code log record"},
		}},
		{"skipped record before a Codex running total", func(t *testing.T) string {
			return writeEdited(t, finishedLog, func(s string) string { return strings.Replace(s, "\n", "\nnot json\n", 1) })
		}, []tokenWant{
			{name: "total_tokens", value: 4500, basis: "recorded"},
			{name: "main_thread_total_tokens", value: 4500, basis: "recorded"},
			{name: "uncached_input_tokens", value: 1900, basis: "derived"},
			{name: "per_response_total_tokens", reason: "line 2"},
			{name: "responses", reason: "line 2"},
			{name: "model_calls", reason: "line 2"},
		}},
		{"unreadable subagent log", func(*testing.T) string { return claudeUnreadableSubLog }, []tokenWant{
			{name: "main_thread_total_tokens", value: 2195, basis: "derived"},
			{name: "total_tokens", reason: "agent-b1.jsonl"},
			{name: "subagent_total_tokens", reason: "agent-b1.jsonl"},
			{name: "subagent_runs", reason: "agent-b1.jsonl"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertTokens(t, findFinding(t, overviewJSON(t, nil, tc.log(t)), "token-usage"), tc.want)
		})
	}

	t.Run("unplaceable Codex thread", func(t *testing.T) {
		env, _ := installCodexLive(t, codexSpawnLog)
		installCodexThread(t, env, codexReviewID, "nested-review")
		const reason = "cannot be placed before the request turn"
		assertTokens(t, findFinding(t, overviewJSON(t, env, "current"), "token-usage"), []tokenWant{
			{name: "main_thread_total_tokens", value: 100, basis: "recorded"},
			{name: "total_tokens", reason: reason},
			{name: "subagent_total_tokens", reason: reason},
			{name: "subagent_runs", reason: reason},
		})
	})
}

// Catches a record Claude Code wrote itself, such as an API error notice,
// counted as a model call or hiding the real call's reasoning.
func TestOverviewLeavesSyntheticRecordsOutOfTokenUsage(t *testing.T) {
	log := writeLog(t, "synthetic.jsonl", []string{
		`{"type":"user","sessionId":"7c1a0000-0000-4000-8000-000000000013","uuid":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"content":"Run the tests."}}`,
		`{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_real","model":"claude-sanitized","usage":{"input_tokens":5,"cache_creation_input_tokens":0,"cache_read_input_tokens":7,"output_tokens":11,"output_tokens_details":{"thinking_tokens":3}}}}`,
		`{"type":"assistant","timestamp":"2026-11-02T09:00:02Z","message":{"id":"msg_notice","model":"<synthetic>","usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}`,
	})
	assertTokens(t, findFinding(t, overviewJSON(t, nil, log), "token-usage"), []tokenWant{
		{name: "model_calls", value: 1, basis: "derived"},
		{name: "responses", value: 1, basis: "derived"},
		{name: "reasoning_output_tokens", value: 3, basis: "derived"},
		{name: "total_tokens", value: 23, basis: "derived"},
	})
}

// Catches a running total that counts inherited history, in the total or in
// the evidence that claims to support it.
func TestCodexMarkerOnlyThreadTotalsItsOwnCalls(t *testing.T) {
	// The thread names no forked_from_id and its running total holds the 4500
	// inherited tokens as well as resp_child's 1000.
	log := rewriteLog(t, "testdata/codex/subagent-fork.jsonl",
		`"forked_from_id":"01a20000-0000-7000-8000-000000000001",`, "",
		`"thread_token_usage":{"input_tokens":950,"cached_input_tokens":50,"output_tokens":50,"reasoning_output_tokens":10,"total_tokens":1000}`,
		`"thread_token_usage":{"input_tokens":5350,"cached_input_tokens":50,"output_tokens":150,"reasoning_output_tokens":10,"total_tokens":5500}`)
	assertTokens(t, findFinding(t, overviewJSON(t, nil, log), "token-usage"), []tokenWant{
		{name: "total_tokens", value: 1000, basis: "derived"},
		{name: "main_thread_total_tokens", value: 1000, basis: "derived"},
		{name: "per_response_total_tokens", value: 1000, basis: "derived"},
	})
	e := evidenceJSON(t, log, "token-usage")
	if len(e.Evidence) != 1 || e.Evidence[0].Line != 5 || e.Evidence[0].Detail != "response resp_child reported 1000 tokens" {
		t.Errorf("evidence = %+v, want only resp_child's record", e.Evidence)
	}
}

// Catches a call without a total shown as a zero or a partial count.
func TestClaudeEvidenceSaysWhyACallHasNoTokenTotal(t *testing.T) {
	log := "testdata/claude/missing-cache-write.jsonl"
	found := false
	for _, item := range evidenceJSON(t, log, "token-usage").Evidence {
		if strings.Contains(item.Detail, "has no token total: ") {
			found = true
			if !strings.Contains(item.Detail, "cache_creation_input_tokens is missing") || strings.Contains(item.Detail, "reported") {
				t.Errorf("detail = %q, want only the missing field", item.Detail)
			}
		}
	}
	if !found {
		t.Error("no evidence item gives a reason for the missing total")
	}
}
