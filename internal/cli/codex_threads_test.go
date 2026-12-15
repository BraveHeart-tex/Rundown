package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	codexChildID  = "01a20000-0000-7000-8000-000000000030"
	codexReviewID = "01a20000-0000-7000-8000-000000000032"
)

func installCodexThread(t *testing.T, env map[string]string, id, fixture string) string {
	t.Helper()
	path := filepath.Join(env["CODEX_HOME"], "sessions", "2026", "11", "03", "rollout-2026-11-03T10-00-00-"+id+".jsonl")
	copyFile(t, "testdata/codex/"+fixture+".jsonl", path)
	return path
}

func TestCodexOverviewTotalsThreadUsageAndListsItsLog(t *testing.T) {
	env, root := installCodexLive(t, finishedLog)
	rootOnly := overviewJSON(t, env, codexLiveID)
	assertMeasurement(t, findFinding(t, rootOnly, "tool-activity"), "subagent_tool_calls", 0, "derived")
	thread := installCodexThread(t, env, codexChildID, "subagent")
	review := installCodexThread(t, env, codexReviewID, "nested-review")
	for _, ref := range []string{codexLiveID, root} {
		t.Run(ref, func(t *testing.T) {
			o := overviewJSON(t, env, ref)
			if want := []string{root, thread, review}; !slices.Equal(o.Session.Logs, want) {
				t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
			}
			f := findFinding(t, o, "token-usage")
			assertMeasurement(t, f, "total_tokens", 5700, "derived")
			assertMeasurement(t, f, "subagent_runs", 2, "derived")
			assertMeasurement(t, f, "subagent_total_tokens", 1200, "derived")
			assertMeasurement(t, f, "main_thread_total_tokens", 4500, "recorded")
			tools := findFinding(t, o, "tool-activity")
			assertMeasurement(t, tools, "tool_calls", 5, "derived")
			assertMeasurement(t, tools, "subagent_tool_calls", 2, "derived")
			assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 2, "derived")
			if o.Coverage != rootOnly.Coverage {
				t.Errorf("coverage = %+v, want root coverage %+v", o.Coverage, rootOnly.Coverage)
			}
		})
	}
	selected := findFinding(t, overviewJSON(t, env, codexChildID), "tool-activity")
	assertMeasurement(t, selected, "tool_calls", 1, "derived")
	assertMeasurement(t, selected, "subagent_tool_calls", 0, "derived")
}

func TestCodexEvidenceNamesReviewThreadSource(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	review := installCodexThread(t, env, codexReviewID, "nested-review")
	r := run(t, env, "evidence", "--json", codexLiveID, "token-usage")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	for _, item := range out.Evidence {
		if item.Log == review && strings.Contains(item.Detail, "guardian_review") {
			return
		}
	}
	t.Fatalf("no guardian_review evidence for %s in %+v", review, out.Evidence)
}

func TestCodexOverviewCountsForkAndNestedReviewOnce(t *testing.T) {
	env, root := installCodexLive(t, finishedLog)
	fork := installCodexThread(t, env, codexChildID, "subagent-fork")
	review := installCodexThread(t, env, codexReviewID, "nested-review")
	o := overviewJSON(t, env, codexLiveID)
	if want := []string{root, fork, review}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "total_tokens", 5700, "derived")
	assertMeasurement(t, f, "subagent_runs", 2, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 1200, "derived")
	assertMeasurement(t, f, "main_thread_total_tokens", 4500, "recorded")
	tools := findFinding(t, o, "tool-activity")
	assertMeasurement(t, tools, "tool_calls", 4, "derived")
	assertMeasurement(t, tools, "subagent_tool_calls", 1, "derived")
	assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 1, "derived")
}

func TestCodexOverviewMakesFindingsUnavailableForIncompleteThreadCoverage(t *testing.T) {
	t.Run("current spawn coverage", checkCodexCurrentUnplacedSpawns)
	t.Run("tool activity without token usage", func(t *testing.T) {
		env, _ := installCodexLive(t, finishedLog)
		thread := installCodexThread(t, env, codexChildID, "subagent")
		rewriteCodexSpawnRoot(t, thread, `"type":"token_count"`, "")
		o := overviewJSON(t, env, codexLiveID)
		assertUnavailable(t, findFinding(t, o, "token-usage"), "total_tokens")
		assertMeasurement(t, findFinding(t, o, "tool-activity"), "subagent_tool_calls", 1, "derived")
		assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 2, "derived")
	})

	for _, tc := range []struct{ name, reason string }{
		{"unreadable", "records could not be read"},
		{"unreadable metadata", "no readable session_meta record"},
		{"unknown fork point", "subagent_history_start_ordinal 99"},
		{"missing fork point", "has no subagent_history_start_ordinal"},
		{"missing root membership", "no recorded root session_id"},
		{"duplicate rollouts", "multiple rollouts record thread"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := installCodexLive(t, finishedLog)
			thread := installCodexThread(t, env, codexChildID, "subagent-fork")
			data, err := os.ReadFile(thread)
			if err != nil {
				t.Fatal(err)
			}
			log := string(data)
			switch tc.name {
			case "unreadable":
				log += "{bad json\n"
			case "unreadable metadata":
				log = "{bad json\n"
			case "unknown fork point":
				log = strings.Replace(log, `"subagent_history_start_ordinal":4`, `"subagent_history_start_ordinal":99`, 1)
			case "missing fork point":
				log = strings.Replace(log, `,"subagent_history_start_ordinal":4`, "", 1)
			case "missing root membership":
				log = strings.Replace(log, `,"session_id":"`+codexLiveID+`"`, "", 1)
			case "duplicate rollouts":
				installCodexThread(t, env, codexLateID, "subagent-fork")
			}
			if err := os.WriteFile(thread, []byte(log), 0o644); err != nil {
				t.Fatal(err)
			}
			o := overviewJSON(t, env, codexLiveID)
			assertCodexThreadToolCoverageGap(t, o, tc.reason)
			if tc.name == "unreadable" {
				assertCodexThreadToolCoverageGap(t, overviewJSON(t, env, codexChildID), tc.reason)
			}
			f := findFinding(t, o, "token-usage")
			for _, name := range []string{"total_tokens", "subagent_runs", "subagent_total_tokens"} {
				assertUnavailable(t, f, name)
				if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, tc.reason) {
					t.Errorf("%s reason = %q, want %q", name, m.Reason, tc.reason)
				}
			}
			assertMeasurement(t, f, "main_thread_total_tokens", 4500, "recorded")
		})
	}
}

func checkCodexCurrentUnplacedSpawns(t *testing.T) {
	for _, tc := range []struct {
		name, fixture, id, reason string
	}{
		{"review", "nested-review", codexReviewID, "no recorded agent_path"},
		{"ambiguous", "spawn-early", codexChildID, "ambiguous spawn_agent match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, root := installCodexLive(t, codexSpawnLog)
			installCodexThread(t, env, tc.id, tc.fixture)
			if tc.name == "review" {
				// The review's immediate parent has a verified pre-cutoff spawn.
				installCodexThread(t, env, codexChildID, "spawn-early")
			} else {
				rewriteCodexSpawnRoot(t, root, `"type":"function_call_output","call_id":"call_late"`, codexAmbiguousSpawnOutput)
			}
			o := overviewJSON(t, env, "current")
			f := findFinding(t, o, "token-usage")
			for _, name := range []string{"total_tokens", "subagent_runs", "subagent_total_tokens"} {
				assertUnavailable(t, f, name)
				if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, "before the request turn") || !strings.Contains(m.Reason, tc.reason) {
					t.Errorf("%s reason = %q, want request turn and %q", name, m.Reason, tc.reason)
				}
			}
			assertMeasurement(t, f, "main_thread_total_tokens", 100, "recorded")
			assertCodexThreadToolCoverageGap(t, o, tc.reason)
		})
	}
}

func assertCodexThreadToolCoverageGap(t *testing.T, o overview, reason string) {
	t.Helper()
	for _, id := range []string{"tool-activity", "failed-attempts", "next-step"} {
		f := findFinding(t, o, id)
		for _, m := range f.Measurements {
			if m.Basis != "unavailable" || !strings.Contains(m.Reason, reason) {
				t.Errorf("%s.%s = %+v, want unavailable with %q", id, m.Name, m, reason)
			}
		}
	}
}

func TestCodexOverviewOfThreadByIDIncludesOnlyItsOwnUsage(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	fork := installCodexThread(t, env, codexChildID, "subagent-fork")
	installCodexThread(t, env, codexReviewID, "nested-review")
	o := overviewJSON(t, env, codexChildID)
	if want := []string{fork}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "total_tokens", 1000, "recorded")
	assertMeasurement(t, f, "subagent_runs", 0, "derived")
}

const (
	codexNestedEarlyID = "01a20000-0000-7000-8000-000000000031"
	codexLateID        = "01a20000-0000-7000-8000-000000000033"
	codexNestedLateID  = "01a20000-0000-7000-8000-000000000034"
	codexSpawnLog      = "testdata/codex/spawn-root.jsonl"
)

func assertCodexRunEvidence(t *testing.T, env map[string]string, log string, parts ...string) {
	t.Helper()
	r := run(t, env, "evidence", "--json", "--limit", "0", codexLiveID, "token-usage")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	for _, item := range out.Evidence {
		if item.Log != log {
			continue
		}
		for _, part := range parts {
			if !strings.Contains(item.Detail, part) {
				t.Errorf("%s detail = %q, want %q", log, item.Detail, part)
			}
		}
		return
	}
	t.Errorf("no token evidence for %s", log)
}

func TestCodexEvidenceLinksDirectAndNestedSpawns(t *testing.T) {
	env, _ := installCodexLive(t, codexSpawnLog)
	early := installCodexThread(t, env, codexChildID, "spawn-early")
	nested := installCodexThread(t, env, codexNestedEarlyID, "spawn-nested-early")

	assertCodexRunEvidence(t, env, early, "(subagent)", "spawn_agent call call_early in turn turn-root")
	assertCodexRunEvidence(t, env, nested, "(subagent)", "spawn_agent call call_nested_early in turn turn-early")
}

func rewriteCodexSpawnRoot(t *testing.T, path, record, replacement string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(data), "\n")
	for i, line := range lines {
		if strings.Contains(line, record) {
			lines[i] = replacement
			if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no record containing %q", record)
}

func TestCodexEvidenceKeepsUsageWhenSpawnAttributionIsUnresolved(t *testing.T) {
	for _, tc := range []struct {
		name, record, replacement string
		want                      []string
	}{
		{"missing output", `"type":"function_call_output","call_id":"call_early"`, "",
			[]string{"spawning call unknown", "matching output"}},
		{"ambiguous output match", `"type":"function_call_output","call_id":"call_late"`, codexAmbiguousSpawnOutput,
			[]string{"spawning call unknown", "ambiguous"}},
		{"missing turn", `"type":"task_started","turn_id":"turn-root"`, "",
			[]string{"spawn_agent call call_early", "spawning turn unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, root := installCodexLive(t, codexSpawnLog)
			early := installCodexThread(t, env, codexChildID, "spawn-early")
			rewriteCodexSpawnRoot(t, root, tc.record, tc.replacement)
			f := findFinding(t, overviewJSON(t, env, codexLiveID), "token-usage")
			assertMeasurement(t, f, "subagent_runs", 1, "derived")
			assertMeasurement(t, f, "total_tokens", 1100, "derived")
			assertCodexRunEvidence(t, env, early, tc.want...)
		})
	}
}

const codexAmbiguousSpawnOutput = `{"timestamp":"2026-11-01T10:00:08Z","type":"response_item","ordinal":8,"payload":{"type":"function_call_output","call_id":"call_late","output":"{\"task_name\":\"/root/early\"}"}}
`

func TestCodexCurrentUsesTheDirectSpawnCallLine(t *testing.T) {
	env, root := installCodexLive(t, codexSpawnLog)
	early := installCodexThread(t, env, codexChildID, "spawn-early")
	installCodexThread(t, env, codexLateID, "spawn-late")
	o := overviewJSON(t, env, "current")
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "subagent_runs", 1, "derived")
	assertMeasurement(t, f, "total_tokens", 300, "derived")
	if want := []string{root, early}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
}

func TestCodexCurrentPlacesNestedRunsByTheirRootSpawn(t *testing.T) {
	env, root := installCodexLive(t, codexSpawnLog)
	early := installCodexThread(t, env, codexChildID, "spawn-early")
	nested := installCodexThread(t, env, codexNestedEarlyID, "spawn-nested-early")
	installCodexThread(t, env, codexLateID, "spawn-late")
	installCodexThread(t, env, codexNestedLateID, "spawn-nested-late")

	o := overviewJSON(t, env, "current")
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "subagent_runs", 2, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 600, "derived")
	assertMeasurement(t, f, "total_tokens", 700, "derived")
	if want := []string{root, early, nested}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	tools := findFinding(t, o, "tool-activity")
	assertMeasurement(t, tools, "tool_calls", 3, "derived")
	assertMeasurement(t, tools, "subagent_tool_calls", 2, "derived")
	assertMeasurement(t, tools, "calls:nested_tool", 1, "derived")
}

const codexReviewTurnLog = "review-turn"

func TestCodexTurnsAttributeReviewThreadToItsRecordedTurn(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	review := installCodexThread(t, env, codexReviewID, codexReviewTurnLog)
	out := turnsJSON(t, env, codexLiveID)
	if out.Unassigned != nil {
		t.Fatalf("unassigned = %+v, want absent", out.Unassigned)
	}
	for _, row := range out.Rows {
		if row.ID == "turn-1" {
			if got := string(row.value("total_tokens").Value); got != "2700" {
				t.Errorf("turn-1 total_tokens = %s, want 2700 with the review's 200", got)
			}
			if got := string(row.value("subagent_runs").Value); got != "1" {
				t.Errorf("turn-1 subagent_runs = %s, want 1", got)
			}
		}
	}
	assertCodexRunEvidence(t, env, review, "(guardian_review)", "turn turn-1", "root_turn_id", "turn_attribution.parent_turn_id")
}

func TestCodexTurnsKeepReviewThreadWithConflictingTurnIDsUnassigned(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	review := installCodexThread(t, env, codexReviewID, codexReviewTurnLog)
	rewriteCodexSpawnRoot(t, review, `"turn_id":"review-turn-2","root_turn_id":"turn-1"`,
		`{"timestamp":"2026-11-01T10:00:09Z","type":"event_msg","ordinal":4,"payload":{"type":"task_started","turn_attribution":{"turn_id":"review-turn-2","parent_turn_id":"turn-2"},"turn_id":"review-turn-2","root_turn_id":"turn-2"}}
`)
	out := turnsJSON(t, env, codexLiveID)
	if out.Unassigned == nil {
		t.Fatal("unassigned is absent, want the review thread")
	}
	if r := out.Unassigned.Reason; !strings.Contains(r, "conflicting") || !strings.Contains(r, "turn-1") || !strings.Contains(r, "turn-2") {
		t.Errorf("unassigned.reason = %q, want the conflict between turn-1 and turn-2", r)
	}
	if got := string(out.Unassigned.Tokens.Value); got != "200" {
		t.Errorf("unassigned.tokens = %s, want 200", got)
	}
}

// installCodexSubagentTurnReview installs a spawned thread whose turn-early
// records root as its root turn, and a review of turn-early under turn-root.
func installCodexSubagentTurnReview(t *testing.T, root string) map[string]string {
	t.Helper()
	env, _ := installCodexLive(t, codexSpawnLog)
	early := installCodexThread(t, env, codexChildID, "spawn-early")
	rewriteCodexSpawnRoot(t, early, `"turn_id":"turn-early"`,
		`{"timestamp":"2026-11-01T10:00:03Z","type":"event_msg","ordinal":3,"payload":{"type":"task_started","turn_attribution":{"turn_id":"turn-early","parent_turn_id":"turn-root"},"turn_id":"turn-early","root_turn_id":"`+root+`"}}
`)
	review := installCodexThread(t, env, codexReviewID, codexReviewTurnLog)
	data, err := os.ReadFile(review)
	if err != nil {
		t.Fatal(err)
	}
	log := strings.ReplaceAll(string(data), `"parent_turn_id":"turn-1"`, `"parent_turn_id":"turn-early"`)
	log = strings.ReplaceAll(log, `"turn-1"`, `"turn-root"`)
	if err := os.WriteFile(review, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestCodexTurnsAttributeReviewOfSubagentTurnToItsRootTurn(t *testing.T) {
	env := installCodexSubagentTurnReview(t, "turn-root")
	out := turnsJSON(t, env, codexLiveID)
	if out.Unassigned != nil {
		t.Fatalf("unassigned = %+v, want absent", out.Unassigned)
	}
	for _, row := range out.Rows {
		if row.ID == "turn-root" {
			if got := string(row.value("subagent_total_tokens").Value); got != "400" {
				t.Errorf("turn-root subagent_total_tokens = %s, want 400: the spawn's 200 and the review's 200", got)
			}
			if got := string(row.value("subagent_runs").Value); got != "2" {
				t.Errorf("turn-root subagent_runs = %s, want 2", got)
			}
			return
		}
	}
	t.Fatalf("no turn-root row in %+v", out.Rows)
}

func TestCodexTurnsKeepReviewOfSubagentTurnWithAnotherRootTurnUnassigned(t *testing.T) {
	env := installCodexSubagentTurnReview(t, "turn-request")
	out := turnsJSON(t, env, codexLiveID)
	if out.Unassigned == nil {
		t.Fatal("unassigned is absent, want the review thread")
	}
	if r := out.Unassigned.Reason; !strings.Contains(r, "conflicting") || !strings.Contains(r, "turn-root") ||
		!strings.Contains(r, "turn-early") || !strings.Contains(r, "turn-request") {
		t.Errorf("unassigned.reason = %q, want the conflict naming turn-root, turn-early and turn-request", r)
	}
	if got := string(out.Unassigned.Tokens.Value); got != "200" {
		t.Errorf("unassigned.tokens = %s, want 200", got)
	}
}

func TestCodexOverviewNamesMissingReviewTurnIDForConcentration(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	review := installCodexThread(t, env, codexReviewID, codexReviewTurnLog)
	rewriteCodexSpawnRoot(t, review, `"turn_id":"review-turn-2","root_turn_id":"turn-1"`,
		`{"timestamp":"2026-11-01T10:00:09Z","type":"event_msg","ordinal":4,"payload":{"type":"task_started","turn_attribution":{"turn_id":"review-turn-2","parent_turn_id":"turn-1"},"turn_id":"review-turn-2"}}
`)
	m := findMeasurement(t, findFinding(t, overviewJSON(t, env, codexLiveID), "turn-concentration"), "top_token_turn_id")
	if m.Value != nil || !strings.Contains(m.Reason, "no root_turn_id") {
		t.Errorf("top_token_turn_id = %v (%q), want unavailable naming the missing root_turn_id", m.Value, m.Reason)
	}
}

func TestCodexCurrentPlacesReviewThreadsByTheirRecordedTurn(t *testing.T) {
	for _, tc := range []struct {
		turn     string
		included bool
	}{
		{"turn-root", true},
		{"turn-request", false},
	} {
		t.Run(tc.turn, func(t *testing.T) {
			env, root := installCodexLive(t, codexSpawnLog)
			review := installCodexThread(t, env, codexReviewID, codexReviewTurnLog)
			data, err := os.ReadFile(review)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(review, []byte(strings.ReplaceAll(string(data), `"turn-1"`, `"`+tc.turn+`"`)), 0o644); err != nil {
				t.Fatal(err)
			}
			o := overviewJSON(t, env, "current")
			want, runs := []string{root}, 0.0
			if tc.included {
				want, runs = []string{root, review}, 1
			}
			if !slices.Equal(o.Session.Logs, want) {
				t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
			}
			assertMeasurement(t, findFinding(t, o, "token-usage"), "subagent_runs", runs, "derived")
		})
	}
}
