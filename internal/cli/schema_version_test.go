package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// decodeObject decodes stdout as one JSON object, keeping its numbers exact.
func decodeObject(t *testing.T, stdout string) map[string]json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	return out
}

// TestJSONResultsCarrySchemaVersion checks every top-level JSON result and
// outcome is one compact line carrying schema_version 1, so a version-1 reader
// catches an incompatible change instead of misreading it, and indentation
// does not inflate the output.
func TestJSONResultsCarrySchemaVersion(t *testing.T) {
	env, _ := comparedSessionRoots(t)

	codexHome, claudeDir := t.TempDir(), t.TempDir()
	writeCodexLog(t, codexHome, "abc00001", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:30:00Z")
	writeClaudeLog(t, claudeDir, "-work-a", "abc00002", "/work/a", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	ambiguousEnv := lastEnv(codexHome, claudeDir, nil)

	liveEnv, _ := installCodexLive(t, codexLiveLog)
	delete(liveEnv, "CODEX_THREAD_ID")

	cases := []struct {
		name string
		env  map[string]string
		args []string
		code int
	}{
		{"overview", nil, []string{"overview", "--json", finishedLog}, 0},
		{"turns", nil, []string{"turns", "--json", finishedLog}, 0},
		{"evidence", nil, []string{"evidence", "--json", finishedLog, "tool-activity"}, 0},
		{"sessions", env, []string{"sessions", "--json", "--all-projects"}, 0},
		{"compare", env, []string{"compare", "--json", codexFinishedID, claudeInterruptedID}, 0},
		{"ambiguous outcome", ambiguousEnv, []string{"overview", "--json", "abc"}, 1},
		{"cutoff-unavailable outcome", liveEnv, []string{"overview", "--json", "current"}, 1},
		{"duplicate outcome", env, []string{"compare", "--json", claudeInterruptedID, claudeInterruptedLog}, 1},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			r := run(t, tt.env, tt.args...)
			if r.code != tt.code {
				t.Fatalf("exit %d, want %d; stderr %q", r.code, tt.code, r.stderr)
			}
			if strings.Count(r.stdout, "\n") != 1 || !strings.HasSuffix(r.stdout, "\n") {
				t.Errorf("stdout is not one compact line ending in a newline:\n%s", r.stdout)
			}
			if got := string(decodeObject(t, r.stdout)["schema_version"]); got != "1" {
				t.Errorf("schema_version = %q, want 1\n%s", got, r.stdout)
			}
		})
	}
}

// TestCompareSessionsDoNotRepeatSchemaVersion checks the version stays on the
// top-level comparison, not on each nested session.
func TestCompareSessionsDoNotRepeatSchemaVersion(t *testing.T) {
	r := run(t, nil, "compare", "--json", finishedLog, claudeInterruptedLog)
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var sessions []map[string]json.RawMessage
	if err := json.Unmarshal(decodeObject(t, r.stdout)["sessions"], &sessions); err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %v, err %v", sessions, err)
	}
	for i, s := range sessions {
		if _, ok := s["schema_version"]; ok {
			t.Errorf("sessions[%d] repeats schema_version", i)
		}
	}
}
