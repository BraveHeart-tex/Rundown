package cli_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// twoTurnClaudeRecords is a session whose turn p1 spawns a run with toolu_1
// and uses 30 tokens, and whose turn p2 uses 7. Only p1 records thinking.
var twoTurnClaudeRecords = []string{
	`{"type":"user","sessionId":"` + claudeLiveID + `","promptId":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"content":"Explore the repo."}}`,
	`{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_1","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"Agent","input":{}}],"usage":{"input_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":20,"output_tokens_details":{"thinking_tokens":4}}}}`,
	`{"type":"user","promptId":"p2","timestamp":"2026-11-02T09:01:00Z","message":{"content":"Summarize."}}`,
	`{"type":"assistant","timestamp":"2026-11-02T09:01:01Z","message":{"id":"msg_2","stop_reason":"end_turn","usage":{"input_tokens":5,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}}`,
}

// twoTurnCodexRecords is a session whose turn-1 spawns /root/early and whose
// turn-2 spawns /root/late. Each turn's own response uses 30 tokens.
var twoTurnCodexRecords = []string{
	`"type":"session_meta","payload":{"id":"` + codexLiveID + `","cwd":"/work/example"}`,
	`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}`,
	`"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"call_early"}`,
	`"type":"response_item","payload":{"type":"function_call_output","call_id":"call_early","output":"{\"task_name\": \"/root/early\"}"}`,
	`"type":"token_usage_record","payload":{"response_id":"resp_1","turn_id":"turn-1","usage":{"input_tokens":20,"output_tokens":10,"total_tokens":30}}`,
	`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-2"}`,
	`"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"call_late"}`,
	`"type":"response_item","payload":{"type":"function_call_output","call_id":"call_late","output":"{\"task_name\": \"/root/late\"}"}`,
	`"type":"token_usage_record","payload":{"response_id":"resp_2","turn_id":"turn-2","usage":{"input_tokens":20,"output_tokens":10,"total_tokens":30}}`,
}

// installCodexRollout writes a rollout of records into the Codex home at home.
func installCodexRollout(t *testing.T, home, id string, records ...string) {
	t.Helper()
	lines := make([]string, len(records))
	for i, r := range records {
		lines[i] = fmt.Sprintf(`{"timestamp":"2026-11-01T10:00:%02dZ","ordinal":%d,%s}`, i, i, r)
	}
	copyFile(t, writeLog(t, "rollout.jsonl", lines),
		filepath.Join(home, "sessions", "2026", "11", "01", "rollout-2026-11-01T10-00-00-"+id+".jsonl"))
}

// codexThreadMeta is the session_meta of a thread spawned as path.
func codexThreadMeta(id, path string) string {
	return fmt.Sprintf(`"type":"session_meta","payload":{"id":%q,"session_id":%q,"parent_thread_id":%q,"source":{"subagent":{"thread_spawn":{"parent_thread_id":%q,"agent_path":%q}}},"thread_source":"subagent"}`,
		id, codexLiveID, codexLiveID, codexLiveID, path)
}

// wantTurnValue checks one measurement: value with basis, or, when value is
// empty, unavailable with a reason containing every part of reasons.
func wantTurnValue(t *testing.T, where string, m turnMeasurement, value, basis string, reasons ...string) {
	t.Helper()
	if value == "" {
		value, basis = "null", "unavailable"
	}
	if string(m.Value) != value || m.Basis != basis {
		t.Errorf("%s = %s %s (%s), want %s %s", where, m.Value, m.Basis, m.Reason, value, basis)
	}
	for _, r := range reasons {
		if !strings.Contains(m.Reason, r) {
			t.Errorf("%s reason = %q, want it to contain %q", where, m.Reason, r)
		}
	}
}

// Catches a Codex thread call without usage left out of its row's total, and
// a thread that records only a running total left out of its row.
func TestCodexTurnRowsCountThreadUsage(t *testing.T) {
	home := t.TempDir()
	installCodexRollout(t, home, codexLiveID, twoTurnCodexRecords...)
	installCodexRollout(t, home, codexChildID, codexThreadMeta(codexChildID, "/root/early"),
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-early"}`,
		`"type":"token_usage_record","payload":{"response_id":"resp_bare","turn_id":"turn-early"}`)
	installCodexRollout(t, home, codexLateID, codexThreadMeta(codexLateID, "/root/late"),
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-late"}`,
		`"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":190,"output_tokens":10,"total_tokens":200}}}`)

	out := turnsJSON(t, map[string]string{"CODEX_HOME": home}, codexLiveID)
	assertTurnOrder(t, out, 2, []string{"turn-1", "turn-2"})
	for _, name := range []string{"total_tokens", "subagent_total_tokens"} {
		wantTurnValue(t, "turn-1 "+name, out.Rows[0].value(name), "", "", "subagent run "+codexChildID, "reports usage")
	}
	wantTurnValue(t, "turn-1 model_calls", out.Rows[0].value("model_calls"), "1", "derived")
	wantTurnValue(t, "turn-2 total_tokens", out.Rows[1].value("total_tokens"), "230", "derived")
	wantTurnValue(t, "turn-2 subagent_total_tokens", out.Rows[1].value("subagent_total_tokens"), "200", "recorded")
}

// Catches one turn's missing thinking count hiding every other turn's.
func TestTurnRowsReportReasoningPerRow(t *testing.T) {
	out := turnsJSON(t, nil, writeLog(t, "two-turns.jsonl", twoTurnClaudeRecords))
	wantTurnValue(t, "p1 reasoning", out.Rows[0].value("reasoning_output_tokens"), "4", "derived")
	wantTurnValue(t, "p2 reasoning", out.Rows[1].value("reasoning_output_tokens"), "", "", "output_tokens_details")
	wantTurnValue(t, "p2 total_tokens", out.Rows[1].value("total_tokens"), "7", "derived")
}

// Catches a sidechain call in the main log silently left out of every row.
func TestTurnRowsCannotPlaceInlineSidechainTokens(t *testing.T) {
	log := writeLog(t, "sidechain.jsonl", append(twoTurnClaudeRecords[:len(twoTurnClaudeRecords):len(twoTurnClaudeRecords)],
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-11-02T09:01:02Z","message":{"id":"msg_side","usage":{"input_tokens":50,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":50}}}`))
	out := turnsJSON(t, nil, log)
	assertTurnOrder(t, out, 2, []string{"p1", "p2"})
	for _, row := range out.Rows {
		wantTurnValue(t, row.ID+" total_tokens", row.value("total_tokens"), "", "", "inline sidechain")
		wantTurnValue(t, row.ID+" model_calls", row.value("model_calls"), "1", "derived")
		wantTurnValue(t, row.ID+" subagent_total_tokens", row.value("subagent_total_tokens"), "0", "derived")
	}
	assertMeasurement(t, findFinding(t, overviewJSON(t, nil, log), "token-usage"), "total_tokens", 137, "derived")
}

// Catches an unreadable run spreading to turns that did not spawn it, or
// leaving the scope that holds it with a partial total.
func TestTurnRowsConfineUnreadableRuns(t *testing.T) {
	claude := func(toolUseID string) func(*testing.T) (map[string]string, string) {
		return func(t *testing.T) (map[string]string, string) {
			log := writeLog(t, claudeLiveID+".jsonl", twoTurnClaudeRecords)
			installClaudeSubagent(t, log, "a1", writeLog(t, "unreadable.jsonl", []string{"not json"}), toolUseID)
			return nil, log
		}
	}
	codex := func(path string) func(*testing.T) (map[string]string, string) {
		return func(t *testing.T) (map[string]string, string) {
			home := t.TempDir()
			installCodexRollout(t, home, codexLiveID, twoTurnCodexRecords...)
			installCodexRollout(t, home, codexChildID, codexThreadMeta(codexChildID, path),
				`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-early"}`,
				`"type":"token_usage_record","payload":"unreadable"`)
			return map[string]string{"CODEX_HOME": home}, codexLiveID
		}
	}
	for _, tc := range []struct {
		name    string
		session func(*testing.T) (env map[string]string, ref string)
		run     string
		// placed reports that the first turn spawned the run. totals holds the
		// rows' total_tokens without it.
		placed bool
		totals [2]string
	}{
		{"claude run of p1", claude("toolu_1"), "a1", true, [2]string{"30", "7"}},
		{"claude run without a spawning call", claude("toolu_9"), "a1", false, [2]string{"30", "7"}},
		{"codex thread of turn-1", codex("/root/early"), codexChildID, true, [2]string{"30", "30"}},
		{"codex thread without a spawning call", codex("/root/other"), codexChildID, false, [2]string{"30", "30"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, ref := tc.session(t)
			out := turnsJSON(t, env, ref)
			if len(out.Rows) != 2 || out.Unassigned == nil {
				t.Fatalf("output = %+v, want two rows and unassigned", out)
			}
			for i, row := range out.Rows {
				total, subagent := tc.totals[i], "0"
				var reasons []string
				if tc.placed && i == 0 {
					total, subagent, reasons = "", "", []string{"subagent run " + tc.run}
				}
				wantTurnValue(t, row.ID+" total_tokens", row.value("total_tokens"), total, "derived", reasons...)
				wantTurnValue(t, row.ID+" subagent_total_tokens", row.value("subagent_total_tokens"), subagent, "derived", reasons...)
				wantTurnValue(t, row.ID+" model_calls", row.value("model_calls"), "1", "derived")
			}
			if tc.placed {
				wantTurnValue(t, "unassigned tokens", out.Unassigned.Tokens, "0", "derived")
			} else {
				wantTurnValue(t, "unassigned tokens", out.Unassigned.Tokens, "", "", "subagent run "+tc.run)
			}
		})
	}
}

// Catches rows of zero tokens from a log that cannot show its model calls.
func TestTurnRowsNeedAPerResponseUsageRecord(t *testing.T) {
	out := turnsJSON(t, nil, "testdata/codex/marked.jsonl")
	assertTurnOrder(t, out, 1, []string{"turn-1"})
	for _, name := range []string{"total_tokens", "input_tokens", "output_tokens", "model_calls"} {
		wantTurnValue(t, "turn-1 "+name, out.Rows[0].value(name), "", "", "records no token_usage_record")
	}
	wantTurnValue(t, "turn-1 tool_calls", out.Rows[0].value("tool_calls"), "0", "derived")
}
