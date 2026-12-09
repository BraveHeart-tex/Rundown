package cli_test

import (
	"strings"
	"testing"
)

const autoModeDenialContent = `" \nPermission for this action was denied by the Claude Code auto mode classifier. Action denied."`

var claudeDenialCases = []struct {
	source  string
	content string
}{
	{"user", `"The user doesn't want to proceed with this tool use. Tool use rejected."`},
	{"auto_mode", autoModeDenialContent},
	{"safety_check", `[{"type":"text","text":"\tPermission for this command was denied by a built-in Claude Code safety check. Command denied."}]`},
	{"auto_mode_no_verdict", `"The server-side auto mode classifier gave no verdict. Action refused."`},
}

func TestClaudeOverviewClassifiesPermissionDenials(t *testing.T) {
	for _, tc := range claudeDenialCases {
		t.Run(tc.source, func(t *testing.T) {
			log := rewriteLog(t, claudeRepeatedLog, failedResult("toolu_1"),
				resultWithContent("toolu_1", tc.content))
			f := findFinding(t, overviewJSON(t, nil, log), "failed-attempts")
			assertMeasurement(t, f, "permission_denials", 1, "recorded")
			assertMeasurement(t, f, "permission_retries", 1, "derived")
		})
	}

	denied := resultWithContent("toolu_1", autoModeDenialContent)
	for _, tc := range []struct {
		name   string
		result string
	}{
		{"ordinary_failure", strings.Replace(denied, "Permission for", `Exit code 1\n\nPermission for`, 1)},
		{"successful_result", strings.Replace(denied, `"is_error":true`, `"is_error":false`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := rewriteLog(t, claudeRepeatedLog, failedResult("toolu_1"), tc.result)
			f := findFinding(t, overviewJSON(t, nil, log), "failed-attempts")
			assertMeasurement(t, f, "permission_denials", 0, "recorded")
			assertMeasurement(t, f, "permission_retries", 0, "derived")
		})
	}
}

func TestClaudeOverviewIsUnavailableWithAnUnlinkedPermissionDenial(t *testing.T) {
	result := resultWithContent("call_missing", autoModeDenialContent)
	log := rewriteLog(t, claudeRepeatedLog, failedResult("toolu_1"), result)
	o := overviewJSON(t, nil, log)
	const want = "1 of 5 failed tool results link to no recorded tool call"
	for _, metric := range []string{"failed_calls", "permission_denials", "permission_retries"} {
		f := findFinding(t, o, "failed-attempts")
		assertUnavailable(t, f, metric)
		if got := findMeasurement(t, f, metric).Reason; got != want {
			t.Errorf("%s reason = %q, want %q", metric, got, want)
		}
	}
	f := findFinding(t, o, "next-step")
	if got := f.Summary; got != "Next step is unavailable: "+want+"." {
		t.Errorf("next-step summary = %q", got)
	}
}

func TestClaudeDenialSourceEvidence(t *testing.T) {
	for _, tc := range claudeDenialCases {
		t.Run(tc.source, func(t *testing.T) {
			log := rewriteLog(t, claudeRepeatedLog, failedResult("toolu_2"), resultWithContent("toolu_2", tc.content))
			t.Run("failed-attempts", func(t *testing.T) {
				items := failureEvidenceJSON(t, log, "failed-attempts")
				if got := items[5]["denial_source"]; got != tc.source {
					t.Errorf("denied result denial_source = %v, want %q", got, tc.source)
				}
				for _, line := range []int{7, 9} {
					if item := items[line]; item == nil {
						t.Fatalf("missing evidence at line %d", line)
					} else if got, present := item["denial_source"]; present {
						t.Errorf("line %d has unexpected denial_source = %v", line, got)
					}
				}
			})
			t.Run("next-step", func(t *testing.T) {
				// The denial is not an ordinary failure: Bash has two left, tied
				// with Read, which failed first.
				items := failureEvidenceJSON(t, log, "next-step")
				if items[5] != nil || items[4] == nil {
					t.Errorf("evidence lines = %v, want Read's failure at line 4 and not the denial at line 5", len(items))
				}
				for line, item := range items {
					if got, present := item["denial_source"]; present {
						t.Errorf("line %d has unexpected denial_source = %v", line, got)
					}
				}
			})
		})
	}
}

func TestClaudeNextStepSuggestsPreApprovingAfterAutoModeDenials(t *testing.T) {
	for _, tc := range claudeDenialCases[1:] {
		t.Run(tc.source, func(t *testing.T) {
			log := rewriteLog(t, claudeRepeatedLog,
				failedResult("toolu_1"), resultWithContent("toolu_1", tc.content),
				failedResult("toolu_3"), resultWithContent("toolu_3", tc.content))
			f := findFinding(t, overviewJSON(t, nil, log), "next-step")
			want := `Review the recorded refusals of Read on "/work/example/a.go": refusal source ` + tc.source + " refused it 2 times in one turn."
			if !strings.HasPrefix(f.Summary, want) {
				t.Errorf("summary = %q, want prefix %q", f.Summary, want)
			}
			if strings.Contains(f.Summary, "re-approve") {
				t.Errorf("summary suggests pre-approval: %q", f.Summary)
			}
			assertDenialSuggestion(t, f, "/work/example/a.go", tc.source, 2, 3120)
		})
	}
}

func resultWithContent(id, content string) string {
	return strings.Replace(failedResult(id), `"sanitized output"`, content, 1)
}
