package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

type evidenceResult struct {
	SessionID string  `json:"session_id"`
	Finding   finding `json:"finding"`
	Evidence  []struct {
		Log       string `json:"log"`
		Line      int    `json:"line"`
		Timestamp string `json:"timestamp"`
		Record    string `json:"record"`
		Detail    string `json:"detail"`
	} `json:"evidence"`
}

func TestEvidenceReturnsSourceRecordsForOneFinding(t *testing.T) {
	r := run(t, nil, "evidence", "--json", finishedLog, "token-usage")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if e.SessionID != "01a20000-0000-7000-8000-000000000001" || e.Finding.ID != "token-usage" {
		t.Errorf("result = %+v", e)
	}
	var lines []int
	for _, item := range e.Evidence {
		if item.Log != finishedLog || item.Detail == "" || item.Record == "" {
			t.Errorf("evidence item = %+v", item)
		}
		lines = append(lines, item.Line)
	}
	// Three per-response records and the latest cumulative total.
	if want := []int{5, 10, 21, 22}; !equalInts(lines, want) {
		t.Errorf("evidence lines = %v, want %v", lines, want)
	}
	if e.Evidence[3].Record != "event_msg:token_count" || e.Evidence[3].Timestamp != "2026-11-01T10:05:19.01Z" {
		t.Errorf("cumulative evidence = %+v", e.Evidence[3])
	}
}

func TestEvidenceTextShowsTheSameRecords(t *testing.T) {
	r := run(t, nil, "evidence", finishedLog, "tool-activity")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	for _, want := range []string{
		"Tool activity",
		finishedLog + ":7",
		finishedLog + ":8",
		"CommandExecution recorded status failed",
		finishedLog + ":19",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, r.stdout)
		}
	}
}

func TestEvidenceRejectsUnknownFinding(t *testing.T) {
	r := run(t, nil, "evidence", "--json", finishedLog, "nope")
	if r.code != 1 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
	if !strings.Contains(r.stderr, `unknown finding "nope"`) || !strings.Contains(r.stderr, "token-usage") {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
