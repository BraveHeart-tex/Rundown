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
	claudeFailuresLog = "testdata/claude/failures.jsonl"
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

func TestClaudeOverviewMakesCacheWritesUnavailableWhenAMessageOmitsThem(t *testing.T) {
	o := overviewJSON(t, nil, "testdata/claude/missing-cache-write.jsonl")
	f := findFinding(t, o, "token-usage")
	// Input and total depend on the missing field; neither is a partial sum.
	for _, name := range []string{"cache_write_input_tokens", "input_tokens", "total_tokens"} {
		assertUnavailable(t, f, name)
	}
	if r := findMeasurement(t, f, "cache_write_input_tokens").Reason; !strings.Contains(r, "cache_creation_input_tokens") {
		t.Errorf("cache_write_input_tokens reason = %q, want it to name the missing field", r)
	}
	assertMeasurement(t, f, "uncached_input_tokens", 7, "derived")
	assertMeasurement(t, f, "cached_input_tokens", 30, "derived")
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
	for _, item := range evidenceItemsByLine(t, r.stdout) {
		assertFailureFields(t, item, nil)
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
	tokens := findFinding(t, overviewJSON(t, nil, withoutUnreadableLines(t, claudeUnevenLog)), "token-usage")
	assertMeasurement(t, tokens, "output_tokens", 77, "derived")
	assertMeasurement(t, tokens, "total_tokens", 2299, "derived")
	assertMeasurement(t, tokens, "responses", 4, "derived")
	// This older log records no thinking token counts.
	assertUnavailable(t, tokens, "reasoning_output_tokens")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "failed_tool_items", 1, "derived")
}

func TestClaudeOverviewUsesTerminalResponseForTurnTiming(t *testing.T) {
	const start = `{"type":"user","sessionId":"7c1a0000-0000-4000-8000-000000000012","uuid":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"content":"Run the tests."}}`
	const firstBlock = `{"type":"assistant","requestId":"req_1","timestamp":"2026-11-02T09:00:01Z","message":{"stop_reason":"end_turn","content":[{"type":"thinking"}]}}`
	const finalBlock = `{"type":"assistant","requestId":"req_1","timestamp":"2026-11-02T09:00:02.500Z","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"Tests passed."}]}}`
	const toolUse = `{"type":"assistant","timestamp":"2026-11-02T09:00:03Z","message":{"id":"msg_2","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"Bash"}]}}`
	const interruption = `{"type":"user","timestamp":"2026-11-02T09:00:04Z","message":{"content":"[Request interrupted by user]"}}`
	const duration = `{"type":"system","subtype":"turn_duration","timestamp":"2026-11-02T09:00:05Z","durationMs":4000}`

	tests := []struct {
		name        string
		records     []string
		completed   int
		interrupted int
		unknown     int
		duration    int
		basis       string
		evidence    []int
	}{
		{name: "last response block", records: []string{firstBlock, finalBlock},
			completed: 1, duration: 2500, basis: "derived", evidence: []int{1, 3}},
		{name: "missing final stop reason", records: []string{firstBlock, strings.Replace(finalBlock, `"stop_reason":"end_turn",`, "", 1)}, unknown: 1},
		{name: "sidechain only", records: []string{strings.Replace(finalBlock, `"type":"assistant"`, `"type":"assistant","isSidechain":true`, 1)}, unknown: 1},
		{name: "missing response identity", records: []string{strings.Replace(finalBlock, `"requestId":"req_1",`, "", 1)}, unknown: 1},
		{name: "later tool use", records: []string{firstBlock, finalBlock, toolUse}, unknown: 1},
		{name: "later inline sidechain tool use", records: []string{firstBlock, finalBlock, strings.Replace(toolUse, `"type":"assistant"`, `"type":"assistant","isSidechain":true`, 1)}, unknown: 1},
		{name: "interleaved response blocks", records: []string{firstBlock, toolUse, finalBlock}, unknown: 1},
		{name: "explicit interruption", records: []string{firstBlock, finalBlock, interruption}, interrupted: 1},
		{name: "invalid duration", records: []string{firstBlock, finalBlock, strings.Replace(duration, "4000", "-1", 1)},
			completed: 1, duration: 2500, basis: "derived", evidence: []int{1, 3}},
		{name: "explicit duration", records: []string{firstBlock, finalBlock, duration},
			completed: 1, duration: 4000, basis: "recorded", evidence: []int{4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "completion.jsonl")
			content := strings.Join(append([]string{start}, tt.records...), "\n") + "\n"
			if err := os.WriteFile(log, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			o := overviewJSON(t, nil, log)
			if c := o.Coverage; c.TurnsStarted != 1 || c.TurnsCompleted != tt.completed ||
				c.TurnsInterrupted != tt.interrupted || c.TurnsWithoutOutcome != tt.unknown {
				t.Errorf("coverage = %+v", c)
			}
			f := findFinding(t, o, "turn-timing")
			assertMeasurement(t, f, "timed_turns", float64(tt.completed), "derived")
			if tt.completed == 0 {
				assertUnavailable(t, f, "total_turn_duration_ms")
				assertUnavailable(t, f, "longest_turn_duration_ms")
				return
			}

			assertMeasurement(t, f, "total_turn_duration_ms", float64(tt.duration), "derived")
			assertMeasurement(t, f, "longest_turn_duration_ms", float64(tt.duration), tt.basis)
			r := run(t, nil, "evidence", "--json", log, "turn-timing")
			var e evidenceResult
			if r.code != 0 || r.stderr != "" || json.Unmarshal([]byte(r.stdout), &e) != nil {
				t.Fatalf("evidence: %+v", r)
			}
			var lines []int
			for _, item := range e.Evidence {
				if !strings.Contains(item.Detail, "observed activity") {
					lines = append(lines, item.Line)
				}
			}
			if !equalInts(lines, tt.evidence) {
				t.Fatalf("completed timing evidence lines = %v, want %v", lines, tt.evidence)
			}
			if tt.basis == "derived" {
				if start, end := e.Evidence[0], e.Evidence[1]; start.Record != "user" ||
					end.Record != "assistant" || !strings.Contains(end.Detail, "end_turn") {
					t.Errorf("derived duration evidence = %+v", e.Evidence)
				}
			}
		})
	}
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
	// Two recorded durations followed by both turns’ activity endpoints.
	if got, want := evidenceLines(t, nil, claudeFinishedLog, "turn-timing"), []int{9, 16, 2, 9, 10, 16}; !equalInts(got, want) {
		t.Errorf("turn-timing evidence lines = %v, want %v", got, want)
	}
	// The last record of each of the five responses.
	if got, want := evidenceLines(t, nil, claudeFinishedLog, "token-usage"), []int{4, 6, 8, 12, 15}; !equalInts(got, want) {
		t.Errorf("token-usage evidence lines = %v, want %v", got, want)
	}
	// Only turn 1 records a duration. All three turns have activity endpoints.
	if got, want := evidenceLines(t, nil, claudeUnevenLog, "turn-timing"), []int{5, 1, 5, 6, 10, 11, 13}; !equalInts(got, want) {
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

func TestClaudeOverviewCountsRepeatedFailuresAndSubsequentAttempts(t *testing.T) {
	// Turn p1: Bash fails at lines 3 and 5, each followed by another Bash
	// call; Read fails once at line 9 and is next called only in turn p2.
	f := findFinding(t, overviewJSON(t, nil, claudeFailuresLog), "failed-attempts")
	assertMeasurement(t, f, "failed_calls", 3, "derived")
	assertMeasurement(t, f, "failed_calls:Bash", 2, "derived")
	assertMeasurement(t, f, "failed_calls:Read", 1, "derived")
	assertMeasurement(t, f, "repeated_failure_tools", 1, "derived")
	// The lone Read failure has no subsequent attempt.
	assertMeasurement(t, f, "subsequent_attempts", 2, "derived")
}

func TestClaudeOverviewTimesFailureToSubsequentAttempt(t *testing.T) {
	// 09:00:05 -> 09:00:07 and 09:00:10 -> 09:00:13.
	f := findFinding(t, overviewJSON(t, nil, claudeFailuresLog), "failed-attempts")
	assertMeasurement(t, f, "total_failure_to_subsequent_attempt_ms", 5000, "derived")
	assertMeasurement(t, f, "longest_failure_to_subsequent_attempt_ms", 3000, "derived")
}

func TestClaudeEvidenceReturnsFailuresWithSubsequentAttempts(t *testing.T) {
	r := run(t, nil, "evidence", "--json", claudeFailuresLog, "failed-attempts")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	type item struct {
		line   int
		record string
		detail string
	}
	want := []item{
		{3, "user", "Bash call toolu_1 failed; subsequent attempt toolu_2 at line 4 after 2s"},
		{4, "assistant", "subsequent attempt toolu_2 to Bash, 2s after the failure at line 3"},
		{5, "user", "Bash call toolu_2 failed; subsequent attempt toolu_3 at line 6 after 3s"},
		{6, "assistant", "subsequent attempt toolu_3 to Bash, 3s after the failure at line 5"},
		{9, "user", "Read call toolu_4 failed; no subsequent attempt in its turn"},
	}
	if len(e.Evidence) != len(want) {
		t.Fatalf("evidence = %+v, want %d items", e.Evidence, len(want))
	}
	for i, w := range want {
		got := e.Evidence[i]
		if got.Log != claudeFailuresLog || got.Line != w.line || got.Record != w.record || got.Detail != w.detail {
			t.Errorf("evidence[%d] = %+v, want %+v", i, got, w)
		}
	}
}

const claudeDenialsLog = "testdata/claude/denials.jsonl"

func TestClaudeOverviewSeparatesPermissionDenials(t *testing.T) {
	// msg_1 issues Edit toolu_1 and Bash toolu_2. The developer denies
	// toolu_1 (line 4); toolu_2 fails without the denial text (line 5).
	// msg_2 then issues Edit toolu_3 and Bash toolu_4.
	f := findFinding(t, overviewJSON(t, nil, claudeDenialsLog), "failed-attempts")
	assertMeasurement(t, f, "failed_calls", 2, "derived")
	assertMeasurement(t, f, "subsequent_attempts", 2, "derived")
	assertMeasurement(t, f, "permission_denials", 1, "recorded")
	// Only toolu_3 follows a denial.
	assertMeasurement(t, f, "permission_retries", 1, "derived")
}

func TestClaudeOverviewEstimatesRetryOverheadOncePerResponse(t *testing.T) {
	// msg_2 issues both subsequent attempts; its 127 tokens count once.
	f := findFinding(t, overviewJSON(t, nil, claudeDenialsLog), "failed-attempts")
	assertMeasurement(t, f, "retry_overhead_tokens", 127, "hypothesis")
}

func TestClaudeOverviewClaimsNoRetryOverheadWithoutSubsequentAttempt(t *testing.T) {
	// The one failed Bash call has no subsequent attempt.
	f := findFinding(t, overviewJSON(t, nil, claudeFinishedLog), "failed-attempts")
	assertMeasurement(t, f, "subsequent_attempts", 0, "derived")
	assertMeasurement(t, f, "retry_overhead_tokens", 0, "derived")
	assertMeasurement(t, f, "permission_denials", 0, "recorded")
}

func TestClaudeOverviewShowsRetryOverheadUnavailableWithoutUsage(t *testing.T) {
	data, err := os.ReadFile(claudeDenialsLog)
	if err != nil {
		t.Fatal(err)
	}
	// Drop usage from both records of msg_2.
	usage := `,"usage":{"input_tokens":100,"cache_creation_input_tokens":0,"cache_read_input_tokens":20,"output_tokens":7,"output_tokens_details":{"thinking_tokens":0}}`
	path := filepath.Join(t.TempDir(), "no-usage.jsonl")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), usage, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	f := findFinding(t, overviewJSON(t, nil, path), "failed-attempts")
	assertUnavailable(t, f, "retry_overhead_tokens")
	if m := findMeasurement(t, f, "retry_overhead_tokens"); m.Reason != "1 of 1 responses that issued subsequent attempts record no usage" {
		t.Errorf("reason = %q", m.Reason)
	}
}

func TestClaudeOverviewReportsResumedConversationAsOneSession(t *testing.T) {
	// Resuming appends to the existing log: p2 starts two days after p1.
	o := overviewJSON(t, nil, "testdata/claude/resumed.jsonl")
	if o.Session.ID != "7c1a0000-0000-4000-8000-000000000010" {
		t.Errorf("session = %+v", o.Session)
	}
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 2 {
		t.Errorf("coverage turns = %+v", c)
	}
	// elapsed-span covers the resume gap; turn-timing does not.
	elapsed := findMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms").Value.(float64)
	assertMeasurement(t, findFinding(t, o, "turn-timing"), "total_turn_duration_ms", 15000, "derived")
	if elapsed <= 15000 {
		t.Errorf("elapsed_ms = %v, want more than total_turn_duration_ms", elapsed)
	}
}

func TestClaudeOverviewKeepsUsageAndToolsOfInterruptedFinalTurn(t *testing.T) {
	o := overviewJSON(t, nil, "testdata/claude/interrupted.jsonl")
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 1 || c.TurnsInterrupted != 1 || c.TurnsWithoutOutcome != 0 {
		t.Errorf("coverage turns = %+v", c)
	}
	// msg_2 and msg_3 belong to the interrupted turn.
	assertMeasurement(t, findFinding(t, o, "token-usage"), "responses", 3, "derived")
	tools := findFinding(t, o, "tool-activity")
	assertMeasurement(t, tools, "tool_calls", 2, "derived")
	assertMeasurement(t, tools, "calls:Edit", 1, "derived")
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "timed_turns", 1, "derived")
	assertMeasurement(t, timing, "total_turn_duration_ms", 5000, "derived")
}

func TestClaudeOverviewSeparatesInjectedTurns(t *testing.T) {
	// finished.jsonl, then a task notification at line 19 (origin.kind
	// task-notification) whose work issues msg_7 with one Bash call and msg_8.
	log := rewriteLog(t, "testdata/claude/injected.jsonl",
		`"text":"Fixed."}],"stop_reason":"tool_use"`, `"text":"Fixed."}],"stop_reason":"end_turn"`,
		`"subtype":"turn_duration","durationMs":10000,`, `"subtype":"stop_hook_summary",`)
	o := overviewJSON(t, nil, log)
	c := o.Coverage
	if c.TurnsStarted != 2 || c.TurnsCompleted != 2 || c.TurnsInterrupted != 0 || c.TurnsWithoutOutcome != 0 {
		t.Errorf("coverage turns = %+v", c)
	}
	if c.InjectedTurns != 1 {
		t.Errorf("injected_turns = %d, want 1", c.InjectedTurns)
	}
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "total_turn_duration_ms", 35500, "derived")
	if got, want := evidenceLines(t, nil, log, "turn-timing"), []int{9, 10, 15, 2, 9, 10, 18, 19, 22}; !equalInts(got, want) {
		t.Errorf("timing evidence at injected boundary = %v, want %v", got, want)
	}
	// The injected turn's responses and calls stay in every total.
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 5, "derived")
	assertMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens", 9611, "derived")

	f := findFinding(t, o, "elapsed-span")
	assertMeasurement(t, f, "elapsed_ms", 3630000, "derived")
	want := "First to last recorded event, including gaps between turns: 1h0m30s. Injected turns extend it: pn1 (line 19)."
	if f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
}

func TestClaudeOverviewCountsInjectedTurnWithoutOrigin(t *testing.T) {
	// finished.jsonl, then an isMeta record with origin.kind peer at line 18
	// and, at line 19, a <task-notification> record with no origin.
	o := overviewJSON(t, nil, "testdata/claude/injected-no-origin.jsonl")
	if c := o.Coverage; c.TurnsStarted != 2 || c.InjectedTurns != 1 {
		t.Errorf("coverage turns = %+v", c)
	}
}

const (
	claudeSubagentsLog     = "testdata/claude/subagents/7c1a0000-0000-4000-8000-000000000010.jsonl"
	claudeSubagentsDir     = "testdata/claude/subagents/7c1a0000-0000-4000-8000-000000000010/subagents/"
	claudeUnreadableSubLog = "testdata/claude/unreadable-subagent/7c1a0000-0000-4000-8000-000000000011.jsonl"
)

func TestClaudeOverviewTotalsSubagentLogsWithTheSession(t *testing.T) {
	// Main: msg_1 1053 + msg_2 1142 + msg_3 1011. Run a1: msg_s1 535 (two records) +
	// msg_s2 521. Run a2: msg_s3 314, plus msg_2 repeated from the main log.
	o := overviewJSON(t, nil, claudeSubagentsLog)
	want := []string{claudeSubagentsLog, claudeSubagentsDir + "agent-a1.jsonl", claudeSubagentsDir + "agent-a2.jsonl"}
	if strings.Join(o.Session.Logs, "\n") != strings.Join(want, "\n") {
		t.Errorf("logs = %v, want %v", o.Session.Logs, want)
	}
	log := subagentSession(t, map[string][]string{"main": completeParent})
	f := findFinding(t, overviewJSON(t, nil, log), "token-usage")
	assertMeasurement(t, f, "input_tokens", 4416, "derived")
	assertMeasurement(t, f, "uncached_input_tokens", 16, "derived")
	assertMeasurement(t, f, "cache_write_input_tokens", 1900, "derived")
	assertMeasurement(t, f, "output_tokens", 160, "derived")
	assertMeasurement(t, f, "reasoning_output_tokens", 15, "derived")
	assertMeasurement(t, f, "total_tokens", 4576, "derived")
	// msg_2 appears in the main log and run a2 and counts once.
	assertMeasurement(t, f, "responses", 6, "derived")
	assertMeasurement(t, f, "model_calls", 6, "derived")
	assertMeasurement(t, f, "per_response_total_tokens", 4576, "derived")
	assertMeasurement(t, f, "subagent_runs", 2, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 1370, "derived")
	assertMeasurement(t, f, "main_thread_total_tokens", 3206, "derived")
}

func TestClaudeEvidenceCitesEachSubagentRunsSpawningCall(t *testing.T) {
	// agent-a1.meta.json names toolu_1, the Agent call of turn p1; run a2
	// has no meta file. Its tokens still count toward the session's totals.
	e := evidenceJSON(t, "--limit", "0", claudeSubagentsLog, "token-usage")
	var a1, a2 int
	for _, item := range e.Evidence {
		switch {
		case strings.HasPrefix(item.Detail, "subagent run a1,"):
			a1++
			if !strings.Contains(item.Detail, "spawned by Agent call toolu_1 in turn p1") {
				t.Errorf("run a1 detail = %q, want it to cite toolu_1 and turn p1", item.Detail)
			}
		case strings.HasPrefix(item.Detail, "subagent run a2,"):
			a2++
			if !strings.Contains(item.Detail, "spawning call unknown") || !strings.Contains(item.Detail, "agent-a2.meta.json") {
				t.Errorf("run a2 detail = %q, want it to say its spawning call is unknown", item.Detail)
			}
		}
	}
	if a1 != 2 || a2 != 1 {
		t.Errorf("run a1 items = %d, run a2 items = %d, want 2 and 1", a1, a2)
	}
	f := findFinding(t, overviewJSON(t, nil, claudeSubagentsLog), "token-usage")
	assertMeasurement(t, f, "subagent_total_tokens", 1370, "derived")
}

func TestClaudeOverviewReportsNoSubagentRunsWithoutSubagentLogs(t *testing.T) {
	o := overviewJSON(t, nil, claudeLiveLog)
	f := findFinding(t, o, "token-usage")
	total := findMeasurement(t, f, "total_tokens")
	assertMeasurement(t, f, "subagent_runs", 0, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 0, "derived")
	assertMeasurement(t, f, "main_thread_total_tokens", total.Value.(float64), "derived")
	activity := findFinding(t, o, "tool-activity")
	assertMeasurement(t, activity, "subagent_tool_calls", 0, "derived")
	assertMeasurement(t, activity, "tool_calls", 5, "derived")
	assertMeasurement(t, activity, "calls:Bash", 3, "derived")
	assertMeasurement(t, activity, "failed_tool_items", 1, "derived")
}

func TestClaudeOverviewShowsTokensUnavailableWhenASubagentLogCannotBeRead(t *testing.T) {
	o := overviewJSON(t, nil, claudeUnreadableSubLog)
	f := findFinding(t, o, "token-usage")
	for _, name := range []string{"input_tokens", "uncached_input_tokens", "cache_write_input_tokens", "total_tokens", "responses", "model_calls", "subagent_runs", "subagent_total_tokens"} {
		assertUnavailable(t, f, name)
	}
	for _, name := range []string{"total_tokens", "uncached_input_tokens", "cache_write_input_tokens"} {
		if r := findMeasurement(t, f, name).Reason; !strings.Contains(r, "agent-b1.jsonl") {
			t.Errorf("%s reason = %q, want it to name agent-b1.jsonl", name, r)
		}
	}
	if len(o.Session.Logs) != 1 {
		t.Errorf("logs = %v, want only the main log", o.Session.Logs)
	}
}

const claudeActivityLog = "testdata/claude/activity.jsonl"

func TestClaudeOverviewMeasuresObservedActivityAcrossTurnBoundaries(t *testing.T) {
	o := overviewJSON(t, nil, claudeActivityLog)
	if c := o.Coverage; c.TurnsWithoutOutcome != 1 || c.TurnsInterrupted != 1 || c.InjectedTurns != 1 {
		t.Errorf("coverage = %+v", c)
	}
	f := findFinding(t, o, "turn-timing")
	assertMeasurement(t, f, "timed_turns", 1, "derived")
	assertMeasurement(t, f, "total_turn_duration_ms", 3000, "derived")
	assertMeasurement(t, f, "observed_activity_turns", 2, "derived")
	assertMeasurement(t, f, "total_observed_activity_ms", 16000, "derived")
	assertMeasurement(t, f, "longest_observed_activity_ms", 10000, "derived")
	assertMeasurement(t, f, "injected_observed_activity_ms", 10000, "derived")
	if m := findMeasurement(t, f, "longest_observed_activity_turn_id"); m.Value != "pn1" || m.Basis != "recorded" {
		t.Errorf("longest activity turn id = %+v", m)
	}

	r := run(t, nil, "evidence", "--json", claudeActivityLog, "turn-timing")
	var e evidenceResult
	if r.code != 0 || r.stderr != "" || json.Unmarshal([]byte(r.stdout), &e) != nil {
		t.Fatalf("evidence: %+v", r)
	}
	var activityLines []int
	for _, item := range e.Evidence {
		if strings.Contains(item.Detail, "observed activity") {
			activityLines = append(activityLines, item.Line)
			if item.Line == 2 && !strings.Contains(item.Detail, "2s") {
				t.Errorf("turn without outcome evidence = %+v", item)
			}
		}
	}
	if want := []int{1, 2, 4, 6, 7, 8}; !equalInts(activityLines, want) {
		t.Errorf("activity evidence lines = %v, want %v", activityLines, want)
	}
}

func TestClaudeOverviewWithholdsIncompleteObservedActivity(t *testing.T) {
	const start = `{"type":"user","sessionId":"7c1a0000-0000-4000-8000-000000000014","promptId":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"content":"Look into this."}}`
	const event = `{"type":"system","timestamp":"2026-11-02T09:00:02Z"}`
	const next = `{"type":"user","promptId":"p2","timestamp":"2026-11-02T09:01:00Z","message":{"content":"Continue."}}`
	const injected = `{"type":"user","promptId":"pn1","timestamp":"2026-11-02T09:01:00Z","origin":{"kind":"task-notification"},"message":{"content":"Ready"}}`
	for _, tt := range []struct {
		name     string
		records  []string
		measured float64
		injected bool
		reason   string
	}{
		{"start only", []string{start}, 0, false, "missing a later eligible"},
		{"no partial totals", []string{start, event, next}, 1, false, "missing a later eligible"},
		{"missing injected endpoint", []string{start, event, injected}, 1, true, "missing a later eligible"},
		{"last record in log order is earlier than start", []string{start, event, strings.Replace(event, "09:00:02", "08:59:59", 1)}, 0, false, "before its start"},
		{"duration marker without a start", []string{`{"type":"system","subtype":"turn_duration","sessionId":"7c1a0000-0000-4000-8000-000000000014","timestamp":"2026-11-02T09:00:02Z","durationMs":2000}`}, 0, false, "missing a timestamped start"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "sparse-activity.jsonl")
			if err := os.WriteFile(log, []byte(strings.Join(tt.records, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			f := findFinding(t, overviewJSON(t, nil, log), "turn-timing")
			assertMeasurement(t, f, "observed_activity_turns", tt.measured, "derived")
			for _, name := range []string{"total_observed_activity_ms", "longest_observed_activity_ms", "longest_observed_activity_turn_id"} {
				assertUnavailable(t, f, name)
				if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, tt.reason) {
					t.Errorf("%s reason = %q, want %q", name, m.Reason, tt.reason)
				}
			}
			if tt.injected {
				assertUnavailable(t, f, "injected_observed_activity_ms")
			} else {
				assertMeasurement(t, f, "injected_observed_activity_ms", 0, "derived")
			}
		})
	}
}

func TestClaudeOverviewTextNamesObservedActivity(t *testing.T) {
	r := run(t, nil, "overview", claudeActivityLog)
	if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "Total observed activity was 16s.") {
		t.Errorf("overview: %+v", r)
	}
}
