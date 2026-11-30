package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	claudeFinishedLog = "testdata/claude/finished.jsonl"
	claudeUnevenLog   = "testdata/claude/uneven.jsonl"
)

func TestClaudeOverviewIdentifiesSessionCoverage(t *testing.T) {
	o := overviewJSON(t, nil, claudeFinishedLog)

	if o.Session.ID != "7c1a0000-0000-4000-8000-000000000001" || o.Session.Agent != "claude-code" {
		t.Errorf("session = %+v", o.Session)
	}
	if o.Session.CWD != "/work/example" || o.Session.AgentVersion != "2.1.300" {
		t.Errorf("session = %+v", o.Session)
	}
	if len(o.Session.Logs) != 1 || o.Session.Logs[0] != claudeFinishedLog {
		t.Errorf("logs = %v", o.Session.Logs)
	}
	c := o.Coverage
	if c.FirstEventAt != "2026-11-02T09:00:00Z" || c.LastEventAt != "2026-11-02T09:01:10.2Z" {
		t.Errorf("coverage span = %s .. %s", c.FirstEventAt, c.LastEventAt)
	}
	if c.TurnsStarted != 2 || c.TurnsCompleted != 2 || c.TurnsInterrupted != 0 || c.TurnsWithoutOutcome != 0 {
		t.Errorf("coverage turns = %+v", c)
	}
	// Metadata records without a timestamp are read but do not set the span.
	if c.RecordsRead != 17 || c.RecordsSkipped != 0 {
		t.Errorf("coverage records = %+v", c)
	}
	assertMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms", 70200, "derived")
}

func TestClaudeOverviewCountsRepeatedUsageRecordsOnce(t *testing.T) {
	// Claude Code writes one record per content block and repeats the
	// message's usage on each; msg_1 and msg_4 appear twice.
	o := overviewJSON(t, nil, claudeFinishedLog)
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "input_tokens", 6259, "derived")
	assertMeasurement(t, f, "cached_input_tokens", 4900, "derived")
	assertMeasurement(t, f, "output_tokens", 220, "derived")
	assertMeasurement(t, f, "reasoning_output_tokens", 20, "derived")
	assertMeasurement(t, f, "total_tokens", 6479, "derived")
	assertMeasurement(t, f, "responses", 5, "derived")
	assertMeasurement(t, f, "per_response_total_tokens", 6479, "derived")
}

func TestClaudeOverviewSummarizesToolActivity(t *testing.T) {
	o := overviewJSON(t, nil, claudeFinishedLog)
	f := findFinding(t, o, "tool-activity")
	assertMeasurement(t, f, "tool_calls", 4, "derived")
	assertMeasurement(t, f, "calls:Bash", 2, "derived")
	assertMeasurement(t, f, "calls:Edit", 1, "derived")
	assertMeasurement(t, f, "calls:Read", 1, "derived")
	assertMeasurement(t, f, "failed_tool_items", 1, "derived")
}

func TestClaudeEvidenceReturnsToolRecords(t *testing.T) {
	r := run(t, nil, "evidence", "--json", claudeFinishedLog, "tool-activity")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if e.SessionID != "7c1a0000-0000-4000-8000-000000000001" {
		t.Errorf("session id = %q", e.SessionID)
	}
	var lines []int
	for _, item := range e.Evidence {
		lines = append(lines, item.Line)
	}
	// Four tool_use records and the tool_result marked is_error.
	if want := []int{4, 6, 7, 11, 12}; !equalInts(lines, want) {
		t.Errorf("evidence lines = %v, want %v", lines, want)
	}
	if got := e.Evidence[2]; got.Record != "user" || got.Timestamp != "2026-11-02T09:00:20Z" ||
		!strings.Contains(got.Detail, "is_error") {
		t.Errorf("failed tool evidence = %+v", got)
	}
}

func TestClaudeOverviewReportsUnevenTimingCoverage(t *testing.T) {
	// Turn 1 records a duration, turn 2 is interrupted, turn 3 has no
	// recorded outcome; one line is not valid JSON.
	o := overviewJSON(t, nil, claudeUnevenLog)
	c := o.Coverage
	if c.TurnsStarted != 3 || c.TurnsCompleted != 1 || c.TurnsInterrupted != 1 || c.TurnsWithoutOutcome != 1 {
		t.Errorf("coverage turns = %+v", c)
	}
	if c.RecordsRead != 12 || c.RecordsSkipped != 1 {
		t.Errorf("coverage records = %+v", c)
	}
	f := findFinding(t, o, "turn-timing")
	assertMeasurement(t, f, "timed_turns", 1, "derived")
	assertMeasurement(t, f, "total_turn_duration_ms", 5000, "derived")
	assertMeasurement(t, f, "longest_turn_duration_ms", 5000, "recorded")
	if m := findMeasurement(t, f, "longest_turn_id"); m.Value != "a1" || m.Basis != "recorded" {
		t.Errorf("longest_turn_id = %+v", m)
	}
	// msg_d's second record reports more output; the last record wins.
	tokens := findFinding(t, o, "token-usage")
	assertMeasurement(t, tokens, "output_tokens", 77, "derived")
	assertMeasurement(t, tokens, "total_tokens", 2299, "derived")
	assertMeasurement(t, tokens, "responses", 4, "derived")
	// This older log records no thinking token counts.
	assertUnavailable(t, tokens, "reasoning_output_tokens")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "failed_tool_items", 1, "derived")
}

func TestClaudeOverviewLabelsSourceReportedCost(t *testing.T) {
	// msg_d is written twice with the same costUSD; it counts once, from
	// its last record.
	o := overviewJSON(t, nil, claudeUnevenLog)
	f := findFinding(t, o, "cost-estimate")
	if f.Title != "Source-reported cost estimate" {
		t.Errorf("title = %q", f.Title)
	}
	m := findMeasurement(t, f, "source_reported_cost_usd")
	if m.Basis != "derived" || m.Unit != "usd" || m.Value != 0.02 {
		t.Errorf("cost = %+v", m)
	}
	if !strings.Contains(f.Summary, "source-reported") {
		t.Errorf("summary = %q", f.Summary)
	}

	r := run(t, nil, "evidence", "--json", claudeUnevenLog, "cost-estimate")
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	var lines []int
	for _, item := range e.Evidence {
		lines = append(lines, item.Line)
	}
	if want := []int{2, 4, 7, 13}; !equalInts(lines, want) {
		t.Errorf("evidence lines = %v, want %v", lines, want)
	}
}

func TestClaudeOverviewShowsMissingCostAsUnavailable(t *testing.T) {
	o := overviewJSON(t, nil, claudeFinishedLog)
	assertUnavailable(t, findFinding(t, o, "cost-estimate"), "source_reported_cost_usd")
}

func TestClaudeOverviewResolvesSessionIDUnderConfigDir(t *testing.T) {
	config := t.TempDir()
	dir := filepath.Join(config, "projects", "-work-example")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(claudeFinishedLog)
	if err != nil {
		t.Fatal(err)
	}
	const id = "7c1a0000-0000-4000-8000-000000000001"
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CLAUDE_CONFIG_DIR": config, "CODEX_HOME": t.TempDir()}

	o := overviewJSON(t, env, id)
	if o.Session.Agent != "claude-code" || len(o.Session.Logs) != 1 || o.Session.Logs[0] != path {
		t.Errorf("session = %+v, want log %s", o.Session, path)
	}
	f := findFinding(t, o, "token-usage")
	if want := "rundown evidence " + id + " token-usage"; f.EvidenceCommand != want {
		t.Errorf("evidence command = %q, want %q", f.EvidenceCommand, want)
	}
	r := run(t, env, "evidence", id, "token-usage")
	if r.code != 0 || !strings.Contains(r.stdout, path+":4") {
		t.Errorf("evidence: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

func evidenceLines(t *testing.T, env map[string]string, ref, id string) []int {
	t.Helper()
	r := run(t, env, "evidence", "--json", ref, id)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	var lines []int
	for _, item := range e.Evidence {
		if item.Log != ref || item.Record == "" || item.Detail == "" {
			t.Errorf("evidence item = %+v", item)
		}
		lines = append(lines, item.Line)
	}
	return lines
}

func TestClaudeEvidenceReturnsTimingAndUsageRecords(t *testing.T) {
	// Recorded durations on the two system:turn_duration records.
	if got, want := evidenceLines(t, nil, claudeFinishedLog, "turn-timing"), []int{9, 16}; !equalInts(got, want) {
		t.Errorf("turn-timing evidence lines = %v, want %v", got, want)
	}
	// The last record of each of the five responses.
	if got, want := evidenceLines(t, nil, claudeFinishedLog, "token-usage"), []int{4, 6, 8, 12, 15}; !equalInts(got, want) {
		t.Errorf("token-usage evidence lines = %v, want %v", got, want)
	}
	// Only turn 1 of the uneven log records a duration.
	if got, want := evidenceLines(t, nil, claudeUnevenLog, "turn-timing"), []int{5}; !equalInts(got, want) {
		t.Errorf("uneven turn-timing evidence lines = %v, want %v", got, want)
	}
}

func TestClaudeOverviewShowsPartialCostAsUnavailable(t *testing.T) {
	data, err := os.ReadFile(claudeUnevenLog)
	if err != nil {
		t.Fatal(err)
	}
	// Drop costUSD from msg_c only.
	lines := strings.Split(string(data), "\n")
	lines[6] = strings.Replace(lines[6], `"costUSD":0.004,`, "", 1)
	path := filepath.Join(t.TempDir(), "partial.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	f := findFinding(t, overviewJSON(t, nil, path), "cost-estimate")
	assertUnavailable(t, f, "source_reported_cost_usd")
	if m := findMeasurement(t, f, "source_reported_cost_usd"); m.Reason != "only 3 of 4 responses record costUSD" {
		t.Errorf("reason = %q", m.Reason)
	}
}

func TestOverviewListsLogsForSessionIDInBothAgents(t *testing.T) {
	const id = "7c1a0000-0000-4000-8000-000000000001"
	codexHome, config := t.TempDir(), t.TempDir()
	codexLog := filepath.Join(codexHome, "sessions", "rollout-2026-11-02T09-00-00-"+id+".jsonl")
	claudeLog := filepath.Join(config, "projects", "-work-example", id+".jsonl")
	for _, p := range []string{codexLog, claudeLog} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := run(t, map[string]string{"CODEX_HOME": codexHome, "CLAUDE_CONFIG_DIR": config}, "overview", "--json", id)
	if r.code != 1 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		Outcome string `json:"outcome"`
		Matches []struct {
			Log string `json:"log"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out.Outcome != "ambiguous_session" || len(out.Matches) != 2 ||
		out.Matches[0].Log != codexLog || out.Matches[1].Log != claudeLog {
		t.Errorf("outcome = %+v", out)
	}
}

func TestOverviewRejectsLogsFromNeitherAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"event","timestamp":"2026-11-02T09:00:00Z"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, nil, "overview", "--json", path)
	if r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, "not a Codex or Claude Code session log") {
		t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}

	r = run(t, nil, "overview", "--json", filepath.Join(t.TempDir(), "missing.jsonl"))
	if r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, "no session log at") {
		t.Errorf("missing: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}
