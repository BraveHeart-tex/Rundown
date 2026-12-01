package cli_test

import (
	"os"

	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeOverviewCountsSubagentToolsAndRepeatedFailures(t *testing.T) {
	o := overviewJSON(t, nil, claudeSubagentsLog)
	activity := findFinding(t, o, "tool-activity")
	assertMeasurement(t, activity, "tool_calls", 8, "derived")
	assertMeasurement(t, activity, "calls:Bash", 4, "derived")
	assertMeasurement(t, activity, "calls:Read", 3, "derived")
	assertMeasurement(t, activity, "calls:Agent", 1, "derived")
	assertMeasurement(t, activity, "subagent_tool_calls", 6, "derived")
	assertMeasurement(t, activity, "failed_tool_items", 4, "derived")
	if o.Coverage.TurnsStarted != 1 || o.Coverage.InjectedTurns != 0 {
		t.Errorf("run logs changed the main thread's turn counts: %+v", o.Coverage)
	}

	failures := findFinding(t, o, "failed-attempts")
	assertMeasurement(t, failures, "failed_calls", 4, "derived")
	assertMeasurement(t, failures, "repeated_failure_tools", 1, "derived")
	if !strings.Contains(failures.Summary, "Bash") || strings.Contains(failures.Summary, "Read") {
		t.Errorf("only Bash should qualify as repeatedly failed: %q", failures.Summary)
	}
	next := findFinding(t, o, "next-step")
	if !strings.HasPrefix(next.Summary, "Check why Bash fails") {
		t.Errorf("next step should name Bash: %q", next.Summary)
	}
}

func TestClaudeFailureEvidenceLinksOnlyWithinSubagentRun(t *testing.T) {
	e := evidenceJSON(t, "--limit", "0", claudeSubagentsLog, "failed-attempts")
	want := map[string]map[int][]string{
		claudeSubagentsDir + "agent-a1.jsonl": {
			4: {"Bash call toolu_s1 failed; subsequent attempt toolu_retry at line 5", "Read call toolu_read failed; subsequent attempt toolu_read_retry at line 5"},
			5: {"subsequent attempt toolu_retry to Bash", "subsequent attempt toolu_read_retry to Read"},
			6: {"Bash call toolu_retry failed; no subsequent attempt in its subagent run"},
		},
		claudeSubagentsDir + "agent-a2.jsonl": {
			4: {"Read call toolu_read failed; no subsequent attempt in its subagent run"},
		},
	}
	for _, item := range e.Evidence {
		details := want[item.Log][item.Line]
		matched := false
		for i, detail := range details {
			if strings.HasPrefix(item.Detail, detail) {
				want[item.Log][item.Line] = append(details[:i], details[i+1:]...)
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("unexpected evidence: %+v", item)
		}
	}
	for log, lines := range want {
		for line, details := range lines {
			if len(details) != 0 {
				t.Errorf("missing evidence for %s:%d: %v", log, line, details)
			}
		}
	}

	// A result naming the parent Agent call cannot link to it.
	orphan := rewriteLog(t, claudeSubagentsDir+"agent-a1.jsonl",
		`"tool_use_id":"toolu_s1"`, `"tool_use_id":"toolu_1"`)
	log := filepath.Join(t.TempDir(), filepath.Base(claudeSubagentsLog))
	copyFile(t, claudeSubagentsLog, log)
	installClaudeSubagent(t, log, "a1", orphan, "toolu_1")
	o := overviewJSON(t, nil, log)
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "failed_tool_items", 3, "derived")
	f := findFinding(t, o, "failed-attempts")
	assertUnavailable(t, f, "failed_calls")
	if reason := findMeasurement(t, f, "failed_calls").Reason; !strings.Contains(reason, "1 of 3 failed tool results link to no recorded tool call") {
		t.Errorf("failed_calls reason = %q", reason)
	}
}

func TestClaudeRetryOverheadUsesTheIssuingSubagentResponse(t *testing.T) {
	// One response issued both attempts. Give it the same ID as a parent
	// response to verify that overhead looks up usage in the issuing log.
	run := rewriteLog(t, claudeSubagentsDir+"agent-a1.jsonl", `"id":"msg_s2"`, `"id":"msg_2"`)
	log := filepath.Join(t.TempDir(), filepath.Base(claudeSubagentsLog))
	copyFile(t, claudeSubagentsLog, log)
	installClaudeSubagent(t, log, "a1", run, "toolu_1")
	f := findFinding(t, overviewJSON(t, nil, log), "failed-attempts")
	assertMeasurement(t, f, "subsequent_attempts", 2, "derived")
	assertMeasurement(t, f, "retry_overhead_tokens", 521, "hypothesis")

	missingUsage := rewriteLog(t, run,
		`,"usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":500,"output_tokens":20,"output_tokens_details":{"thinking_tokens":0},"service_tier":"standard"}`, "")
	installClaudeSubagent(t, log, "a1", missingUsage, "toolu_1")
	f = findFinding(t, overviewJSON(t, nil, log), "failed-attempts")
	assertUnavailable(t, f, "retry_overhead_tokens")
	if reason := findMeasurement(t, f, "retry_overhead_tokens").Reason; !strings.Contains(reason, "1 of 1 responses") {
		t.Errorf("retry_overhead_tokens reason = %q", reason)
	}
}

func TestClaudeToolFindingsRequireSubagentLogCoverage(t *testing.T) {
	env, log := installClaudeLive(t, claudeLiveLog)
	installClaudeSubagent(t, log, "a1", claudeSubagentsDir+"agent-a1.jsonl", "toolu_9")

	listingLog := filepath.Join(t.TempDir(), filepath.Base(claudeSubagentsLog))
	copyFile(t, claudeSubagentsLog, listingLog)
	if err := os.WriteFile(strings.TrimSuffix(listingLog, ".jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, ref, reason string
		env               map[string]string
	}{
		{name: "unreadable", ref: claudeUnreadableSubLog, reason: "agent-b1.jsonl"},
		{name: "unplaceable", ref: "current", reason: "subagent run a1 cannot be placed", env: env},
		{name: "unlistable", ref: listingLog, reason: "subagent logs cannot be listed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := overviewJSON(t, tc.env, tc.ref)
			for _, check := range []struct{ finding, measurement string }{
				{"tool-activity", "tool_calls"},
				{"tool-activity", "failed_tool_items"},
				{"tool-activity", "subagent_tool_calls"},
				{"failed-attempts", "failed_calls"},
				{"failed-attempts", "retry_overhead_tokens"},
				{"next-step", "potential_savings_tokens"},
			} {
				f := findFinding(t, o, check.finding)
				assertUnavailable(t, f, check.measurement)
				if reason := findMeasurement(t, f, check.measurement).Reason; !strings.Contains(reason, tc.reason) {
					t.Errorf("%s reason = %q, want %q", check.measurement, reason, tc.reason)
				}
			}
		})
	}

	// The same readable run counts in the finished report without a spawn link.
	o := overviewJSON(t, nil, log)
	activity := findFinding(t, o, "tool-activity")
	assertMeasurement(t, activity, "subagent_tool_calls", 4, "derived")
	assertMeasurement(t, activity, "tool_calls", 9, "derived")
	assertMeasurement(t, activity, "failed_tool_items", 4, "derived")
	assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 4, "derived")
}
