package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	codexLiveID  = "01a20000-0000-7000-8000-000000000001"
	claudeLiveID = "7c1a0000-0000-4000-8000-000000000001"
	// codexLiveLog repeats finished.jsonl, then opens turn-3 at line 25 with
	// one response and one exec call.
	codexLiveLog = "testdata/codex/live.jsonl"
	// claudeLiveLog holds p1, completed, and p2, without turn_duration, then
	// opens p3 at line 16 with msg_6 issuing one Bash call.
	claudeLiveLog = "testdata/claude/live.jsonl"
)

// installCodexLive copies log into a Codex home as the live session's
// rollout and returns the environment of a Codex request from it.
func installCodexLive(t *testing.T, log string) (env map[string]string, path string) {
	t.Helper()
	home := t.TempDir()
	path = filepath.Join(home, "sessions", "2026", "11", "01", "rollout-2026-11-01T10-00-00-"+codexLiveID+".jsonl")
	copyFile(t, log, path)
	return map[string]string{"CODEX_HOME": home, "CODEX_THREAD_ID": codexLiveID}, path
}

// installClaudeLive copies log into a Claude Code config directory as the
// live session's log and returns the environment of a request from it.
func installClaudeLive(t *testing.T, log string) (env map[string]string, path string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, "projects", "-work-example", claudeLiveID+".jsonl")
	copyFile(t, log, path)
	return map[string]string{"CLAUDE_CONFIG_DIR": dir, "CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": claudeLiveID}, path
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type cutoff struct {
	TurnID string `json:"turn_id"`
	At     string `json:"at"`
	Log    string `json:"log"`
	Line   int    `json:"line"`
}

func currentCutoff(t *testing.T, env map[string]string) cutoff {
	t.Helper()
	r := run(t, env, "overview", "--json", "current")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	var out struct {
		Coverage struct {
			Cutoff *cutoff `json:"cutoff"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.Coverage.Cutoff == nil {
		t.Fatalf("no coverage.cutoff in %s", r.stdout)
	}
	return *out.Coverage.Cutoff
}

func TestCodexOverviewCurrentCoversTurnsBeforeTheRequestTurn(t *testing.T) {
	env, log := installCodexLive(t, codexLiveLog)

	o := overviewJSON(t, env, "current")
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 2 || c.TurnsWithoutOutcome != 0 || c.LastEventAt != "2026-11-01T10:05:20.5Z" {
		t.Errorf("coverage = %+v", c)
	}
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "observed_activity_turns", 2, "derived")
	assertMeasurement(t, timing, "total_observed_activity_ms", 60400, "derived")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 3, "derived")
	usage := findFinding(t, o, "token-usage")
	assertMeasurement(t, usage, "responses", 3, "derived")
	assertMeasurement(t, usage, "total_tokens", 4500, "recorded")
	if got := o.Findings[0].EvidenceCommand; got != "rundown evidence current "+o.Findings[0].ID {
		t.Errorf("evidence_command = %q", got)
	}
	want := cutoff{TurnID: "turn-3", At: "2026-11-01T10:10:00Z", Log: log, Line: 25}
	if got := currentCutoff(t, env); got != want {
		t.Errorf("cutoff = %+v, want %+v", got, want)
	}
	text := "  cutoff: before turn turn-3 at 2026-11-01T10:10:00Z (" + log + ":25)\n"
	if r := run(t, env, "overview", "current"); r.code != 0 || !strings.Contains(r.stdout, text) {
		t.Errorf("text: exit %d, stdout %q, want line %q", r.code, r.stdout, text)
	}
}

func TestClaudeOverviewCurrentCoversTurnsBeforeTheRequestPrompt(t *testing.T) {
	live := rewriteLog(t, claudeLiveLog, `"text":"Fixed."}],"stop_reason":"tool_use"`,
		`"text":"Fixed."}],"stop_reason":"end_turn"`)
	env, log := installClaudeLive(t, live)

	o := overviewJSON(t, env, "current")
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 2 || c.TurnsWithoutOutcome != 0 {
		t.Errorf("coverage = %+v", c)
	}
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "timed_turns", 2, "derived")
	assertMeasurement(t, timing, "total_turn_duration_ms", 35500, "derived")
	assertMeasurement(t, timing, "longest_turn_duration_ms", 25500, "recorded")
	if got, want := currentEvidenceLines(t, env, log, "turn-timing"), []int{9, 10, 15, 2, 9, 10, 15}; !equalInts(got, want) {
		t.Errorf("current timing evidence = %v, want %v", got, want)
	}
	tools := findFinding(t, o, "tool-activity")
	assertMeasurement(t, tools, "tool_calls", 4, "derived")
	assertMeasurement(t, tools, "calls:Bash", 2, "derived")
	usage := findFinding(t, o, "token-usage")
	assertMeasurement(t, usage, "responses", 5, "derived")
	// msg_1 through msg_5: 1053 + 1242 + 1332 + 1431 + 1421.
	assertMeasurement(t, usage, "total_tokens", 6479, "derived")
	want := cutoff{TurnID: "p3", At: "2026-11-02T09:05:00Z", Log: log, Line: 16}
	if got := currentCutoff(t, env); got != want {
		t.Errorf("cutoff = %+v, want %+v", got, want)
	}
}

func TestEvidenceCurrentReturnsOnlyRecordsBeforeTheCutoff(t *testing.T) {
	env, log := installClaudeLive(t, claudeLiveLog)

	for _, id := range []string{"elapsed-span", "token-usage", "tool-activity"} {
		lines := currentEvidenceLines(t, env, log, id)
		if len(lines) == 0 {
			t.Errorf("%s: no evidence", id)
		}
		for _, l := range lines {
			if l >= 16 {
				t.Errorf("%s: evidence line %d is at or after the cutoff", id, l)
			}
		}
	}
	if got, want := currentEvidenceLines(t, env, log, "turn-timing"), []int{9, 2, 9, 10, 15}; !equalInts(got, want) {
		t.Errorf("current timing evidence = %v, want %v", got, want)
	}
}

func assertCutoffUnavailable(t *testing.T, env map[string]string) {
	t.Helper()
	r := run(t, env, "overview", "--json", "current")
	if r.code != 1 || r.stderr == "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out["outcome"] != "cutoff_unavailable" || out["session"] != "current" || out["reason"] == "" || out["schema_version"] != 1.0 || len(out) != 4 {
		t.Errorf("outcome = %v", out)
	}
}

func TestOverviewCurrentIsUnavailableWithoutRequestingAgent(t *testing.T) {
	env, _ := installCodexLive(t, codexLiveLog)
	delete(env, "CODEX_THREAD_ID")
	assertCutoffUnavailable(t, env)
}

func TestOverviewCurrentIsUnavailableWhenLastTurnHasAnOutcome(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	assertCutoffUnavailable(t, env)
}

func TestClaudeOverviewCurrentIsUnavailableWhenRequestHasACompletionResponse(t *testing.T) {
	live := rewriteLog(t, claudeLiveLog, `"timestamp":"2026-11-02T09:05:03.000Z"}`,
		`"timestamp":"2026-11-02T09:05:03.000Z"}
{"type":"assistant","timestamp":"2026-11-02T09:05:04Z","message":{"id":"msg_7","stop_reason":"end_turn","content":[{"type":"text","text":"The conversation is complete."}]}}`)
	env, _ := installClaudeLive(t, live)
	assertCutoffUnavailable(t, env)
}

func TestClaudeOverviewCurrentIsUnavailableWhenAPromptIsQueuedAfterTheRequest(t *testing.T) {
	queued := rewriteLog(t, claudeLiveLog, `{"parentUuid":"u3"`,
		`{"type":"queue-operation","operation":"enqueue","sessionId":"`+claudeLiveID+`","timestamp":"2026-11-02T09:05:01.000Z"}
{"parentUuid":"u3"`)
	env, _ := installClaudeLive(t, queued)
	assertCutoffUnavailable(t, env)
}

// currentEvidenceLines returns the lines of a finding's evidence for the
// current conversation, all of which must be in log.
func currentEvidenceLines(t *testing.T, env map[string]string, log, id string) []int {
	t.Helper()
	r := run(t, env, "evidence", "--json", "current", id)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	var lines []int
	for _, item := range e.Evidence {
		if item.Log != log {
			t.Errorf("evidence item = %+v, want log %s", item, log)
		}
		lines = append(lines, item.Line)
	}
	return lines
}

func TestCurrentClaudeIgnoresNotificationAfterRequestPrompt(t *testing.T) {
	// live.jsonl, then a queued and delivered task notification after p3.
	env, path := installClaudeLive(t, "testdata/claude/live-injected.jsonl")
	want := cutoff{TurnID: "p3", At: "2026-11-02T09:05:00Z", Log: path, Line: 16}
	if got := currentCutoff(t, env); got != want {
		t.Errorf("cutoff = %+v, want %+v", got, want)
	}
}

// installClaudeSubagent copies the subagent log from into the subagents
// directory of the live log at log as agent-<id>.jsonl, with a meta file
// naming toolUseID.
func installClaudeSubagent(t *testing.T, log, id, from, toolUseID string) {
	t.Helper()
	dir := filepath.Join(strings.TrimSuffix(log, ".jsonl"), "subagents")
	copyFile(t, from, filepath.Join(dir, "agent-"+id+".jsonl"))
	meta := `{"agentType":"Explore","toolUseId":"` + toolUseID + `"}`
	if err := os.WriteFile(filepath.Join(dir, "agent-"+id+".meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeOverviewCurrentLeavesOutSubagentRunsSpawnedAfterTheCutoff(t *testing.T) {
	// toolu_1 (line 4, turn p1) and toolu_5 (line 17, after the request
	// prompt at line 16) become Agent calls. Run a1 (msg_s1 535 + msg_s2
	// 521) is spawned by toolu_1, run a2 by toolu_5.
	agents := rewriteLog(t, claudeLiveLog,
		`"id":"toolu_1","name":"Bash"`, `"id":"toolu_1","name":"Agent"`,
		`"id":"toolu_5","name":"Bash"`, `"id":"toolu_5","name":"Agent"`)
	env, log := installClaudeLive(t, agents)
	installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_1")
	installClaudeSubagent(t, log, "a2", claudeSubagentsDir+"agent-a2.jsonl", "toolu_5")

	o := overviewJSON(t, env, "current")
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "subagent_runs", 1, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 1056, "derived")
	if m := findMeasurement(t, f, "total_tokens"); m.Basis != "derived" {
		t.Errorf("total_tokens = %+v, want derived", m)
	}
	activity := findFinding(t, o, "tool-activity")
	assertMeasurement(t, activity, "subagent_tool_calls", 4, "derived")
	assertMeasurement(t, activity, "tool_calls", 8, "derived")
	assertMeasurement(t, activity, "calls:Bash", 3, "derived")
	assertMeasurement(t, activity, "failed_tool_items", 4, "derived")
	assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 4, "derived")
}

func TestClaudeOverviewCurrentShowsTokensUnavailableForAnUnlinkedSubagentRun(t *testing.T) {
	// The meta's toolUseId matches no Agent call, so run a1 cannot be
	// placed against the cutoff.
	env, log := installClaudeLive(t, claudeLiveLog)
	installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_9")

	f := findFinding(t, overviewJSON(t, env, "current"), "token-usage")
	for _, name := range []string{"total_tokens", "responses", "subagent_runs"} {
		assertUnavailable(t, f, name)
	}
	if r := findMeasurement(t, f, "total_tokens").Reason; !strings.Contains(r, "subagent run a1") {
		t.Errorf("total_tokens reason = %q, want it to name run a1", r)
	}
	assertMeasurement(t, f, "main_thread_total_tokens", 6479, "derived")
}
