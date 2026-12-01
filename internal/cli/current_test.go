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
	env, log := installClaudeLive(t, claudeLiveLog)

	o := overviewJSON(t, env, "current")
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 1 || c.TurnsWithoutOutcome != 1 {
		t.Errorf("coverage = %+v", c)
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
}

func assertCutoffUnavailable(t *testing.T, env map[string]string) {
	t.Helper()
	r := run(t, env, "overview", "--json", "current")
	if r.code != 1 || r.stderr == "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out["outcome"] != "cutoff_unavailable" || out["session"] != "current" || out["reason"] == "" || len(out) != 3 {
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

func TestClaudeOverviewCurrentShowsTokensUnavailableWithSubagentLogs(t *testing.T) {
	// Subagent logs are not yet scoped to the request turn, so a sum over
	// the main log alone would understate the conversation's usage.
	env, log := installClaudeLive(t, claudeLiveLog)
	copyFile(t, claudeSubagentsDir+"agent-a1.jsonl",
		filepath.Join(strings.TrimSuffix(log, ".jsonl"), "subagents", "agent-a1.jsonl"))

	f := findFinding(t, overviewJSON(t, env, "current"), "token-usage")
	for _, name := range []string{"total_tokens", "responses", "subagent_runs", "main_thread_total_tokens"} {
		assertUnavailable(t, f, name)
	}
}
