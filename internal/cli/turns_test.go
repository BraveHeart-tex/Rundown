package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type turnMeasurement struct {
	Name   string          `json:"name"`
	Value  json.RawMessage `json:"value"`
	Unit   string          `json:"unit"`
	Basis  string          `json:"basis"`
	Reason string          `json:"reason"`
}

type turnOutput struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Outcome string `json:"outcome"`
	Start   *struct {
		Line int `json:"line"`
	} `json:"start"`
	Measurements []turnMeasurement `json:"measurements"`
}

func (row turnOutput) value(name string) turnMeasurement {
	for _, m := range row.Measurements {
		if m.Name == name {
			return m
		}
	}
	return turnMeasurement{}
}

type turnsOutput struct {
	Rows       []turnOutput `json:"rows"`
	Total      int          `json:"total"`
	Truncated  *bool        `json:"truncated"`
	Cutoff     *cutoff      `json:"cutoff"`
	Reason     string       `json:"reason"`
	Unassigned *struct {
		Runs   turnMeasurement `json:"runs"`
		Tokens turnMeasurement `json:"tokens"`
		Reason string          `json:"reason"`
	} `json:"unassigned"`
}

func turnsJSON(t *testing.T, env map[string]string, args ...string) turnsOutput {
	t.Helper()
	r := run(t, env, append([]string{"turns", "--json"}, args...)...)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out turnsOutput
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v", err)
	}
	return out
}

func assertTurnOrder(t *testing.T, out turnsOutput, total int, want []string) {
	t.Helper()
	ids := make([]string, len(out.Rows))
	for i, row := range out.Rows {
		ids[i] = row.ID
	}
	if !slices.Equal(ids, want) || out.Total != total || out.Truncated == nil || *out.Truncated != (len(want) < total) {
		t.Fatalf("rows %v, total %d, truncated %v; want %v of %d", ids, out.Total, out.Truncated, want, total)
	}
}

func TestTurnsOrdersAndLimitsRows(t *testing.T) {
	// The heaviest row is after the default boundary, p2 and p3 tie, and p1
	// lacks token usage. p5 has a timestamp before its start.
	var log strings.Builder
	var order []string
	for i := 1; i <= 22; i++ {
		id := fmt.Sprintf("p%d", i)
		order = append(order, id)
		at := time.Date(2026, 11, 2, 9, i, 0, 0, time.UTC)
		fmt.Fprintf(&log, `{"type":"user","uuid":"u%d","timestamp":%q,"sessionId":%q,"promptId":%q,"message":{"role":"user","content":"Run checks."}}`+"\n", i, at.Format(time.RFC3339), claudeLiveID, id)
		activity, tokens := 1, 0
		switch i {
		case 1:
			activity = 5
		case 2, 3:
			activity, tokens = 30, 20
		case 4:
			activity = 45
		case 5:
			activity = -1
		case 22:
			tokens = 30
		}
		usage := ""
		if i != 1 {
			usage = fmt.Sprintf(`,"usage":{"input_tokens":%d,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}`, tokens)
		}
		fmt.Fprintf(&log, `{"type":"assistant","uuid":"a%d","parentUuid":"u%d","timestamp":%q,"sessionId":%q,"promptId":%q,"message":{"id":"msg_%d","role":"assistant","content":[{"type":"text","text":"Done."}],"stop_reason":"end_turn"%s}}`+"\n",
			i, i, at.Add(time.Duration(activity)*time.Second).Format(time.RFC3339), claudeLiveID, id, i, usage)
	}
	path := filepath.Join(t.TempDir(), "turns.jsonl")
	if err := os.WriteFile(path, []byte(log.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	out := turnsJSON(t, nil, path)
	assertTurnOrder(t, out, 22, order[:20])
	assertTurnOrder(t, turnsJSON(t, nil, "--sort", "order", "--limit", "0", path), 22, order)
	row := out.Rows[1]
	if row.Kind != "developer" || row.Outcome != "completed" || row.Start == nil || row.Start.Line != 3 {
		t.Errorf("second row identity = %+v", row)
	}
	if m := row.value("total_tokens"); string(m.Value) != "20" || m.Basis != "derived" || m.Unit != "tokens" {
		t.Errorf("second row total_tokens = %+v", m)
	}
	if out.Unassigned != nil {
		t.Errorf("unassigned = %+v for a session with no runs", out.Unassigned)
	}

	assertTurnOrder(t, turnsJSON(t, nil, "--sort", "tokens", "--limit", "1", path), 22, []string{"p22"})
	tokenOrder := append([]string{"p22", "p2", "p3"}, order[3:21]...)
	tokenOrder = append(tokenOrder, "p1")
	assertTurnOrder(t, turnsJSON(t, nil, "--sort", "tokens", "--limit", "0", path), 22, tokenOrder)

	activityOrder := append([]string{"p4", "p2", "p3", "p1"}, order[5:]...)
	activityOrder = append(activityOrder, "p5")
	out = turnsJSON(t, nil, "--sort", "activity", "--limit", "0", path)
	assertTurnOrder(t, out, 22, activityOrder)
	if m := out.Rows[21].value("observed_activity_ms"); string(m.Value) != "null" || m.Basis != "unavailable" || m.Reason == "" {
		t.Errorf("last row observed_activity_ms = %+v", m)
	}
}

func TestTurnsJSONShowsUnavailableAndUnassignedUsage(t *testing.T) {
	out := turnsJSON(t, nil, "testdata/codex/cumulative-only.jsonl")
	assertTurnOrder(t, out, 2, []string{"turn-1", "turn-2"})
	for _, row := range out.Rows {
		for _, name := range []string{"total_tokens", "input_tokens", "model_calls"} {
			if m := row.value(name); string(m.Value) != "null" || m.Basis != "unavailable" || !strings.Contains(m.Reason, "cumulative token usage") {
				t.Errorf("%s %s = %+v", row.ID, name, m)
			}
		}
	}
	if m := out.Rows[0].value("tool_calls"); string(m.Value) != "2" {
		t.Errorf("first row tool_calls = %+v", m)
	}

	out = turnsJSON(t, nil, "--sort", "tokens", "--limit", "1", unlinkedClaudeTurnLog(t))
	assertTurnOrder(t, out, 3, []string{"p1"})
	u := out.Unassigned
	if u == nil || string(u.Runs.Value) != "1" || string(u.Tokens.Value) != "1056" || !strings.Contains(u.Reason, "matches no Agent call") {
		t.Fatalf("unassigned = %+v", u)
	}
	if m := out.Rows[0].value("subagent_runs"); string(m.Value) != "0" {
		t.Errorf("first row subagent_runs = %+v, want zero", m)
	}

	out = turnsJSON(t, nil, "testdata/codex/marker-unmatched.jsonl")
	assertTurnOrder(t, out, 0, nil)
	if out.Rows == nil || !strings.Contains(out.Reason, "subagent_history_start_ordinal 99") {
		t.Errorf("unavailable turn report = %+v, want an empty array and coverage reason", out)
	}
}

func unlinkedClaudeTurnLog(t *testing.T) string {
	t.Helper()
	_, log := installClaudeLive(t, claudeLiveLog)
	installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_9")
	return log
}

func TestTurnsTextShowsRowsAndCoverageReasons(t *testing.T) {
	r := run(t, nil, "turns", "--limit", "1", unlinkedClaudeTurnLog(t))
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	for _, want := range []string{
		"Showing 1 of 3 rows", "p1 (developer, completed)", "observed_activity_ms:",
		"Unassigned run usage",
		"matches no Agent call", "subagent_total_tokens: 1056 tokens (derived)",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text misses %q in:\n%s", want, r.stdout)
		}
	}
	r = run(t, nil, "turns", "testdata/codex/cumulative-only.jsonl")
	if r.code != 0 || r.stderr != "" ||
		!strings.Contains(r.stdout, "total_tokens: unavailable (the main log records only cumulative token usage)") {
		t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

func TestTurnsRejectsInvalidSortAndLimit(t *testing.T) {
	for _, args := range [][]string{
		{"--sort", "duration"}, {"--limit", "-1"}, {"--limit", "many"},
	} {
		r := run(t, nil, append([]string{"turns", "--json", finishedLog}, args...)...)
		if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, args[0]) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, r.code, r.stdout, r.stderr)
		}
	}
}

func TestTurnsCurrentStopsBeforeTheRequest(t *testing.T) {
	env, log := installCodexLive(t, codexLiveLog)
	out := turnsJSON(t, env, "current")
	assertTurnOrder(t, out, 2, []string{"turn-1", "turn-2"})
	if c := out.Cutoff; c == nil || c.TurnID != "turn-3" || c.Line != 25 || c.Log != log {
		t.Errorf("cutoff = %+v", c)
	}
}

func TestTurnsReportsAmbiguousSession(t *testing.T) {
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	writeCodexLog(t, codexHome, "abc00001", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:30:00Z")
	writeClaudeLog(t, claudeDir, "-work-a", "abc00002", "/work/a", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	r := run(t, lastEnv(codexHome, claudeDir, nil), "turns", "--json", "abc")
	if r.code != 1 || r.stderr == "" {
		t.Errorf("exit %d, stderr %q", r.code, r.stderr)
	}
	out := ambiguousJSON(t, r)
	if out.Outcome != "ambiguous_session" || out.Session != "abc" || out.Total != 2 || out.Truncated || len(out.Matches) != 2 {
		t.Errorf("outcome = %+v", out)
	}
}

// Catches a turn row whose subagent total silently drops a run response
// without usage, so the row's tokens look complete when they are not.
func TestTurnsTokensNeedSubagentRunUsage(t *testing.T) {
	// The main log's msg_3 records no usage, which would make p1's total unavailable.
	mainUsage := []string{`"input":{}}]}}`,
		`"input":{}}],"usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}`}
	noUsage := func(run string) string {
		return `{"parentUuid":null,"isSidechain":true,"sessionId":"7c1a0000-0000-4000-8000-000000000010","type":"assistant","message":{"id":"msg_` + run + `_nousage","type":"message","role":"assistant","model":"claude-sanitized","content":[{"type":"text","text":"sanitized"}],"stop_reason":"end_turn"},"uuid":"` + run + `nu","timestamp":"2026-11-03T09:00:20.000Z","agentId":"` + run + `"}`
	}
	appendTo := func(run, last string) []string { return []string{last, last + "\n" + noUsage(run)} }
	a1Last := `"uuid":"s4","timestamp":"2026-11-03T09:00:07.000Z","agentId":"a1"}`
	a2Last := `"content":"sanitized Read error"}]}}`

	t.Run("run on the row", func(t *testing.T) {
		log := subagentSession(t, map[string][]string{"main": mainUsage, "a1": appendTo("a1", a1Last)})
		row := turnsJSON(t, nil, log).Rows[0]
		for _, name := range []string{"total_tokens", "subagent_total_tokens"} {
			if m := row.value(name); string(m.Value) != "null" || m.Reason != "subagent run a1 has at least one model response with no recorded token usage" {
				t.Errorf("%s = %s, reason %q", name, m.Value, m.Reason)
			}
		}
	})
	t.Run("run off the row", func(t *testing.T) {
		log := subagentSession(t, map[string][]string{"main": mainUsage, "a2": appendTo("a2", a2Last)})
		out := turnsJSON(t, nil, log)
		for _, name := range []string{"total_tokens", "subagent_total_tokens"} {
			if m := out.Rows[0].value(name); string(m.Value) == "null" || m.Reason != "" {
				t.Errorf("p1 %s = %s, reason %q; want available", name, m.Value, m.Reason)
			}
		}
		if m := out.Unassigned.Tokens; m.Reason != "subagent run a2 has at least one model response with no recorded token usage" {
			t.Errorf("unassigned tokens = %s, reason %q", m.Value, m.Reason)
		}
	})
}
