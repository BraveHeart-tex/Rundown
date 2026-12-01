package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeBashFailureEvidence(t *testing.T) {
	for _, finding := range []string{"failed-attempts", "next-step"} {
		t.Run(finding, func(t *testing.T) {
			items := failureEvidenceJSON(t, claudeFailuresLog, finding)
			assertFailureFields(t, items[3], map[string]any{
				"error": "undefined: Foo", "exit_code": float64(2), "input": "go vet ./...",
			})
			assertFailureFields(t, items[4], nil)
		})
	}
}

const claudeFailureInputsLog = "testdata/claude/failure-inputs.jsonl"

func TestClaudeFailureEvidenceRecognizesEmptyOutput(t *testing.T) {
	items := failureEvidenceJSON(t, claudeFailuresLog, "failed-attempts")
	assertFailureFields(t, items[5], map[string]any{
		"exit_code": float64(1), "output_empty": true, "input": "Bash",
	})
}

func TestClaudeFailureEvidenceSummarizesInputs(t *testing.T) {
	items := failureEvidenceJSON(t, claudeFailureInputsLog, "failed-attempts")
	assertFailureFields(t, items[3], map[string]any{
		"error": "File missing: /work/example/main.go", "input": "/work/example/main.go",
	})
	assertFailureFields(t, items[5], map[string]any{
		"error": "Exit code unavailable", "input": "WebFetch",
	})
}

func TestClaudeFailureEvidenceCapsAndRedactsText(t *testing.T) {
	home := "/fictional/" + strings.Repeat("h", 170)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	fixture, err := os.ReadFile(claudeFailureInputsLog)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "failure.jsonl")
	log := strings.ReplaceAll(string(fixture), "/work/example/main.go", home+"/"+strings.Repeat("界", 165))
	if err := os.WriteFile(path, []byte(log), 0600); err != nil {
		t.Fatal(err)
	}

	items := failureEvidenceJSON(t, path, "failed-attempts")
	assertFailureFields(t, items[3], map[string]any{
		"error": "File missing: ~/" + strings.Repeat("界", 143) + "…",
		"input": "~/" + strings.Repeat("界", 157) + "…",
	})
}

func failureEvidenceJSON(t *testing.T, log, finding string) map[int]map[string]any {
	t.Helper()
	r := run(t, nil, "evidence", "--json", log, finding)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	return evidenceItemsByLine(t, r.stdout)
}

func evidenceItemsByLine(t *testing.T, stdout string) map[int]map[string]any {
	t.Helper()
	var e struct {
		Evidence []map[string]any `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v", err)
	}
	items := make(map[int]map[string]any, len(e.Evidence))
	for _, item := range e.Evidence {
		line, ok := item["line"].(float64)
		if !ok {
			t.Fatalf("missing numeric evidence line in %v", item)
		}
		items[int(line)] = item
	}
	return items
}

func assertFailureFields(t *testing.T, item, want map[string]any) {
	t.Helper()
	if item == nil {
		t.Fatal("missing evidence item")
	}
	for _, key := range []string{"error", "exit_code", "output_empty", "input"} {
		got, present := item[key]
		value, expected := want[key]
		if present != expected || got != value {
			t.Errorf("%s = %v (present: %t), want %v (present: %t)", key, got, present, value, expected)
		}
	}
}
