package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	claudeCostPrompt = `{"type":"user","sessionId":"7c1a0000-0000-4000-8000-000000000001","uuid":"u1","promptId":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"role":"user","content":"Run the tests."}}`
	claudeCostReply  = `{"type":"assistant","sessionId":"7c1a0000-0000-4000-8000-000000000001","uuid":"a1","timestamp":"2026-11-02T09:00:02Z","costUSD":0.125,"message":{"id":"msg_1","usage":{"input_tokens":1,"output_tokens":1},"stop_reason":"end_turn","content":[{"type":"text","text":"Done."}]}}`
	claudeCostFirst  = `{"type":"cost-state","sessionId":"7c1a0000-0000-4000-8000-000000000001","startTime":1793610000000,"totalCostUSD":0.25,"hasUnknownModelCost":false}`
	claudeCostLatest = `{"type":"cost-state","sessionId":"7c1a0000-0000-4000-8000-000000000001","startTime":1793610000000,"totalCostUSD":0.75000000012,"hasUnknownModelCost":false}`
)

func TestClaudeOverviewReportsLatestCostSnapshot(t *testing.T) {
	log := writeLog(t, "snapshots.jsonl", []string{claudeCostFirst, claudeCostPrompt, claudeCostReply, claudeCostLatest})
	runLog := filepath.Join(strings.TrimSuffix(log, ".jsonl"), "subagents", "agent-a1.jsonl")
	if err := os.MkdirAll(filepath.Dir(runLog), 0o755); err != nil {
		t.Fatal(err)
	}
	runReply := strings.Replace(claudeCostReply, `"uuid":"a1"`, `"uuid":"a2","isSidechain":true`, 1)
	runReply = strings.Replace(runReply, "msg_1", "msg_2", 1)
	runSnapshot := strings.Replace(claudeCostLatest, "0.75000000012", "2", 1)
	if err := os.WriteFile(runLog, []byte(runReply+"\n"+runSnapshot+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := overviewJSON(t, nil, log)
	if len(o.Session.Logs) != 2 || o.Session.Logs[1] != runLog {
		t.Fatalf("session logs = %v, want main and subagent log", o.Session.Logs)
	}
	assertMeasurement(t, findFinding(t, o, "cost-estimate"), "source_reported_cost_usd", 0.75000000012, "recorded")

	legacy := writeLog(t, "legacy.jsonl", []string{claudeCostPrompt, claudeCostReply})
	assertMeasurement(t, findFinding(t, overviewJSON(t, nil, legacy), "elapsed-span"), "elapsed_ms", 2000, "derived")
	assertMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms", 2000, "derived")
}

func TestClaudeOverviewWithholdsInvalidCostSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name, first, latest, reason string
	}{
		{
			"unknown model cost", claudeCostFirst,
			strings.Replace(claudeCostLatest, "false", "true", 1),
			"latest cost-state reports unknown model pricing",
		},
		{
			"different process starts", strings.Replace(claudeCostFirst, "1793610000000", "1793609900000", 1),
			claudeCostLatest, "covered cost-state snapshots disagree on startTime",
		},
		{
			"no total", claudeCostFirst,
			strings.Replace(claudeCostLatest, `"totalCostUSD":0.75000000012,`, "", 1),
			"latest cost-state records no totalCostUSD",
		},
		{
			"no pricing flag", claudeCostFirst,
			strings.Replace(claudeCostLatest, `,"hasUnknownModelCost":false`, "", 1),
			"latest cost-state records no hasUnknownModelCost",
		},
		{
			"earlier snapshot has no start", strings.Replace(claudeCostFirst, `"startTime":1793610000000,`, "", 1),
			claudeCostLatest, "a covered cost-state snapshot records no startTime",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := writeLog(t, "snapshots.jsonl", []string{tc.first, claudeCostPrompt, claudeCostReply, tc.latest})
			f := findFinding(t, overviewJSON(t, nil, log), "cost-estimate")
			assertUnavailable(t, f, "source_reported_cost_usd")
			if got := findMeasurement(t, f, "source_reported_cost_usd").Reason; got != tc.reason {
				t.Errorf("reason = %q, want %q", got, tc.reason)
			}
		})
	}
}

func TestClaudeCostEvidenceCitesLatestSnapshotWithoutTimestamp(t *testing.T) {
	log := writeLog(t, "snapshots.jsonl", []string{claudeCostPrompt, claudeCostReply, claudeCostFirst, claudeCostLatest})
	r := run(t, nil, "evidence", "--json", log, "cost-estimate")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		Evidence []struct {
			Log       string  `json:"log"`
			Line      int     `json:"line"`
			Record    string  `json:"record"`
			Timestamp *string `json:"timestamp"`
		} `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if len(out.Evidence) != 1 {
		t.Fatalf("evidence = %+v, want one snapshot", out.Evidence)
	}
	item := out.Evidence[0]
	if item.Log != log || item.Line != 4 || item.Record != "cost-state" {
		t.Errorf("evidence = %+v, want cost-state at %s:4", item, log)
	}
	if item.Timestamp == nil || *item.Timestamp != "" {
		t.Errorf("want timestamp field with an empty string in %s", r.stdout)
	}
}

func TestClaudeOverviewCurrentScopesCostSnapshots(t *testing.T) {
	secondReply := strings.NewReplacer("a1", "a2", "msg_1", "msg_2", "09:00:02", "09:00:02.5").Replace(claudeCostReply)
	request := strings.NewReplacer("u1", "u2", "p1", "p2", "09:00:00", "09:00:03").Replace(claudeCostPrompt)
	postCutoff := strings.NewReplacer("1793610000000", "1793610100000", "0.75000000012", "2").Replace(claudeCostLatest)
	for _, tc := range []struct {
		name   string
		before []string
		value  float64
		basis  string
	}{
		{"covered snapshots", []string{claudeCostFirst, claudeCostLatest}, 0.75000000012, "recorded"},
		{"only later snapshot", nil, 0.25, "derived"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{claudeCostPrompt, claudeCostReply, secondReply}
			lines = append(lines, tc.before...)
			lines = append(lines, request, postCutoff)
			env, _ := installClaudeLive(t, writeLog(t, "current.jsonl", lines))
			f := findFinding(t, overviewJSON(t, env, "current"), "cost-estimate")
			assertMeasurement(t, f, "source_reported_cost_usd", tc.value, tc.basis)
		})
	}
}
