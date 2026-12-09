package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const codexFailuresLog = "testdata/codex/failures.jsonl"

func TestCodexOverviewCountsExitCodeFailuresAndSubsequentAttempts(t *testing.T) {
	// Turn 1: exec_command exits 1 (line 4) and 127 (line 11), each followed
	// by another exec_command call that exits 0; apply_patch fails as an
	// item and with exit code 2 (lines 8-9) and is next called only in
	// turn 2.
	o := overviewJSON(t, nil, codexFailuresLog)
	f := findFinding(t, o, "failed-attempts")
	// Exit code 0 calls call_2, call_5 and call_6 are not failures, and
	// call_3's two failure signals count once.
	assertMeasurement(t, f, "failed_calls", 3, "derived")
	assertMeasurement(t, f, "failed_calls:exec_command", 2, "derived")
	assertMeasurement(t, f, "failed_calls:apply_patch", 1, "derived")
	assertMeasurement(t, f, "repeated_failure_tools", 1, "derived")
	assertMeasurement(t, f, "subsequent_attempts", 2, "derived")
	// 10:00:02 -> 10:00:04 and 10:00:10 -> 10:00:13.
	assertMeasurement(t, f, "total_failure_to_subsequent_attempt_ms", 5000, "derived")
	assertMeasurement(t, f, "longest_failure_to_subsequent_attempt_ms", 3000, "derived")
	// Exit codes feed failed-attempts only; the one item recorded as
	// failed stays the only failed tool item.
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "failed_tool_items", 1, "derived")
}

func TestCodexEvidenceReturnsFailuresWithSubsequentAttempts(t *testing.T) {
	r := run(t, nil, "evidence", "--json", codexFailuresLog, "failed-attempts")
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
		{4, "response_item:function_call_output", "exec_command call call_1 failed; subsequent attempt call_2 at line 5 after 2s"},
		{5, "response_item:function_call", "subsequent attempt call_2 to exec_command, 2s after the failure at line 4"},
		{9, "response_item:custom_tool_call_output", "apply_patch call call_3 failed; no subsequent attempt in its turn"},
		{11, "response_item:function_call_output", "exec_command call call_4 failed; subsequent attempt call_5 at line 12 after 3s"},
		{12, "response_item:function_call", "subsequent attempt call_5 to exec_command, 3s after the failure at line 11"},
	}
	if len(e.Evidence) != len(want) {
		t.Fatalf("evidence = %+v, want %d items", e.Evidence, len(want))
	}
	for i, w := range want {
		got := e.Evidence[i]
		if got.Log != codexFailuresLog || got.Line != w.line || got.Record != w.record || got.Detail != w.detail {
			t.Errorf("evidence[%d] = %+v, want %+v", i, got, w)
		}
	}

	items := evidenceItemsByLine(t, r.stdout)
	assertFailureFields(t, items[4], map[string]any{
		"error": "FAIL", "exit_code": float64(1), "input": "go test ./...",
	})
	assertFailureFields(t, items[9], map[string]any{
		"error": "patch rejected", "exit_code": float64(2), "input": "*** Begin Patch",
	})
	assertFailureFields(t, items[11], map[string]any{
		"error": "command not found", "exit_code": float64(127), "input": "exec_command",
	})

	script := failureEvidenceJSON(t, codexScriptFailuresLog, "failed-attempts")
	assertFailureFields(t, script[4], map[string]any{
		"error": "missing dependency", "input": "exec",
	})
	assertFailureFields(t, script[10], map[string]any{
		"error": "operation failed", "input": "exec",
	})
	if got := script[10]["record"]; got != "response_item:custom_tool_call_output" {
		t.Errorf("script failure record = %q, want custom tool output", got)
	}
	if got := script[9]["detail"]; got != "subsequent attempt call_4 to exec, 3s after the failure at line 8" {
		t.Errorf("subsequent attempt detail = %q, want timing and line from the failed item", got)
	}
}

const codexExpectedExitLog = "testdata/codex/expected-exit.jsonl"

func TestCodexOverviewCountsExpectedExitFromLinkedOutput(t *testing.T) {
	// The failed item comes before its diagnostic output and both link to call_1.
	f := findFinding(t, overviewJSON(t, nil, codexExpectedExitLog), "failed-attempts")
	assertMeasurement(t, f, "expected_nonzero_exits", 1, "hypothesis")
	assertMeasurement(t, f, "failed_calls", 2, "derived")
	assertMeasurement(t, f, "total_failure_to_subsequent_attempt_ms", 4000, "derived")
}

func TestCodexExpectedExitEvidenceFlagsOnlyClassifiedFailures(t *testing.T) {
	items := failureEvidenceJSON(t, codexExpectedExitLog, "failed-attempts")
	assertFailureFields(t, items[5], map[string]any{
		"exit_code": float64(1), "output_empty": true, "input": "rg needle file", "expected_exit": true,
	})
	assertFailureFields(t, items[6], nil)
	assertFailureFields(t, items[7], map[string]any{
		"error": "matches", "exit_code": float64(1), "input": "rg needle file",
	})
}

func TestCodexFailureEvidenceDistinguishesEmptyAndMissingOutput(t *testing.T) {
	items := failureEvidenceJSON(t, "testdata/codex/failure-missing-data.jsonl", "failed-attempts")
	assertFailureFields(t, items[4], map[string]any{
		"exit_code": float64(9), "output_empty": true, "input": "exec_command",
	})
	assertFailureFields(t, items[6], map[string]any{"input": "apply_patch"})
	assertFailureFields(t, items[9], map[string]any{
		"exit_code": float64(1), "input": "rg needle file",
	})
	if got := items[6]["record"]; got != "event_msg:item_completed" {
		t.Errorf("failed item record = %q, want event_msg:item_completed", got)
	}
}

func TestCodexFailureEvidenceCapsAndRedactsText(t *testing.T) {
	home := "/fictional/" + strings.Repeat("h", 170)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	fixture, err := os.ReadFile(codexFailuresLog)
	if err != nil {
		t.Fatal(err)
	}
	longPath := home + "/" + strings.Repeat("界", 165)
	log := strings.NewReplacer("go test ./...", longPath, "patch rejected", longPath).Replace(string(fixture))
	path := filepath.Join(t.TempDir(), "failures.jsonl")
	if err := os.WriteFile(path, []byte(log), 0600); err != nil {
		t.Fatal(err)
	}

	items := failureEvidenceJSON(t, path, "failed-attempts")
	want := "~/" + strings.Repeat("界", 157) + "…"
	assertFailureFields(t, items[4], map[string]any{
		"error": "FAIL", "exit_code": float64(1), "input": want,
	})
	assertFailureFields(t, items[9], map[string]any{
		"error": want, "exit_code": float64(2), "input": "*** Begin Patch",
	})
}

func TestCodexFailureEvidenceScopesDiagnosticsToFailureItems(t *testing.T) {
	t.Run("failed-attempts", func(t *testing.T) {
		items := failureEvidenceJSON(t, codexFailuresLog, "failed-attempts")
		assertFailureFields(t, items[4], map[string]any{
			"error": "FAIL", "exit_code": float64(1), "input": "go test ./...",
		})
		assertFailureFields(t, items[5], nil)
		assertFailureFields(t, items[11], map[string]any{
			"error": "command not found", "exit_code": float64(127), "input": "exec_command",
		})
		assertFailureFields(t, items[12], nil)
	})
	t.Run("next-step", func(t *testing.T) {
		// call_1 and call_4 share "go test" and FAIL and win; call_5 (line
		// 13) fails "go test" with another first error line and loses.
		log := rewriteLog(t, codexFailuresLog,
			`{\"cmd\":17}`, `{\"cmd\":\"go test -run X\"}`,
			"command not found", "FAIL",
			`"call_id":"call_5","output":"Chunk ID: c1\nWall time: 0.1000 seconds\nProcess exited with code 0\nOriginal token count: 5\nOutput:\nok"`,
			`"call_id":"call_5","output":"Chunk ID: c1\nWall time: 0.1000 seconds\nProcess exited with code 2\nOriginal token count: 5\nOutput:\nother error"`)
		if f := findFinding(t, overviewJSON(t, nil, log), "failed-attempts"); findMeasurement(t, f, "failed_calls:exec_command").Value != float64(3) {
			t.Fatalf("failed_calls:exec_command = %+v, want 3", findMeasurement(t, f, "failed_calls:exec_command"))
		}
		items := failureEvidenceJSON(t, log, "next-step")
		if len(items) != 4 || items[13] != nil {
			t.Errorf("next-step evidence lines = %v, want 4, 5, 11 and 12", items)
		}
		assertFailureFields(t, items[4], map[string]any{
			"error": "FAIL", "exit_code": float64(1), "input": "go test ./...",
		})
		assertFailureFields(t, items[5], nil)
		assertFailureFields(t, items[11], map[string]any{
			"error": "FAIL", "exit_code": float64(127), "input": "go test -run X",
		})
		assertFailureFields(t, items[12], nil)
	})
	t.Run("tool-activity", func(t *testing.T) {
		items := failureEvidenceJSON(t, codexFailuresLog, "tool-activity")
		if len(items) == 0 {
			t.Fatal("missing tool activity evidence")
		}
		for _, item := range items {
			assertFailureFields(t, item, nil)
		}
	})
}

func TestCodexOverviewReportsFailedAttemptsUnavailableForAmbiguousItem(t *testing.T) {
	// A failed item is recorded while call_1 and call_2 both await output,
	// so it links to neither.
	f := findFinding(t, overviewJSON(t, nil, "testdata/codex/parallel-failure.jsonl"), "failed-attempts")
	assertUnavailable(t, f, "failed_calls")
	assertUnavailable(t, f, "subsequent_attempts")
	assertUnavailable(t, f, "expected_nonzero_exits")
	if got, want := findMeasurement(t, f, "expected_nonzero_exits").Reason, findMeasurement(t, f, "failed_calls").Reason; got != want {
		t.Errorf("expected exit reason = %q, want %q", got, want)
	}
}

const codexScriptFailuresLog = "testdata/codex/script-failures.jsonl"

func TestCodexOverviewCountsScriptFailuresAndSubsequentAttempts(t *testing.T) {
	o := overviewJSON(t, nil, codexScriptFailuresLog)
	f := findFinding(t, o, "failed-attempts")
	// Two output-only failures and one with a failed item. The last
	// call succeeds despite printing "Script failed" in its output body.
	assertMeasurement(t, f, "failed_calls", 3, "derived")
	assertMeasurement(t, f, "failed_calls:exec", 3, "derived")
	assertMeasurement(t, f, "subsequent_attempts", 3, "derived")
	// The third failure is timed from the item at second 7 to the
	// subsequent call at second 10. The first two waits are 1s and 2s.
	assertMeasurement(t, f, "total_failure_to_subsequent_attempt_ms", 6000, "derived")
	assertMeasurement(t, f, "longest_failure_to_subsequent_attempt_ms", 3000, "derived")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "failed_tool_items", 1, "derived")
}

func TestCodexOverviewReportsFailedAttemptsUnavailableForUnmatchedScriptFailure(t *testing.T) {
	o := overviewJSON(t, nil, "testdata/codex/unmatched-script-failure.jsonl")
	f := findFinding(t, o, "failed-attempts")
	assertUnavailable(t, f, "failed_calls")
	assertUnavailable(t, f, "subsequent_attempts")
	const want = "1 of 1 failed tool results link to no recorded tool call"
	if got := findMeasurement(t, f, "failed_calls").Reason; got != want {
		t.Errorf("failed_calls reason = %q, want %q", got, want)
	}
}

func TestCodexOverviewShowsDenialsAndRetryOverheadUnavailable(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexFailuresLog), "failed-attempts")
	for _, name := range []string{"permission_denials", "permission_retries", "retry_overhead_tokens"} {
		assertUnavailable(t, f, name)
	}
}

func TestCodexOverviewReportsResumedConversationAsOneSession(t *testing.T) {
	// Resuming appends to the existing log: turn-2 starts two days after turn-1.
	o := overviewJSON(t, nil, "testdata/codex/resumed.jsonl")
	if o.Session.ID != "01a20000-0000-7000-8000-000000000010" {
		t.Errorf("session = %+v", o.Session)
	}
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 2 {
		t.Errorf("coverage turns = %+v", c)
	}
	// elapsed-span covers the resume gap; turn-timing does not.
	elapsed := findMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms").Value.(float64)
	assertMeasurement(t, findFinding(t, o, "turn-timing"), "total_turn_duration_ms", 29800, "derived")
	if elapsed <= 29800 {
		t.Errorf("elapsed_ms = %v, want more than total_turn_duration_ms", elapsed)
	}
}

func TestCodexOverviewKeepsUsageAndToolsOfInterruptedFinalTurn(t *testing.T) {
	o := overviewJSON(t, nil, "testdata/codex/interrupted.jsonl")
	if c := o.Coverage; c.TurnsStarted != 2 || c.TurnsCompleted != 1 || c.TurnsInterrupted != 1 || c.TurnsWithoutOutcome != 0 {
		t.Errorf("coverage turns = %+v", c)
	}
	assertMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens", 2000, "recorded")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 2, "derived")
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "timed_turns", 1, "derived")
	assertMeasurement(t, timing, "total_turn_duration_ms", 19900, "derived")
	// Turn 1 ends at the post-completion response, and turn 2 at its abort.
	assertMeasurement(t, timing, "observed_activity_turns", 2, "derived")
	assertMeasurement(t, timing, "total_observed_activity_ms", 31900, "derived")
	assertMeasurement(t, timing, "longest_observed_activity_ms", 21900, "derived")
	if m := findMeasurement(t, timing, "longest_observed_activity_turn_id"); m.Value != "turn-1" || m.Basis != "recorded" {
		t.Errorf("longest observed activity turn = %+v, want recorded turn-1", m)
	}
	assertMeasurement(t, timing, "injected_observed_activity_ms", 0, "derived")
}

func TestCodexOverviewReportsActivityUnavailableWithoutAStart(t *testing.T) {
	log := rewriteLog(t, "testdata/codex/sparse.jsonl",
		`"type":"task_started"`, `"type":"task_complete"`)
	timing := findFinding(t, overviewJSON(t, nil, log), "turn-timing")
	assertMeasurement(t, timing, "observed_activity_turns", 0, "derived")
	assertUnavailable(t, timing, "total_observed_activity_ms")
	if m := findMeasurement(t, timing, "total_observed_activity_ms"); m.Reason != "a turn is missing a timestamped start" {
		t.Errorf("observed activity reason = %q, want missing timestamped start", m.Reason)
	}
}

func TestCodexOverviewCountsOnlyForkedThreadsOwnRecords(t *testing.T) {
	// Lines 1-9 replay the parent: turn-p1 with a failed and a passing
	// exec_command, a 50000-token total and a 300000 ms turn. The fork's
	// own work starts at ordinal 9 (line 10): turn-f1, one call, 1000
	// tokens, 9000 ms.
	o := overviewJSON(t, nil, "testdata/codex/fork.jsonl")
	if o.Session.ID != "01a20000-0000-7000-8000-000000000030" {
		t.Errorf("session = %+v", o.Session)
	}
	c := o.Coverage
	if c.TurnsStarted != 1 || c.TurnsCompleted != 1 {
		t.Errorf("coverage turns = %+v", c)
	}
	if c.FirstEventAt != "2026-11-03T10:00:00.5Z" || c.LastEventAt != "2026-11-03T10:00:10.5Z" {
		t.Errorf("coverage span = %s .. %s", c.FirstEventAt, c.LastEventAt)
	}
	if c.RecordsRead != 6 || c.RecordsSkipped != 0 {
		t.Errorf("records read %d, skipped %d, want 6 and 0", c.RecordsRead, c.RecordsSkipped)
	}
	assertMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms", 10000, "derived")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 1, "derived")
	timing := findFinding(t, o, "turn-timing")
	assertMeasurement(t, timing, "total_turn_duration_ms", 9000, "derived")
	assertMeasurement(t, timing, "observed_activity_turns", 1, "derived")
	assertMeasurement(t, timing, "total_observed_activity_ms", 10000, "derived")
	assertMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens", 1000, "recorded")
	assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 0, "derived")
}

func TestCodexOverviewExcludesMarkedPrefixOfNonForkThread(t *testing.T) {
	// No forked_from_id; the marker points past a compacted prefix.
	o := overviewJSON(t, nil, "testdata/codex/marked.jsonl")
	if c := o.Coverage; c.FirstEventAt != "2026-11-03T11:00:05Z" || c.RecordsRead != 2 {
		t.Errorf("coverage = %+v, want first_event_at at the fork point and 2 records read", c)
	}
}

func TestCodexOverviewMakesOwnWorkUnavailableWhenMarkerMatchesNoRecord(t *testing.T) {
	// The marker, 99, matches no record's ordinal, so the fork point is
	// unknown: the tool call and cumulative token totals may be inherited.
	o := overviewJSON(t, nil, "testdata/codex/marker-unmatched.jsonl")
	if o.Session.ID != "01a20000-0000-7000-8000-000000000033" {
		t.Errorf("session = %+v", o.Session)
	}
	assertMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms", 6000, "derived")
	for _, c := range []struct{ finding, name string }{
		{"turn-timing", "total_turn_duration_ms"},
		{"turn-timing", "observed_activity_turns"},
		{"turn-timing", "total_observed_activity_ms"},
		{"turn-timing", "longest_observed_activity_ms"},
		{"turn-timing", "longest_observed_activity_turn_id"},
		{"turn-timing", "injected_observed_activity_ms"},
		{"tool-activity", "tool_calls"},
		{"failed-attempts", "failed_calls"},
		{"token-usage", "total_tokens"},
	} {
		m := findMeasurement(t, findFinding(t, o, c.finding), c.name)
		assertUnavailable(t, findFinding(t, o, c.finding), c.name)
		if !strings.Contains(m.Reason, "subagent_history_start_ordinal 99") {
			t.Errorf("%s.%s reason = %q, want it to name the unmatched marker", c.finding, c.name, m.Reason)
		}
	}

	r := run(t, nil, "overview", "--json", "testdata/codex/marker-unmatched.jsonl")
	var raw struct {
		Coverage map[string]json.RawMessage `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"turns_started", "turns_completed", "turns_interrupted", "turns_without_outcome", "injected_turns"} {
		if v, ok := raw.Coverage[k]; !ok || string(v) != "null" {
			t.Errorf("coverage.%s = %s, want null", k, v)
		}
	}
	var reason string
	if json.Unmarshal(raw.Coverage["turns_reason"], &reason) != nil || reason == "" {
		t.Errorf("coverage.turns_reason = %s, want a reason", raw.Coverage["turns_reason"])
	}
}

func TestCodexTextOverviewShowsUnavailableTurnCounts(t *testing.T) {
	r := run(t, nil, "overview", "testdata/codex/marker-unmatched.jsonl")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	var line string
	for _, l := range strings.Split(r.stdout, "\n") {
		if strings.HasPrefix(l, "  turns: ") {
			line = l
		}
	}
	if !strings.Contains(line, "unavailable (") || !strings.Contains(line, "subagent_history_start_ordinal 99") {
		t.Errorf("turns line = %q, want the turns reason", line)
	}
	if strings.Contains(line, "started") || strings.Contains(line, "completed") {
		t.Errorf("turns line = %q, want no turn count", line)
	}
}

func TestCodexOverviewReportsNoTurnsReasonWhenMarkerMatches(t *testing.T) {
	r := run(t, nil, "overview", "--json", "testdata/codex/fork.jsonl")
	if strings.Contains(r.stdout, "turns_reason") {
		t.Errorf("turns_reason present for a matched marker:\n%s", r.stdout)
	}
}
