package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// claudeRepeatedLog has one turn in which Read fails at lines 4 and 8 and
// Bash fails at lines 5, 9 and 13. msg_2 issues one subsequent attempt of
// each tool; msg_3 issues only Read's; msg_4 and msg_5 only Bash's.
const claudeRepeatedLog = "testdata/claude/repeated.jsonl"

// claudeNextStepLog has one 40s turn of 3500 tokens. AskUserQuestion
// (toolu_1, line 2) and Bash "make build" (toolu_2, line 4) each take 100ms.
// Bash "go test ./..." fails at toolu_3 and toolu_4; msg_4 (70 tokens, 2%)
// issued the subsequent attempt. Read's result (toolu_5, lines 10 and 11) grew
// the next response's input by 1050 tokens, carried by msg_7: 30% of tokens.
const claudeNextStepLog = "testdata/claude/next-step.jsonl"

// noCarriedContext rewrites claudeNextStepLog so msg_6 and msg_7 keep msg_5's
// input: no result adds carried context.
var noCarriedContext = []string{`"input_tokens":1110`, `"input_tokens":60`, `"input_tokens":1110`, `"input_tokens":60`}

func assertSuggestionKind(t *testing.T, f finding, kind string, share float64) {
	t.Helper()
	if got := findMeasurement(t, f, "suggestion_kind").Value; got != kind {
		t.Errorf("suggestion_kind = %v, want %q", got, kind)
	}
	assertMeasurement(t, f, "suggestion_share", share, "derived")
}

// assertNoFailureMeasurements checks that a slow call or carried result omits
// the failure group's suggestion measurements.
func assertNoFailureMeasurements(t *testing.T, f finding) {
	t.Helper()
	for _, m := range f.Measurements {
		switch m.Name {
		case "suggestion_signature", "suggestion_scope_kind", "suggestion_scope_id", "suggestion_failures":
			t.Errorf("unexpected %s for a %v suggestion", m.Name, findMeasurement(t, f, "suggestion_kind").Value)
		}
	}
}

// rewriteLog copies log to a temp file with each old string replaced by its
// new string, once.
func rewriteLog(t *testing.T, log string, oldNew ...string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for i := 0; i < len(oldNew); i += 2 {
		if !strings.Contains(s, oldNew[i]) {
			t.Fatalf("%s does not contain %q", log, oldNew[i])
		}
		s = strings.Replace(s, oldNew[i], oldNew[i+1], 1)
	}
	path := filepath.Join(t.TempDir(), filepath.Base(log))
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func failedResult(id string) string {
	return `"tool_use_id":"` + id + `","type":"tool_result","content":"sanitized output","is_error":true`
}

func deniedResult(id string) string {
	return `"tool_use_id":"` + id + `","type":"tool_result","content":"The user doesn't want to proceed with this tool use. The tool use was rejected.","is_error":true`
}

func errorResult(id, text string) string {
	return `"tool_use_id":"` + id + `","type":"tool_result","content":"` + text + `","is_error":true`
}

func bashCall(id, command string) string {
	return `"id":"` + id + `","name":"Bash","input":{"command":"` + command + `"}`
}

func assertSuggestion(t *testing.T, f finding, input, errText, scopeID string, failures float64) {
	t.Helper()
	assertScopedSuggestion(t, f, input, errText, "turn", scopeID, failures)
}

func assertScopedSuggestion(t *testing.T, f finding, input, errText, kind, scopeID string, failures float64) {
	t.Helper()
	sig, ok := findMeasurement(t, f, "suggestion_signature").Value.(map[string]any)
	if !ok || sig["input"] != input || sig["error"] != errText || len(sig) != 2 {
		t.Errorf("suggestion_signature = %v, want input %q error %q", sig, input, errText)
	}
	if got := findMeasurement(t, f, "suggestion_scope_kind").Value; got != kind {
		t.Errorf("suggestion_scope_kind = %v, want %q", got, kind)
	}
	if got := findMeasurement(t, f, "suggestion_scope_id").Value; got != scopeID {
		t.Errorf("suggestion_scope_id = %v, want %q", got, scopeID)
	}
	if got := findMeasurement(t, f, "suggestion_failures").Value; got != failures {
		t.Errorf("suggestion_failures = %v, want %v", got, failures)
	}
}

// assertDenialSuggestion checks the measurements of a selected denial group in
// the turn of claudeRepeatedLog.
func assertDenialSuggestion(t *testing.T, f finding, input, source string, failures, savings float64) {
	t.Helper()
	sig, ok := findMeasurement(t, f, "suggestion_signature").Value.(map[string]any)
	if !ok || sig["input"] != input || sig["denial_source"] != source || len(sig) != 2 {
		t.Errorf("suggestion_signature = %v, want input %q denial_source %q", sig, input, source)
	}
	if got := findMeasurement(t, f, "suggestion_scope_kind").Value; got != "turn" {
		t.Errorf("suggestion_scope_kind = %v, want turn", got)
	}
	if got := findMeasurement(t, f, "suggestion_scope_id").Value; got != "p1" {
		t.Errorf("suggestion_scope_id = %v, want p1", got)
	}
	if got := findMeasurement(t, f, "suggestion_failures").Value; got != failures {
		t.Errorf("suggestion_failures = %v, want %v", got, failures)
	}
	assertMeasurement(t, f, "potential_savings_tokens", savings, "hypothesis")
}

func TestClaudeNextStepSuggestsPreApprovingARepeatedlyDeniedTool(t *testing.T) {
	t.Run("file operation", func(t *testing.T) {
		// The user denies Read of a.go twice; Bash fails more often, as an
		// ordinary group of three.
		log := rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_1"), deniedResult("toolu_1"),
			failedResult("toolu_3"), deniedResult("toolu_3"))
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		want := `Pre-approve Read on "/work/example/a.go": the user denied it 2 times in one turn.` +
			" If that removes its subsequent attempts, a run might save the 3120 tokens of the responses that issued them; this is a hypothesis."
		if f.Summary != want {
			t.Errorf("summary = %q, want %q", f.Summary, want)
		}
		// msg_2 (120) and msg_3 (3000) issued Read's subsequent attempts.
		assertDenialSuggestion(t, f, "/work/example/a.go", "user", 2, 3120)
	})
	t.Run("command prefix", func(t *testing.T) {
		// The user denies "go test ./..." twice; Read fails twice alike.
		log := rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_2"), deniedResult("toolu_2"),
			failedResult("toolu_4"), deniedResult("toolu_4"))
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		if want := `Pre-approve Bash commands starting with "go test": the user denied them 2 times in one turn.`; !strings.HasPrefix(f.Summary, want) {
			t.Errorf("summary = %q, want prefix %q", f.Summary, want)
		}
		// msg_2 (120) and msg_4 (400) issued the denied calls' attempts.
		assertDenialSuggestion(t, f, "go test", "user", 2, 520)
		assertSuggestionKind(t, f, "denials", 520.0/3584)
	})
	t.Run("over a larger carried result", func(t *testing.T) {
		// The denials save 2% of tokens; Read's carried result holds 30%.
		log := rewriteLog(t, claudeNextStepLog,
			failedResult("toolu_3"), deniedResult("toolu_3"),
			failedResult("toolu_4"), deniedResult("toolu_4"))
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		if want := `Pre-approve Bash commands starting with "go test": the user denied them 2 times in one turn.`; !strings.HasPrefix(f.Summary, want) {
			t.Errorf("summary = %q, want prefix %q", f.Summary, want)
		}
		assertDenialSuggestion(t, f, "go test", "user", 2, 70)
		assertSuggestionKind(t, f, "denials", 0.02)
	})

	readCall := `"id":"toolu_%s","name":"Read","input":{"file_path":"/work/example/a.go"}`
	noInput := func(id string) []string {
		return []string{strings.Replace(readCall, "%s", id, 1), `"id":"toolu_` + id + `","name":"Read","input":{}`}
	}
	autoDenied := func(id string) string { return resultWithContent(id, autoModeDenialContent) }
	const checkBash = `Check why Bash fails: "go test" failed 3 times`
	const checkRead = `Check why Read fails: "/work/example/a.go" failed 2 times`
	for _, tc := range []struct {
		name, want string
		oldNew     []string
	}{
		{"missing input", checkBash, append(append([]string{
			failedResult("toolu_1"), deniedResult("toolu_1"),
			failedResult("toolu_3"), deniedResult("toolu_3")}, noInput("1")...), noInput("3")...)},
		{"different prefixes", checkRead, []string{
			failedResult("toolu_2"), deniedResult("toolu_2"),
			failedResult("toolu_4"), deniedResult("toolu_4"),
			bashCall("toolu_4", "go test ./..."), bashCall("toolu_4", "go vet ./...")}},
		{"different sources", checkRead, []string{
			failedResult("toolu_2"), deniedResult("toolu_2"),
			failedResult("toolu_4"), autoDenied("toolu_4")}},
		{"no qualifying group", "No suggestion: no tool failed at least twice with the same input and error in one turn,", []string{
			failedResult("toolu_1"), deniedResult("toolu_1"),
			failedResult("toolu_3"), autoDenied("toolu_3"),
			failedResult("toolu_2"), deniedResult("toolu_2"),
			failedResult("toolu_4"), autoDenied("toolu_4")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := findFinding(t, overviewJSON(t, nil, rewriteLog(t, claudeRepeatedLog, tc.oldNew...)), "next-step")
			if !strings.HasPrefix(f.Summary, tc.want) {
				t.Errorf("summary = %q, want prefix %q", f.Summary, tc.want)
			}
			for _, m := range f.Measurements {
				if sig, ok := m.Value.(map[string]any); ok && sig["denial_source"] != nil {
					t.Errorf("selected a denial group: %v", sig)
				}
			}
			if strings.HasPrefix(tc.want, "No suggestion") {
				assertUnavailable(t, f, "potential_savings_tokens")
			}
		})
	}
}

func TestClaudeNextStepCitesOnlyTheWinningDenialGroup(t *testing.T) {
	// The user denies Read twice and Bash three times in the turn.
	log := rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_1"), deniedResult("toolu_1"),
		failedResult("toolu_3"), deniedResult("toolu_3"),
		failedResult("toolu_2"), deniedResult("toolu_2"),
		failedResult("toolu_4"), deniedResult("toolu_4"),
		failedResult("toolu_6"), deniedResult("toolu_6"))
	f := findFinding(t, overviewJSON(t, nil, log), "next-step")
	if want := `Pre-approve Bash commands starting with "go test": the user denied them 3 times in one turn.`; !strings.HasPrefix(f.Summary, want) {
		t.Errorf("summary = %q, want prefix %q", f.Summary, want)
	}
	// msg_2 (120), msg_4 (400) and msg_5 (50) issued Bash's attempts; msg_3
	// (3000) issued only Read's.
	assertDenialSuggestion(t, f, "go test", "user", 3, 570)
	items := failureEvidenceJSON(t, log, "next-step")
	lines := make([]int, 0, len(items))
	for line := range items {
		lines = append(lines, line)
	}
	slices.Sort(lines)
	// Denied results at 5, 9 and 13; their attempts at 7, 12 and 14.
	if want := []int{5, 7, 9, 12, 13, 14}; !slices.Equal(lines, want) {
		t.Errorf("evidence lines = %v, want %v", lines, want)
	}
}

func TestClaudeNextStepChecksTheToolWithMostFailuresAndItsSavings(t *testing.T) {
	// Bash's 3 failed calls beat Read's 2 when they share a signature.
	f := findFinding(t, overviewJSON(t, nil, claudeRepeatedLog), "next-step")
	want := `Check why Bash fails: "go test" failed 3 times with "sanitized output" in one turn.` +
		" If that removes its subsequent attempts, a run might save the 570 tokens of the responses that issued them; this is a hypothesis."
	if f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	// msg_2 (120), msg_4 (400) and msg_5 (50) each count once; msg_3 issued
	// only Read's attempt.
	assertMeasurement(t, f, "potential_savings_tokens", 570, "hypothesis")
	turn := findMeasurement(t, f, "suggestion_scope_id").Value.(string)
	assertSuggestion(t, f, "go test", "sanitized output", turn, 3)

	t.Run("a more frequent tool whose failures do not match", func(t *testing.T) {
		// Bash fails three times with three errors; Read fails twice alike.
		log := rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_2"), errorResult("toolu_2", "error A"),
			failedResult("toolu_4"), errorResult("toolu_4", "error B"),
			failedResult("toolu_6"), errorResult("toolu_6", "error C"))
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		if !strings.HasPrefix(f.Summary, `Check why Read fails: "/work/example/a.go" failed 2 times with "sanitized output" in one turn.`) {
			t.Errorf("summary = %q", f.Summary)
		}
		// msg_2 (120) and msg_3 (3000) issued Read's subsequent attempts.
		assertMeasurement(t, f, "potential_savings_tokens", 3120, "hypothesis")
		assertSuggestion(t, f, "/work/example/a.go", "sanitized output", turn, 2)
	})

	t.Run("a group saving 1% with no rival at 5%", func(t *testing.T) {
		// msg_4, which issued the subsequent attempt, reports 35 of the
		// session's 3500 tokens; no result adds carried context.
		log := rewriteLog(t, claudeNextStepLog, append([]string{
			`"id":"toolu_4","name":"Bash","input":{"command":"go test ./..."}}],"stop_reason":"tool_use","usage":{"input_tokens":60,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":10`,
			`"id":"toolu_4","name":"Bash","input":{"command":"go test ./..."}}],"stop_reason":"tool_use","usage":{"input_tokens":30,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":5`,
			`"output_tokens":920`, `"output_tokens":3055`}, noCarriedContext...)...)
		o := overviewJSON(t, nil, log)
		assertMeasurement(t, findFinding(t, o, "token-usage"), "total_tokens", 3500, "derived")
		f := findFinding(t, o, "next-step")
		if want := `Check why Bash fails: "go test" failed 2 times with "sanitized output" in one turn.`; !strings.HasPrefix(f.Summary, want) {
			t.Errorf("summary = %q, want prefix %q", f.Summary, want)
		}
		assertMeasurement(t, f, "potential_savings_tokens", 35, "hypothesis")
		assertSuggestionKind(t, f, "failures", 0.01)
	})
}

func TestClaudeNextStepSuggestsTrimmingALargelyCarriedResult(t *testing.T) {
	// Read's carried result holds 30% of tokens; the Bash group saves 2%.
	f := findFinding(t, overviewJSON(t, nil, claudeNextStepLog), "next-step")
	want := `Trim the result of Read "/work/example/big.go": 1 later responses carried its context growth, 1050 tokens or 30% of session tokens.` +
		" If a smaller result avoids that, a run might save up to those 1050 tokens; this is a hypothesis."
	if f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	assertSuggestionKind(t, f, "carried_result", 0.3)
	assertMeasurement(t, f, "potential_savings_tokens", 1050, "hypothesis")
	assertNoFailureMeasurements(t, f)
	items := failureEvidenceJSON(t, claudeNextStepLog, "next-step")
	for line, detail := range map[int]string{
		10: "Read call toolu_5 (/work/example/big.go): call record; carried by 1 later responses (1050 tokens)",
		11: "Read call toolu_5 (/work/example/big.go): result record; carried by 1 later responses (1050 tokens)",
	} {
		if got := items[line]["detail"]; got != detail {
			t.Errorf("evidence line %d = %v, want %q", line, got, detail)
		}
	}
	if len(items) != 2 {
		t.Errorf("evidence = %v, want the call and result records", items)
	}
}

func TestClaudeNextStepSuggestsTheSlowestCallThatDoesNotWaitOnTheUser(t *testing.T) {
	// AskUserQuestion waits 17s on the user; Bash "make build" takes 16s, 40%
	// of the 40s of observed activity, beating the 30% carried result.
	log := rewriteLog(t, claudeNextStepLog,
		"09:00:01.100Z", "09:00:18.000Z",
		"09:00:19.100Z", "09:00:35.000Z")
	o := overviewJSON(t, nil, log)
	assertMeasurement(t, findFinding(t, o, "tool-hotspots"), "slowest_call_ms", 17000, "derived")
	f := findFinding(t, o, "next-step")
	want := `Look into the slowest call: Bash "make build" took 16s, 40% of observed activity; the duration includes any permission-prompt wait.`
	if f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	assertSuggestionKind(t, f, "slow_call", 0.4)
	assertUnavailable(t, f, "potential_savings_tokens")
	if got := findMeasurement(t, f, "potential_savings_tokens").Reason; got != "a slow call costs time, not tokens" {
		t.Errorf("savings reason = %q", got)
	}
	assertNoFailureMeasurements(t, f)
	items := failureEvidenceJSON(t, log, "next-step")
	if len(items) != 2 || items[4] == nil || items[5] == nil {
		t.Errorf("evidence = %v, want the call (line 4) and result (line 5) records", items)
	}
}

func TestClaudeNextStepRanksTheGroupWhenOtherCandidatesAreUnavailable(t *testing.T) {
	// Every result is stamped 200ms before its call, so no call is timed, and
	// no result adds carried context.
	oldNew := slices.Clone(noCarriedContext)
	for _, s := range []string{"01", "19", "36", "37", "38", "39"} {
		before, _ := strconv.Atoi(s)
		oldNew = append(oldNew, "09:00:"+s+".100Z", fmt.Sprintf("09:00:%02d.900Z", before-1))
	}
	o := overviewJSON(t, nil, rewriteLog(t, claudeNextStepLog, oldNew...))
	hotspots := findFinding(t, o, "tool-hotspots")
	assertUnavailable(t, hotspots, "slowest_call_ms")
	assertUnavailable(t, hotspots, "largest_carried_tokens")
	f := findFinding(t, o, "next-step")
	if want := `Check why Bash fails: "go test" failed 2 times`; !strings.HasPrefix(f.Summary, want) {
		t.Errorf("summary = %q, want prefix %q", f.Summary, want)
	}
	if got := findMeasurement(t, f, "suggestion_kind").Value; got != "failures" {
		t.Errorf("suggestion_kind = %v, want failures", got)
	}
}

func TestClaudeNextStepBreaksTiesByFirstFailure(t *testing.T) {
	// With toolu_6 succeeding, Bash and Read both fail twice; Read failed
	// first, at line 4.
	log := rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_6"), strings.Replace(failedResult("toolu_6"), "true", "false", 1))
	f := findFinding(t, overviewJSON(t, nil, log), "next-step")
	if !strings.HasPrefix(f.Summary, `Check why Read fails: "/work/example/a.go" failed 2 times`) {
		t.Errorf("summary = %q", f.Summary)
	}
	// msg_2 (120) and msg_3 (3000) issued Read's subsequent attempts.
	assertMeasurement(t, f, "potential_savings_tokens", 3120, "hypothesis")

	t.Run("equal signatures of one tool", func(t *testing.T) {
		// Bash fails with error A at lines 5 and 9 and error B at lines 13
		// and 14; Read fails at lines 8 and 12 only after toolu_1 succeeds.
		log := rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_1"), strings.Replace(failedResult("toolu_1"), "true", "false", 1),
			failedResult("toolu_2"), errorResult("toolu_2", "error A"),
			failedResult("toolu_4"), errorResult("toolu_4", "error A"),
			failedResult("toolu_6"), errorResult("toolu_6", "error B"),
			`"tool_use_id":"toolu_7","type":"tool_result","content":"sanitized output","is_error":false`,
			errorResult("toolu_7", "error B"))
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		if !strings.HasPrefix(f.Summary, `Check why Bash fails: "go test" failed 2 times with "error A" in one turn.`) {
			t.Errorf("summary = %q", f.Summary)
		}
	})
}

func TestClaudeNextStepGroupsShellFailuresByTheCommandAfterPrefixes(t *testing.T) {
	// toolu_1 succeeds, so Read fails once; Bash fails at toolu_2, toolu_4
	// and toolu_6 with "sanitized output", and toolu_6 runs another command.
	commands := func(first, second string) string {
		return rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_1"), strings.Replace(failedResult("toolu_1"), "true", "false", 1),
			bashCall("toolu_2", "go test ./..."), bashCall("toolu_2", first),
			bashCall("toolu_4", "go test ./..."), bashCall("toolu_4", second),
			bashCall("toolu_6", "go test ./..."), bashCall("toolu_6", "go vet ./..."))
	}
	for name, tc := range map[string]struct{ first, second, input string }{
		"cd semicolon and cd and":  {"cd /x; make build", "cd /x && make build", "make build"},
		"spaced semicolon":         {"cd /x ; make build", "make build", "make build"},
		"attached and":             {"cd /x&& make build", "make build", "make build"},
		"assignments":              {"CGO_ENABLED=0 go build ./...", "cd /x && CGO_ENABLED=0 go build ./...", "go build"},
		"several prefixes":         {"cd /x; A=1 B=2 go build", "cd /y && cd z && go build", "go build"},
		"only a cd":                {"cd /x", "cd /x", "cd /x"},
		"only assignments":         {"A=1 B=2", "A=1 B=2", "A=1 B=2"},
		"cd and nothing after":     {"cd /x;", "cd /x;", "cd /x;"},
		"cd without a separator":   {"cd /x make build", "cd /x make build", "cd /x"},
		"assignment-like argument": {"make A=1", "make A=1", "make A=1"},
	} {
		t.Run(name, func(t *testing.T) {
			f := findFinding(t, overviewJSON(t, nil, commands(tc.first, tc.second)), "next-step")
			if want := `Check why Bash fails: "` + tc.input + `" failed 2 times with "sanitized output" in one turn.`; !strings.HasPrefix(f.Summary, want) {
				t.Errorf("summary = %q, want prefix %q", f.Summary, want)
			}
			assertSuggestion(t, f, tc.input, "sanitized output", "p1", 2)
		})
	}

	t.Run("denials", func(t *testing.T) {
		// The user denies make build behind two cd prefixes.
		log := rewriteLog(t, claudeRepeatedLog,
			bashCall("toolu_2", "go test ./..."), bashCall("toolu_2", "cd /a && make build"),
			bashCall("toolu_4", "go test ./..."), bashCall("toolu_4", "cd /b; make build"),
			failedResult("toolu_2"), deniedResult("toolu_2"),
			failedResult("toolu_4"), deniedResult("toolu_4"))
		f := findFinding(t, overviewJSON(t, nil, log), "next-step")
		if want := `Pre-approve Bash commands starting with "make build": the user denied them 2 times in one turn.`; !strings.HasPrefix(f.Summary, want) {
			t.Errorf("summary = %q, want prefix %q", f.Summary, want)
		}
		// msg_2 (120) and msg_4 (400) issued the denied calls' attempts.
		assertDenialSuggestion(t, f, "make build", "user", 2, 520)
	})
}

func TestCodexNextStepGroupsByTheCommandAfterACdPrefix(t *testing.T) {
	// call_1 fails "go test ./..." with FAIL; call_4 fails "go test -run X"
	// behind a cd prefix with the same error.
	log := rewriteLog(t, codexFailuresLog,
		`{\"cmd\":17}`, `{\"cmd\":\"cd /x && go test -run X\"}`, "command not found", "FAIL")
	f := findFinding(t, overviewJSON(t, nil, log), "next-step")
	if want := `Check why exec_command fails: "go test" failed 2 times with "FAIL" in one turn.`; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	assertScopedSuggestion(t, f, "go test", "FAIL", "turn", "turn-1", 2)
}

func TestCodexNextStepSuggestsWithoutSavingsForUnlinkedCalls(t *testing.T) {
	// call_1 fails "go test ./..." with FAIL. call_4 records no command
	// (line 10) and fails with "command not found" (line 11).
	const (
		noCommand = `{\"cmd\":17}`
		command   = `{\"cmd\":\"go test -run X\"}`
		output    = `Process exited with code 127\nOriginal token count: 5\nOutput:\ncommand not found`
	)
	matching := rewriteLog(t, codexFailuresLog, noCommand, command, "command not found", "FAIL")
	f := findFinding(t, overviewJSON(t, nil, matching), "next-step")
	if want := `Check why exec_command fails: "go test" failed 2 times with "FAIL" in one turn.`; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	// Codex records no response per call, so savings stay unavailable.
	assertUnavailable(t, f, "potential_savings_tokens")
	assertScopedSuggestion(t, f, "go test", "FAIL", "turn", "turn-1", 2)
	if len(f.Measurements) != 7 {
		t.Errorf("measurements = %+v, want savings and six suggestion measurements", f.Measurements)
	}
	if got := findMeasurement(t, f, "suggestion_kind").Value; got != "failures" {
		t.Errorf("suggestion_kind = %v, want failures", got)
	}
	// The group's share cannot be computed without its savings.
	share := findMeasurement(t, f, "suggestion_share")
	if share.Basis != "unavailable" || share.Reason != findMeasurement(t, f, "potential_savings_tokens").Reason {
		t.Errorf("suggestion_share = %+v, want unavailable with the savings reason", share)
	}

	for name, log := range map[string]string{
		"missing command":    rewriteLog(t, codexFailuresLog, "command not found", "FAIL"),
		"missing diagnostic": rewriteLog(t, codexFailuresLog, noCommand, command, output, "Process exited with code 127"),
	} {
		t.Run(name, func(t *testing.T) {
			f := findFinding(t, overviewJSON(t, nil, log), "next-step")
			const reason = "no tool failed at least twice with the same input and error in one turn"
			if f.Summary != "No suggestion: "+reason+"." {
				t.Errorf("summary = %q", f.Summary)
			}
			assertUnavailable(t, f, "potential_savings_tokens")
			if got := findMeasurement(t, f, "potential_savings_tokens").Reason; got != reason {
				t.Errorf("reason = %q, want %q", got, reason)
			}
		})
	}
}

func TestNextStepMakesNoSuggestionWithoutRepeatedFailure(t *testing.T) {
	// No two failures share an error; the slowest call (600ms) and largest
	// carried result (24 tokens) stay under 5%.
	f := findFinding(t, overviewJSON(t, nil, rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_1"), errorResult("toolu_1", "error A"),
		failedResult("toolu_3"), errorResult("toolu_3", "error B"),
		failedResult("toolu_2"), errorResult("toolu_2", "error C"),
		failedResult("toolu_4"), errorResult("toolu_4", "error D"))), "next-step")
	const reason = "no tool failed at least twice with the same input and error in one turn," +
		" no carried result reached 5% of session tokens and no slow call reached 5% of observed activity"
	if f.Summary != "No suggestion: "+reason+"." {
		t.Errorf("summary = %q", f.Summary)
	}
	assertUnavailable(t, f, "potential_savings_tokens")
	if got := findMeasurement(t, f, "potential_savings_tokens").Reason; got != reason {
		t.Errorf("reason = %q, want %q", got, reason)
	}
	for _, m := range f.Measurements {
		if m.Name == "suggestion_kind" || m.Name == "suggestion_share" {
			t.Errorf("unexpected %s with no suggestion", m.Name)
		}
	}

	noInput := func(id, tool string) string {
		return `"id":"` + id + `","name":"` + tool + `","input":{}`
	}
	withInput := func(id string) string {
		return `"id":"` + id + `","name":"Read","input":{"file_path":"/work/example/a.go"}`
	}
	for name, log := range map[string]string{
		"mixed errors": rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_1"), errorResult("toolu_1", "error A"),
			failedResult("toolu_2"), errorResult("toolu_2", "error A"),
			failedResult("toolu_3"), errorResult("toolu_3", "error B"),
			failedResult("toolu_4"), errorResult("toolu_4", "error B"),
			failedResult("toolu_6"), errorResult("toolu_6", "error C")),
		"missing input": rewriteLog(t, claudeRepeatedLog,
			withInput("toolu_1"), noInput("toolu_1", "Read"),
			withInput("toolu_3"), noInput("toolu_3", "Read"),
			bashCall("toolu_2", "go test ./..."), noInput("toolu_2", "Bash"),
			bashCall("toolu_4", "go test ./..."), noInput("toolu_4", "Bash"),
			bashCall("toolu_6", "go test ./..."), noInput("toolu_6", "Bash")),
		"empty output": rewriteLog(t, claudeRepeatedLog,
			failedResult("toolu_1"), errorResult("toolu_1", "Exit code 2"),
			failedResult("toolu_3"), errorResult("toolu_3", "Exit code 2"),
			failedResult("toolu_2"), errorResult("toolu_2", "Exit code 2"),
			failedResult("toolu_4"), errorResult("toolu_4", "Exit code 2"),
			failedResult("toolu_6"), errorResult("toolu_6", "Exit code 2")),
	} {
		t.Run(name, func(t *testing.T) {
			f := findFinding(t, overviewJSON(t, nil, log), "next-step")
			if !strings.HasPrefix(f.Summary, "No suggestion: ") {
				t.Errorf("summary = %q", f.Summary)
			}
			assertUnavailable(t, f, "potential_savings_tokens")
			if len(f.Measurements) != 1 {
				t.Errorf("measurements = %+v, want only unavailable savings", f.Measurements)
			}
		})
	}
}

func TestClaudeNextStepIgnoresExpectedExitTriggers(t *testing.T) {
	success := func(id string) string {
		return strings.Replace(failedResult(id), "true", "false", 1)
	}
	expected := func(id string) string {
		return strings.Replace(failedResult(id), "sanitized output", `Exit code 1\n \t`, 1)
	}
	withCommand := func(id string) string {
		return `"id":"` + id + `","name":"Bash","input":{"command":"grep needle file"}`
	}
	noCommand := func(id string) string {
		return `"id":"` + id + `","name":"Bash","input":{"command":"go test ./..."}`
	}

	base := rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_1"), success("toolu_1"),
		failedResult("toolu_3"), success("toolu_3"))
	onlyExpected := rewriteLog(t, base,
		noCommand("toolu_2"), withCommand("toolu_2"), failedResult("toolu_2"), expected("toolu_2"),
		noCommand("toolu_4"), withCommand("toolu_4"), failedResult("toolu_4"), expected("toolu_4"),
		noCommand("toolu_6"), withCommand("toolu_6"), failedResult("toolu_6"), expected("toolu_6"))
	f := findFinding(t, overviewJSON(t, nil, onlyExpected), "next-step")
	if !strings.HasPrefix(f.Summary, "No suggestion: ") {
		t.Errorf("expected exits alone produced a suggestion: %q", f.Summary)
	}
	assertUnavailable(t, f, "potential_savings_tokens")
	if items := failureEvidenceJSON(t, onlyExpected, "next-step"); len(items) != 0 {
		t.Errorf("expected no evidence for expected exits alone, got %+v", items)
	}

	baseline := rewriteLog(t, base, failedResult("toolu_6"), success("toolu_6"))
	mixed := rewriteLog(t, base,
		noCommand("toolu_6"), withCommand("toolu_6"), failedResult("toolu_6"), expected("toolu_6"))
	want := findFinding(t, overviewJSON(t, nil, baseline), "next-step")
	got := findFinding(t, overviewJSON(t, nil, mixed), "next-step")
	if got.Summary != want.Summary || !reflect.DeepEqual(got.Measurements, want.Measurements) {
		t.Errorf("mixed suggestion = %q %+v, want %q %+v", got.Summary, got.Measurements, want.Summary, want.Measurements)
	}
	assertMeasurement(t, want, "potential_savings_tokens", 520, "hypothesis")
	assertMeasurement(t, got, "suggestion_failures", 2, "derived")

	evidence := func(log string) map[int]map[string]any {
		items := failureEvidenceJSON(t, log, "next-step")
		for _, item := range items {
			item["log"] = filepath.Base(item["log"].(string))
		}
		return items
	}
	if got, want := evidence(mixed), evidence(baseline); !reflect.DeepEqual(got, want) {
		t.Errorf("mixed evidence = %+v, want %+v", got, want)
	}
}

func TestNextStepIsUnavailableWithoutFailedAttempts(t *testing.T) {
	// A failed item links to neither of two calls awaiting output.
	f := findFinding(t, overviewJSON(t, nil, "testdata/codex/parallel-failure.jsonl"), "next-step")
	if !strings.HasPrefix(f.Summary, "Next step is unavailable: ") {
		t.Errorf("summary = %q", f.Summary)
	}
	assertUnavailable(t, f, "potential_savings_tokens")
}

func TestClaudeNextStepEvidenceListsOnlyTheChosenTool(t *testing.T) {
	r := run(t, nil, "evidence", "--json", claudeRepeatedLog, "next-step")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	// Bash failures at lines 5, 9, 13 and attempts at 7, 12, 14; none of
	// Read's records (lines 2, 4, 6, 8, 10).
	want := []int{5, 7, 9, 12, 13, 14}
	var got []int
	for _, it := range e.Evidence {
		got = append(got, it.Line)
		if strings.Contains(it.Detail, "Read") {
			t.Errorf("evidence names Read: %+v", it)
		}
	}
	if !equalInts(got, want) {
		t.Errorf("evidence lines = %v, want %v", got, want)
	}

	// A second Bash signature at line 13 is excluded: the group is the
	// failures at lines 5 and 9 and their attempts at lines 7 and 12. Read's
	// errors differ.
	log := rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_1"), errorResult("toolu_1", "read error"),
		failedResult("toolu_6"), errorResult("toolu_6", "other error"))
	r = run(t, nil, "evidence", "--json", log, "next-step")
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	got = nil
	for _, it := range e.Evidence {
		got = append(got, it.Line)
	}
	if want := []int{5, 7, 9, 12}; !equalInts(got, want) {
		t.Errorf("evidence lines = %v, want %v", got, want)
	}
}
