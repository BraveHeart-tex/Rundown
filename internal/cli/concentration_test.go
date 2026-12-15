package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const concentrationLog = `{"type":"assistant","sessionId":"7c1a0000-0000-4000-8000-000000000001","timestamp":"2026-11-02T08:59:00Z","message":{"id":"msg_0","usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}
{"type":"user","promptId":"p1","timestamp":"2026-11-02T09:00:00Z","message":{"content":"Run checks."}}
{"type":"assistant","promptId":"p1","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_1","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"Agent","input":{}}],"usage":{"input_tokens":20,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}
{"type":"assistant","promptId":"p1","timestamp":"2026-11-02T09:00:04Z","message":{"id":"msg_2","stop_reason":"end_turn","usage":{"input_tokens":24,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}
{"type":"user","promptId":"pn1","timestamp":"2026-11-02T09:01:00Z","origin":{"kind":"task-notification"},"message":{"content":"<task-notification>Ready</task-notification>"}}
{"type":"assistant","promptId":"pn1","timestamp":"2026-11-02T09:01:01Z","message":{"id":"msg_3","stop_reason":"end_turn","usage":{"input_tokens":100,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}
{"type":"system","subtype":"stop_hook_summary","timestamp":"2026-11-02T09:01:12Z"}
`

func writeConcentrationLog(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), claudeLiveID+".jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func concentrationLeader(t *testing.T, f finding, name, want string) {
	t.Helper()
	if m := findMeasurement(t, f, name); m.Value != want || m.Basis != "recorded" {
		t.Errorf("%s = %+v, want recorded %q", name, m, want)
	}
}

func TestOverviewReportsTurnConcentration(t *testing.T) {
	log := writeConcentrationLog(t, concentrationLog)
	installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_1")
	o := overviewJSON(t, nil, log)
	f := findFinding(t, o, "turn-concentration")
	concentrationLeader(t, f, "top_token_turn_id", "p1")
	concentrationLeader(t, f, "top_activity_turn_id", "pn1")
	assertMeasurement(t, f, "top_token_turn_share", 0.5, "derived")
	assertMeasurement(t, f, "top_activity_turn_share", 0.75, "derived")
	assertMeasurement(t, f, "subagent_token_share", 0.48, "derived")
	assertMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens", 2200, "derived")
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "total_observed_activity_ms", 16000, "derived")
	concentrationLeader(t, timing, "longest_turn_id", "p1")
	for _, want := range []string{"p1 reported the most tokens (50%", "pn1 had the longest observed activity (75%", "Subagents accounted for 48%"} {
		if !strings.Contains(f.Summary, want) {
			t.Errorf("summary %q missing %q", f.Summary, want)
		}
	}
}

func TestOverviewTurnConcentrationTiesUseCoveredStartOrder(t *testing.T) {
	log := strings.NewReplacer("100,\"cache_creation", "44,\"cache_creation", "09:01:12Z", "09:01:04Z").Replace(concentrationLog)
	f := findFinding(t, overviewJSON(t, nil, writeConcentrationLog(t, log)), "turn-concentration")
	concentrationLeader(t, f, "top_token_turn_id", "p1")
	concentrationLeader(t, f, "top_activity_turn_id", "p1")
}

func TestOverviewTurnConcentrationWithoutTurns(t *testing.T) {
	preTurn, _, _ := strings.Cut(concentrationLog, "\n")
	f := findFinding(t, overviewJSON(t, nil, writeConcentrationLog(t, preTurn+"\n")), "turn-concentration")
	if len(f.Measurements) != 5 {
		t.Fatalf("measurements = %+v, want five", f.Measurements)
	}
	for _, m := range f.Measurements {
		assertUnavailable(t, f, m.Name)
		if !strings.Contains(m.Reason, "no covered turns") {
			t.Errorf("%s reason = %q", m.Name, m.Reason)
		}
	}
}

func TestOverviewTurnConcentrationCoverageGaps(t *testing.T) {
	const tokenID, tokenShare = "top_token_turn_id", "top_token_turn_share"
	const activityID, activityShare = "top_activity_turn_id", "top_activity_turn_share"
	const subagentShare = "subagent_token_share"

	records := strings.SplitAfter(concentrationLog, "\n")
	zero := strings.NewReplacer(
		"input_tokens\":1000", "input_tokens\":0",
		"input_tokens\":100", "input_tokens\":0",
		"input_tokens\":24", "input_tokens\":0",
		"input_tokens\":20", "input_tokens\":0",
		"09:00:01Z", "09:00:00Z", "09:00:04Z", "09:00:00Z",
		"09:01:01Z", "09:01:00Z", "09:01:12Z", "09:01:00Z",
	).Replace(concentrationLog)
	for _, tt := range []struct {
		name    string
		log     func(*testing.T) string
		reasons map[string]string
		values  map[string]any
	}{
		{"unassigned run", func(t *testing.T) string {
			log := writeConcentrationLog(t, concentrationLog)
			installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_9")
			return log
		},
			map[string]string{tokenID: "matches no Agent call", tokenShare: "matches no Agent call"},
			map[string]any{activityID: "pn1", activityShare: 0.75, subagentShare: 0.48}},
		{"cumulative only", func(*testing.T) string { return "testdata/codex/cumulative-only.jsonl" },
			map[string]string{tokenID: "records no token_usage_record", tokenShare: "records no token_usage_record"},
			map[string]any{activityID: "turn-1", activityShare: float64(39900) / 60400, subagentShare: float64(0)}},
		{"missing activity endpoint", func(t *testing.T) string { return writeConcentrationLog(t, strings.Join(records[:5], "")) },
			map[string]string{activityID: "missing a later eligible", activityShare: "missing a later eligible"},
			map[string]any{tokenID: "p1", tokenShare: float64(44) / 1044, subagentShare: float64(0)}},
		{"no model call", func(t *testing.T) string {
			log := strings.Join([]string{records[1], records[6]}, "")
			log = strings.Replace(log, `"promptId":"p1"`, `"sessionId":"`+claudeLiveID+`","promptId":"p1"`, 1)
			return writeConcentrationLog(t, log)
		},
			map[string]string{tokenShare: "total_tokens is zero", subagentShare: "total_tokens is zero"},
			map[string]any{tokenID: "p1", activityID: "p1", activityShare: float64(1)}},
		{"zero denominators", func(t *testing.T) string { return writeConcentrationLog(t, zero) },
			map[string]string{tokenShare: "total_tokens is zero", activityShare: "total_observed_activity_ms is zero", subagentShare: "total_tokens is zero"},
			map[string]any{tokenID: "p1", activityID: "p1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := findFinding(t, overviewJSON(t, nil, tt.log(t)), "turn-concentration")
			for name, reason := range tt.reasons {
				assertUnavailable(t, f, name)
				if got := findMeasurement(t, f, name).Reason; !strings.Contains(got, reason) {
					t.Errorf("%s reason = %q, want %q", name, got, reason)
				}
			}
			for name, value := range tt.values {
				switch want := value.(type) {
				case string:
					concentrationLeader(t, f, name, want)
				case float64:
					assertMeasurement(t, f, name, want, "derived")
				}
			}
		})
	}
}

func TestTurnConcentrationEvidenceCitesLeaders(t *testing.T) {
	records := strings.SplitAfter(concentrationLog, "\n")
	for _, tt := range []struct {
		name, records string
		mainLines     []int
		runLines      []int
	}{
		{"both leaders have responses", concentrationLog, []int{2, 5, 6, 7}, []int{3}},
		{"activity leader has no response", strings.Join(append(records[:5:5], records[6]), ""), []int{2, 5, 6}, []int{3}},
		{"same leader and response is endpoint", strings.Join(records[:4], ""), []int{2, 4}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := writeConcentrationLog(t, tt.records)
			if len(tt.runLines) > 0 {
				installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_1")
			}
			r := run(t, nil, "evidence", "--json", log, "turn-concentration")
			var e evidenceResult
			if r.code != 0 || r.stderr != "" || json.Unmarshal([]byte(r.stdout), &e) != nil {
				t.Fatalf("evidence: %+v", r)
			}
			var mainLines, runLines []int
			for _, item := range e.Evidence {
				switch {
				case item.Log == log:
					mainLines = append(mainLines, item.Line)
				case strings.HasSuffix(item.Log, "/subagents/agent-a1.jsonl"):
					runLines = append(runLines, item.Line)
				default:
					t.Errorf("unexpected evidence: %+v", item)
				}
			}
			if !equalInts(mainLines, tt.mainLines) || !equalInts(runLines, tt.runLines) {
				t.Errorf("evidence = %+v, want main lines %v and run lines %v", e.Evidence, tt.mainLines, tt.runLines)
			}
		})
	}
}

// Catches a leader named over a session total its rows do not explain, above
// or below them. The fixture's rows sum to its running total of 4500, which it
// records twice.
func TestOverviewTurnConcentrationNeedsNoRemainder(t *testing.T) {
	const runningTotal = `"output_tokens":400,"reasoning_output_tokens":50,"total_tokens":`
	for _, tt := range []struct {
		name, total string
		leader      string
		reason      string
	}{
		{"equal", "4500", "turn-1", ""},
		{"above the rows", "5000", "", "no proven turn ownership"},
		{"below the rows", "4000", "", "exceed the session total by 500"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := writeEdited(t, finishedLog, func(s string) string {
				return strings.ReplaceAll(s, runningTotal+"4500", runningTotal+tt.total)
			})
			o := overviewJSON(t, nil, log)
			if m := findMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens"); fmt.Sprint(m.Value) != tt.total {
				t.Fatalf("total_tokens = %+v, want the edited running total %s", m, tt.total)
			}
			f := findFinding(t, o, "turn-concentration")
			if tt.leader != "" {
				concentrationLeader(t, f, "top_token_turn_id", tt.leader)
				assertMeasurement(t, f, "top_token_turn_share", float64(2500)/4500, "derived")
			} else {
				for _, name := range []string{"top_token_turn_id", "top_token_turn_share"} {
					assertUnavailable(t, f, name)
					if got := findMeasurement(t, f, name).Reason; !strings.Contains(got, tt.reason) {
						t.Errorf("%s reason = %q, want %q", name, got, tt.reason)
					}
				}
			}
			concentrationLeader(t, f, "top_activity_turn_id", "turn-1")
			assertMeasurement(t, f, "subagent_token_share", 0, "derived")
		})
	}
}

// Catches an inline sidechain call, which no turn can claim, hiding the
// session-wide subagent share.
func TestOverviewTurnConcentrationWithInlineSidechain(t *testing.T) {
	log := writeLog(t, claudeLiveID+".jsonl", append(slices.Clone(twoTurnClaudeRecords),
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-11-02T09:01:02Z","message":{"id":"msg_side","usage":{"input_tokens":50,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":50}}}`))
	installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_1")
	f := findFinding(t, overviewJSON(t, nil, log), "turn-concentration")
	for _, name := range []string{"top_token_turn_id", "top_token_turn_share"} {
		assertUnavailable(t, f, name)
		if got := findMeasurement(t, f, name).Reason; !strings.Contains(got, "inline sidechain") {
			t.Errorf("%s reason = %q, want the inline sidechain", name, got)
		}
	}
	// The turns use 37 tokens, the sidechain 100 and the run 1056.
	assertMeasurement(t, f, "subagent_token_share", float64(1056)/1193, "derived")
}

// Catches a thread's tokens counted in two rows or in none, and a leader
// named while an unassigned thread could change the ranking.
func TestTurnRowsAndUnassignedSumToSessionTotal(t *testing.T) {
	for _, tt := range []struct {
		name, latePath string
		rows           [2]string
		unassigned     int64
		leader         string
	}{
		{"every thread placed", "/root/late", [2]string{"180", "50"}, 0, "turn-1"},
		{"unassigned thread", "/root/other", [2]string{"180", "30"}, 20, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			env := map[string]string{"CODEX_HOME": home}
			installCodexRollout(t, home, codexLiveID, twoTurnCodexRecords...)
			// /root/early uses 100 tokens and its nested thread 50.
			installCodexRollout(t, home, codexChildID, codexThreadMeta(codexChildID, "/root/early"),
				`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-early"}`,
				`"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"call_nested"}`,
				`"type":"response_item","payload":{"type":"function_call_output","call_id":"call_nested","output":"{\"task_name\": \"/root/early/nested\"}"}`,
				`"type":"token_usage_record","payload":{"response_id":"resp_early","turn_id":"turn-early","usage":{"input_tokens":90,"output_tokens":10,"total_tokens":100}}`)
			nestedMeta := strings.ReplaceAll(codexThreadMeta(codexNestedEarlyID, "/root/early/nested"),
				`"parent_thread_id":"`+codexLiveID, `"parent_thread_id":"`+codexChildID)
			installCodexRollout(t, home, codexNestedEarlyID, nestedMeta,
				`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-nested"}`,
				`"type":"token_usage_record","payload":{"response_id":"resp_nested","turn_id":"turn-nested","usage":{"input_tokens":40,"output_tokens":10,"total_tokens":50}}`)
			installCodexRollout(t, home, codexLateID, codexThreadMeta(codexLateID, tt.latePath),
				`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-late"}`,
				`"type":"token_usage_record","payload":{"response_id":"resp_late","turn_id":"turn-late","usage":{"input_tokens":15,"output_tokens":5,"total_tokens":20}}`)

			out := turnsJSON(t, env, codexLiveID)
			assertTurnOrder(t, out, 2, []string{"turn-1", "turn-2"})
			var sum int64
			for i, row := range out.Rows {
				total := row.value("total_tokens")
				wantTurnValue(t, row.ID+" total_tokens", total, tt.rows[i], "derived")
				var n int64
				if err := json.Unmarshal(total.Value, &n); err != nil {
					t.Fatal(err)
				}
				sum += n
			}
			// The output omits unassigned when every thread is placed.
			var unassigned int64
			if out.Unassigned != nil {
				if err := json.Unmarshal(out.Unassigned.Tokens.Value, &unassigned); err != nil {
					t.Fatal(err)
				}
			}
			if unassigned != tt.unassigned {
				t.Errorf("unassigned tokens = %d, want %d", unassigned, tt.unassigned)
			}

			o := overviewJSON(t, env, codexLiveID)
			assertMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens", float64(sum+unassigned), "derived")
			f := findFinding(t, o, "turn-concentration")
			if tt.leader != "" {
				concentrationLeader(t, f, "top_token_turn_id", tt.leader)
			} else {
				assertUnavailable(t, f, "top_token_turn_id")
				if got := findMeasurement(t, f, "top_token_turn_id").Reason; got != out.Unassigned.Reason {
					t.Errorf("top_token_turn_id reason = %q, want why the thread is unassigned, %q", got, out.Unassigned.Reason)
				}
			}
			assertMeasurement(t, f, "subagent_token_share", float64(170)/float64(sum+unassigned), "derived")
		})
	}
}
