package cli_test

import (
	"os"
	"path/filepath"
	"slices"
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
	// The fixture's calls record no input, so none has a failure signature;
	// the Agent call, spanning its run, is the slowest call.
	next := findFinding(t, o, "next-step")
	if want := "Look into the slowest call: Agent took 28s, 84.8% of observed activity;"; !strings.HasPrefix(next.Summary, want) {
		t.Errorf("next step = %q, want prefix %q", next.Summary, want)
	}
	if got := findMeasurement(t, next, "suggestion_kind").Value; got != "slow_call" {
		t.Errorf("suggestion_kind = %v, want slow_call", got)
	}

	t.Run("matching failures in one run", func(t *testing.T) {
		// The main thread's usage is complete, so the failure group has a token
		// share to outrank the slow call with.
		log := subagentSession(t, map[string][]string{"main": slices.Concat(quickAgent, completeParent), "a1": {
			`"id":"toolu_s1","name":"Bash","input":{}`, `"id":"toolu_s1","name":"Bash","input":{"command":"go test ./..."}`,
			`"id":"toolu_retry","name":"Bash","input":{}`, `"id":"toolu_retry","name":"Bash","input":{"command":"go test -run X"}`,
			`"tool_use_id":"toolu_retry","is_error":true,"content":"sanitized retry error"`, `"tool_use_id":"toolu_retry","is_error":true,"content":"sanitized Bash error"`,
		}})
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		if !strings.HasPrefix(f.Summary, `Check why Bash fails: "go test" failed 2 times with "sanitized Bash error" in one subagent run.`) {
			t.Errorf("summary = %q", f.Summary)
		}
		assertScopedSuggestion(t, f, "go test", "sanitized Bash error", "subagent_run", "a1", 2)
		// Only the group's Bash failures and their attempt; a1's Read failure
		// shares line 4 but not the signature.
		want := []string{
			"Bash call toolu_s1 failed; subsequent attempt toolu_retry at line 5",
			"subsequent attempt toolu_retry to Bash",
			"Bash call toolu_retry failed; no subsequent attempt in its subagent run",
		}
		e := evidenceJSON(t, log, "next-step")
		if len(e.Evidence) != len(want) {
			t.Fatalf("evidence = %+v, want %d items", e.Evidence, len(want))
		}
		for i, item := range e.Evidence {
			if !strings.HasSuffix(item.Log, "agent-a1.jsonl") || !strings.HasPrefix(item.Detail, want[i]) {
				t.Errorf("evidence[%d] = %+v, want %q", i, item, want[i])
			}
		}
	})

	t.Run("matching failures across runs", func(t *testing.T) {
		read := func() []string {
			return []string{`"id":"toolu_read","name":"Read","input":{}`, `"id":"toolu_read","name":"Read","input":{"file_path":"/work/example/a.go"}`}
		}
		log := subagentSession(t, map[string][]string{"main": quickAgent, "a1": read(), "a2": read()})
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		// With no group across runs, a2's 2s Read is the slowest call.
		if want := `Look into the slowest call: Read "/work/example/a.go" in subagent run a2 took 2s,`; !strings.HasPrefix(f.Summary, want) {
			t.Errorf("summary = %q, want prefix %q", f.Summary, want)
		}
		if got := findMeasurement(t, f, "suggestion_kind").Value; got != "slow_call" {
			t.Errorf("suggestion_kind = %v, want slow_call", got)
		}
	})
}

// quickAgent rewrites the subagents fixture's Agent result to arrive 500ms
// after its call, so the Agent call is no slow-call candidate.
var quickAgent = []string{`"timestamp":"2026-11-03T09:00:30.000Z"`, `"timestamp":"2026-11-03T09:00:02.500Z"`}

// subagentSession copies the subagents fixture to a temp directory, applying
// each run's old/new rewrites to its log, and the "main" rewrites to the main
// log, and returns the main log's path.
func subagentSession(t *testing.T, rewrites map[string][]string) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), filepath.Base(claudeSubagentsLog))
	from := claudeSubagentsLog
	if r := rewrites["main"]; len(r) > 0 {
		from = rewriteLog(t, from, r...)
	}
	copyFile(t, from, log)
	dir := filepath.Join(strings.TrimSuffix(log, ".jsonl"), "subagents")
	for _, name := range []string{"agent-a1.jsonl", "agent-a1.meta.json", "agent-a2.jsonl"} {
		from := claudeSubagentsDir + name
		if r := rewrites[strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".jsonl")]; len(r) > 0 {
			from = rewriteLog(t, from, r...)
		}
		copyFile(t, from, filepath.Join(dir, name))
	}
	return log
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
	if reason := findMeasurement(t, f, "retry_overhead_tokens").Reason; reason != "subagent run a1: no record of the response reports usage" {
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
