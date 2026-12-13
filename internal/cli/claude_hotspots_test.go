package cli_test

import (
	"strings"
	"testing"
)

// claudeHotspotsLog has Bash calls taking 1 s (toolu_1), 40 s (toolu_2) and
// 5 s (toolu_3), a Read returning one image (toolu_4), a Read returning 29
// characters of text (toolu_5), and a Bash call with no result (toolu_6).
const claudeHotspotsLog = "testdata/claude/hotspots.jsonl"

var toolHotspotsMeasurements = []string{
	"timed_calls", "untimed_calls", "slowest_call_ms", "slowest_call_id", "slowest_call_tool",
	"result_chars_total", "largest_result_chars", "largest_result_call_id", "image_results", "image_result_bytes",
	"largest_context_growth_tokens", "largest_context_growth_call_id", "largest_carried_tokens", "largest_carried_call_id",
	"carried_tokens_total", "context_resets",
}

func assertValue(t *testing.T, f finding, name string, value any, basis string) {
	t.Helper()
	m := findMeasurement(t, f, name)
	if m.Value != value || m.Basis != basis {
		t.Errorf("%s.%s = %v (%s), want %v (%s)", f.ID, name, m.Value, m.Basis, value, basis)
	}
}

// Catches a slowest call ranked by anything but its call-to-result time, and
// a call with no result counted as timed or ranked.
func TestClaudeToolHotspotsRanksTheSlowestCalls(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, claudeHotspotsLog), "tool-hotspots")
	assertMeasurement(t, f, "timed_calls", 5, "derived")
	assertMeasurement(t, f, "untimed_calls", 1, "derived")
	assertMeasurement(t, f, "slowest_call_ms", 40000, "derived")
	assertValue(t, f, "slowest_call_id", "toolu_2", "recorded")
	assertValue(t, f, "slowest_call_tool", "Bash", "recorded")
	if strings.Contains(f.Summary, "sleep 9") {
		t.Errorf("the call with no result was ranked: %q", f.Summary)
	}
}

// Catches a summary that drops the ranking order, the call input, the
// duration, or the permission-prompt caveat.
func TestClaudeToolHotspotsTextNamesTheSlowestCalls(t *testing.T) {
	r := run(t, nil, "overview", claudeHotspotsLog)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	want := `Slowest calls: Bash "sleep 40" took 40s, Bash "sleep 5" took 5s, Bash "sleep 1" took 1s; durations include any permission-prompt wait.`
	if !strings.Contains(r.stdout, want) {
		t.Errorf("text overview lacks %q:\n%s", want, r.stdout)
	}
}

// Catches image bytes counted as text characters, and image results missed.
func TestClaudeToolHotspotsCountsImagesApartFromText(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, claudeHotspotsLog), "tool-hotspots")
	assertMeasurement(t, f, "result_chars_total", 2+17+4+29, "derived")
	assertMeasurement(t, f, "largest_result_chars", 29, "derived")
	assertValue(t, f, "largest_result_call_id", "toolu_5", "recorded")
	assertMeasurement(t, f, "image_results", 1, "derived")
	assertMeasurement(t, f, "image_result_bytes", 96, "derived")
	if want := `Read "/work/example/notes.md" returned 29 characters`; !strings.Contains(f.Summary, want) {
		t.Errorf("summary = %q, want it to contain %q", f.Summary, want)
	}
}

// Catches a ranked call missing its call or result record in evidence.
func TestClaudeToolHotspotsEvidenceCitesCallAndResult(t *testing.T) {
	e := evidenceJSON(t, claudeHotspotsLog, "tool-hotspots")
	// Slowest: toolu_2, toolu_3, toolu_1; largest: toolu_5, toolu_2, toolu_3.
	want := map[int]string{
		2: "Bash call toolu_1", 3: "Bash call toolu_1",
		4: "Bash call toolu_2", 5: "Bash call toolu_2",
		6: "Bash call toolu_3", 7: "Bash call toolu_3",
		10: "Read call toolu_5", 11: "Read call toolu_5",
	}
	if len(e.Evidence) != len(want) || e.Truncated {
		t.Fatalf("evidence = %+v, want %d items untruncated", e.Evidence, len(want))
	}
	for _, item := range e.Evidence {
		prefix, ok := want[item.Line]
		if !ok || !strings.HasPrefix(item.Detail, prefix) {
			t.Errorf("line %d detail = %q, want prefix %q", item.Line, item.Detail, prefix)
		}
		kind := map[string]string{"assistant": "call record", "user": "result record"}[item.Record]
		if kind == "" || !strings.Contains(item.Detail, kind) {
			t.Errorf("line %d (%s) detail = %q, want it to name the %q", item.Line, item.Record, item.Detail, kind)
		}
	}
	if d := e.Evidence[2].Detail; !strings.Contains(d, "slowest 1 (40s)") || !strings.Contains(d, "largest 2 (17 characters)") {
		t.Errorf("toolu_2 call detail = %q, want both rankings", d)
	}
}

// Catches a subagent run's calls left out of the ranking or not named with
// their run.
func TestClaudeToolHotspotsNamesSubagentRuns(t *testing.T) {
	// toolu_s1 and toolu_read now take 23 s, behind the 28 s Agent call.
	log := subagentSession(t, map[string][]string{"a1": {
		`"timestamp":"2026-11-03T09:00:07.000Z"`, `"timestamp":"2026-11-03T09:00:29.000Z"`,
	}})
	o := overviewJSON(t, nil, log)
	f := findFinding(t, o, "tool-hotspots")
	assertValue(t, f, "slowest_call_id", "toolu_1", "recorded")
	if want := `Bash took 23s in subagent run a1`; !strings.Contains(f.Summary, want) {
		t.Errorf("summary = %q, want it to contain %q", f.Summary, want)
	}
	found := 0
	for _, item := range evidenceJSON(t, log, "tool-hotspots").Evidence {
		if strings.HasPrefix(item.Detail, "Bash call toolu_s1 in subagent run a1") && strings.HasSuffix(item.Log, "agent-a1.jsonl") {
			found++
		}
	}
	if found != 2 {
		t.Errorf("found %d evidence items for toolu_s1 in run a1, want its call and result", found)
	}
}

// Catches a Codex session reporting zeros for measurements its reader cannot
// support yet.
func TestCodexToolHotspotsAreUnavailable(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, finishedLog), "tool-hotspots")
	for _, name := range toolHotspotsMeasurements {
		assertUnavailable(t, f, name)
		if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, "Codex") {
			t.Errorf("%s reason = %q, want it to name Codex", name, m.Reason)
		}
	}
	if len(f.Measurements) != len(toolHotspotsMeasurements) {
		t.Errorf("measurements = %+v", f.Measurements)
	}
}
