package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// claudeRepeatedLog has one turn in which Read fails at lines 4 and 8 and
// Bash fails at lines 5, 9 and 13. msg_2 issues one subsequent attempt of
// each tool; msg_3 issues only Read's; msg_4 and msg_5 only Bash's.
const claudeRepeatedLog = "testdata/claude/repeated.jsonl"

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

func TestClaudeNextStepSuggestsPreApprovingARepeatedlyDeniedTool(t *testing.T) {
	// Read is denied twice in the turn; Bash fails more often but is never
	// denied.
	log := rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_1"), deniedResult("toolu_1"),
		failedResult("toolu_3"), deniedResult("toolu_3"))
	f := findFinding(t, overviewJSON(t, nil, log), "next-step")
	if !strings.HasPrefix(f.Summary, "Pre-approve Read: it was denied at least twice in one turn.") {
		t.Errorf("summary = %q", f.Summary)
	}
}

func TestClaudeNextStepChecksTheToolWithMostFailuresAndItsSavings(t *testing.T) {
	// Bash's 3 failed calls beat Read's 2, though Read failed first.
	f := findFinding(t, overviewJSON(t, nil, claudeRepeatedLog), "next-step")
	want := "Check why Bash fails: it failed 3 times, at least twice in one turn." +
		" If that removes its subsequent attempts, a run might save the 570 tokens of the responses that issued them; this is a hypothesis."
	if f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	// msg_2 (120), msg_4 (400) and msg_5 (50) each count once; msg_3 issued
	// only Read's attempt.
	assertMeasurement(t, f, "potential_savings_tokens", 570, "hypothesis")
}

func TestClaudeNextStepBreaksTiesByFirstFailure(t *testing.T) {
	// With toolu_6 succeeding, Bash and Read both fail twice; Read failed
	// first, at line 4.
	log := rewriteLog(t, claudeRepeatedLog,
		failedResult("toolu_6"), strings.Replace(failedResult("toolu_6"), "true", "false", 1))
	f := findFinding(t, overviewJSON(t, nil, log), "next-step")
	if !strings.HasPrefix(f.Summary, "Check why Read fails: it failed 2 times") {
		t.Errorf("summary = %q", f.Summary)
	}
	// msg_2 (120) and msg_3 (3000) issued Read's subsequent attempts.
	assertMeasurement(t, f, "potential_savings_tokens", 3120, "hypothesis")
}

func TestCodexNextStepSuggestsWithoutSavingsForUnlinkedCalls(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexFailuresLog), "next-step")
	if !strings.HasPrefix(f.Summary, "Check why exec_command fails: it failed 2 times, at least twice in one turn.") {
		t.Errorf("summary = %q", f.Summary)
	}
	assertUnavailable(t, f, "potential_savings_tokens")
}

func TestNextStepMakesNoSuggestionWithoutRepeatedFailure(t *testing.T) {
	// The one failed Bash call is the only failure.
	f := findFinding(t, overviewJSON(t, nil, claudeFinishedLog), "next-step")
	if f.Summary != "No suggestion: no tool failed at least twice in one turn." {
		t.Errorf("summary = %q", f.Summary)
	}
	assertUnavailable(t, f, "potential_savings_tokens")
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
		return `"id":"` + id + `","name":"Bash","input":{}`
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
}
