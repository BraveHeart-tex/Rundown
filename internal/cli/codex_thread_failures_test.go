package cli_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const (
	threadLaterTurn = `{"timestamp":"2026-11-03T10:00:05Z","type":"event_msg","ordinal":5,"payload":{"type":"task_started","turn_id":"turn-later"}}
`
	threadAttempt = `{"timestamp":"2026-11-03T10:00:06Z","type":"response_item","ordinal":6,"payload":{"type":"function_call","name":"exec_command","call_id":"call_attempt"}}
`
	threadFailedItem = `{"timestamp":"2026-11-03T10:00:07Z","type":"event_msg","ordinal":7,"payload":{"type":"item_completed","item":{"type":"CommandExecution","status":"failed"}}}
`
	threadLaterCall = `{"timestamp":"2026-11-03T10:00:08Z","type":"response_item","ordinal":8,"payload":{"type":"function_call","name":"exec_command","call_id":"call_later"}}
`
	threadFailedOutput = `{"timestamp":"2026-11-03T10:00:09Z","type":"response_item","ordinal":9,"payload":{"type":"function_call_output","call_id":"call_attempt","output":"Process exited with code 1"}}
`
)

func appendCodexRecords(t *testing.T, path string, records ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(strings.Join(records, ""))
	closeErr := f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestCodexThreadFailureEvidenceStaysInItsThread(t *testing.T) {
	for _, tc := range []struct {
		name        string
		records     []string
		attemptLine int
		reason      string
	}{
		{name: "first later call across turns", records: []string{threadLaterTurn, threadAttempt, threadLaterCall}, attemptLine: 7},
		{name: "parent and sibling decoys only"},
		{name: "output without a same-log call", records: []string{threadFailedOutput}, reason: "link to no recorded tool call"},
		{name: "failed item with multiple awaiting calls", records: []string{threadLaterTurn, threadAttempt, threadLaterCall, threadFailedItem}, reason: "link to no recorded tool call"},
		{name: "failed item from a different turn", records: []string{threadLaterTurn, threadAttempt, strings.Replace(threadFailedItem, `"item":`, `"turn_id":"turn-child","item":`, 1)}, reason: "link to no recorded tool call"},
		{name: "output with a duplicate call id", records: []string{threadLaterTurn, threadAttempt, strings.Replace(threadLaterCall, "call_later", "call_attempt", 1), threadFailedOutput}, reason: "could not be linked to a unique recorded tool call"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, root := installCodexLive(t, codexSpawnLog)
			thread := installCodexThread(t, env, codexChildID, "subagent")
			sibling := installCodexThread(t, env, codexLateID, "spawn-late")
			appendCodexRecords(t, root, threadAttempt)
			appendCodexRecords(t, sibling, threadAttempt)
			appendCodexRecords(t, thread, tc.records...)

			r := run(t, env, "evidence", "--json", codexLiveID, "failed-attempts")
			if r.code != 0 || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
			}
			var out evidenceResult
			if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
				t.Fatal(err)
			}
			if tc.reason != "" {
				assertUnavailable(t, out.Finding, "failed_calls")
				if reason := findMeasurement(t, out.Finding, "failed_calls").Reason; !strings.Contains(reason, tc.reason) {
					t.Errorf("reason = %q, want %q", reason, tc.reason)
				}
				o := overviewJSON(t, env, codexLiveID)
				step := findFinding(t, o, "next-step")
				assertUnavailable(t, step, "potential_savings_tokens")
				if reason := findMeasurement(t, step, "potential_savings_tokens").Reason; !strings.Contains(reason, tc.reason) {
					t.Errorf("next-step reason = %q, want %q", reason, tc.reason)
				}
				if m := findMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls"); m.Basis != "derived" {
					t.Errorf("tool_calls = %+v, want derived", m)
				}
				return
			}
			want := map[int]string{4: "exec_command call call_child failed; no subsequent attempt in its thread"}
			if tc.attemptLine != 0 {
				want[4] = "exec_command call call_child failed; subsequent attempt call_attempt at line 7"
				want[tc.attemptLine] = "subsequent attempt call_attempt to exec_command"
			}
			for _, item := range out.Evidence {
				if detail, ok := want[item.Line]; item.Log != thread || !ok || !strings.HasPrefix(item.Detail, detail) {
					t.Errorf("unexpected thread failure evidence: %+v", item)
				} else {
					delete(want, item.Line)
				}
			}
			if len(want) != 0 {
				t.Errorf("missing thread evidence: %v", want)
			}
		})
	}
}

func TestCodexNextStepRequiresRepeatedFailuresInOneThread(t *testing.T) {
	for _, sameThread := range []bool{false, true} {
		name := "split across threads"
		if sameThread {
			name = "same thread across turns"
		}
		t.Run(name, func(t *testing.T) {
			env, _ := installCodexLive(t, finishedLog)
			thread := installCodexThread(t, env, codexChildID, "subagent")
			target := thread
			if !sameThread {
				target = installCodexThread(t, env, codexLateID, "spawn-late")
			}
			// The child's call_child and the target's call_attempt share a
			// command prefix and first error line.
			withCommand := func(record string) string {
				return strings.Replace(record, `"name":"exec_command",`, `"name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}",`, 1)
			}
			withError := func(record string) string {
				return strings.Replace(record, `"Process exited with code 1"`, `"Process exited with code 1\nOutput:\nFAIL"`, 1)
			}
			child, err := os.ReadFile(thread)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(thread, []byte(withError(withCommand(string(child)))), 0o644); err != nil {
				t.Fatal(err)
			}
			appendCodexRecords(t, target, threadLaterTurn, withCommand(threadAttempt), threadFailedItem, withError(threadFailedOutput))
			o := overviewJSON(t, env, codexLiveID)
			failures := findFinding(t, o, "failed-attempts")
			assertMeasurement(t, failures, "failed_calls:exec_command", 2, "derived")
			assertMeasurement(t, findFinding(t, o, "tool-activity"), "failed_tool_items", 2, "derived")
			step := findFinding(t, o, "next-step")
			if sameThread {
				assertMeasurement(t, failures, "repeated_failure_tools", 1, "derived")
				const want = `Check why exec_command fails: "go test" failed 2 times with "FAIL" in one thread.`
				if step.Summary != want {
					t.Errorf("next step = %q, want %q", step.Summary, want)
				}
				assertScopedSuggestion(t, step, "go test", "FAIL", "thread", codexChildID, 2)
				selected := overviewJSON(t, env, codexChildID)
				assertMeasurement(t, findFinding(t, selected, "failed-attempts"), "repeated_failure_tools", 1, "derived")
				step = findFinding(t, selected, "next-step")
				if step.Summary != want {
					t.Errorf("thread next step = %q, want %q", step.Summary, want)
				}
				assertScopedSuggestion(t, step, "go test", "FAIL", "thread", codexChildID, 2)
			} else {
				assertMeasurement(t, failures, "repeated_failure_tools", 0, "derived")
				if !strings.HasPrefix(step.Summary, "No suggestion:") {
					t.Errorf("next step = %q, want no suggestion", step.Summary)
				}
			}
		})
	}
}
