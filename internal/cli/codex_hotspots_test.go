package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// codexHotspotsLog has exec call_wall (output Wall time 42.5 s, 2 s apart),
// exec_command call_gap (no wall time, 5 s apart), exec call_big (Wall time
// 0.5 s, 147 characters), an output for call_ghost that matches no call,
// exec_command call_legacy (legacy "Wall time: 7.0000 seconds") and
// exec_command call_none with no output.
const codexHotspotsLog = "testdata/codex/hotspots.jsonl"

// Catches a recorded wall time ignored in favor of record timestamps, and a
// recorded duration reported as derived.
func TestCodexToolHotspotsPreferRecordedWallTime(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexHotspotsLog), "tool-hotspots")
	assertValue(t, f, "slowest_call_id", "call_wall", "recorded")
	assertMeasurement(t, f, "slowest_call_ms", 42500, "recorded")
	assertValue(t, f, "slowest_call_tool", "exec", "recorded")
	// Only call_gap is timed from timestamps, so the caveat names that basis.
	want := `Slowest calls: exec "await sleep(42)" took 42.5s, exec_command "sleep 7" took 7s, exec_command "sleep 5" took 5s; durations from record timestamps include any permission-prompt wait.`
	if !strings.Contains(f.Summary, want) {
		t.Errorf("summary = %q, want it to contain %q", f.Summary, want)
	}
}

// Catches a call without a wall-time line left untimed, or timed by anything
// but the gap from its call record to its output record.
func TestCodexToolHotspotsTimeOutputsWithoutWallTimeFromTimestamps(t *testing.T) {
	data, err := os.ReadFile(codexHotspotsLog)
	if err != nil {
		t.Fatal(err)
	}
	log := strings.NewReplacer(`Wall time 42.5 seconds\n`, "", `Wall time: 7.0000 seconds\n`, "").Replace(string(data))
	path := filepath.Join(t.TempDir(), "hotspots.jsonl")
	if err := os.WriteFile(path, []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	f := findFinding(t, overviewJSON(t, nil, path), "tool-hotspots")
	// call_gap: 10:00:04 -> 10:00:09.
	assertValue(t, f, "slowest_call_id", "call_gap", "recorded")
	assertMeasurement(t, f, "slowest_call_ms", 5000, "derived")
}

// Catches output size counted in bytes, without its header, or from an
// output that links to no call.
func TestCodexToolHotspotsRankTheLargestOutputs(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexHotspotsLog), "tool-hotspots")
	// 47 header characters plus 100 two-byte characters; the image item
	// adds none.
	assertMeasurement(t, f, "largest_result_chars", 147, "derived")
	assertValue(t, f, "largest_result_call_id", "call_big", "recorded")
}

// Catches Codex context growth reported although Codex calls carry no
// issuing response, and a hotspots measurement dropped.
func TestCodexToolHotspotsLeaveContextGrowthUnavailable(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexHotspotsLog), "tool-hotspots")
	if len(f.Measurements) != len(toolHotspotsMeasurements) {
		t.Errorf("measurements = %+v, want %v", f.Measurements, toolHotspotsMeasurements)
	}
	for _, name := range toolHotspotsMeasurements[10:] {
		assertUnavailable(t, f, name)
		if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, "Codex") {
			t.Errorf("%s reason = %q, want it to name Codex", name, m.Reason)
		}
	}
}

// Catches an output with no matching call in its log timed, ranked or cited.
func TestCodexToolHotspotsIgnoreUnmatchedOutputs(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexHotspotsLog), "tool-hotspots")
	assertMeasurement(t, f, "timed_calls", 4, "derived")
	assertMeasurement(t, f, "untimed_calls", 1, "derived")
	// Slowest call_wall, call_legacy, call_gap; largest call_big,
	// call_legacy, call_wall.
	want := map[int]bool{3: true, 4: true, 5: true, 6: true, 7: true, 8: true, 10: true, 11: true}
	e := evidenceJSON(t, codexHotspotsLog, "tool-hotspots")
	for _, item := range e.Evidence {
		if !want[item.Line] || strings.Contains(item.Detail, "call_ghost") {
			t.Errorf("unexpected evidence: %+v", item)
		}
		delete(want, item.Line)
	}
	if len(want) != 0 {
		t.Errorf("missing evidence lines: %v", want)
	}
}

// Catches successful outputs, now linked, changing failed-attempts, and a
// failed item record taking the place of its call's output.
func TestCodexToolHotspotsKeepFailedAttempts(t *testing.T) {
	o := overviewJSON(t, nil, codexFailuresLog)
	assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 3, "derived")
	f := findFinding(t, o, "tool-hotspots")
	assertMeasurement(t, f, "timed_calls", 6, "derived")
	assertMeasurement(t, f, "untimed_calls", 0, "derived")
	// Every output records Wall time 0.1000 seconds; ties keep log order.
	assertMeasurement(t, f, "slowest_call_ms", 100, "recorded")
	e := evidenceJSON(t, codexFailuresLog, "tool-hotspots")
	for _, item := range e.Evidence {
		if item.Record == "event_msg:item_completed" {
			t.Errorf("item record cited as a result: %+v", item)
		}
	}
}

// Catches a subagent thread's calls left out of the ranking or cited outside
// their thread log.
func TestCodexToolHotspotsRankThreadCalls(t *testing.T) {
	env, _ := installCodexLive(t, codexSpawnLog)
	thread := installCodexThread(t, env, codexChildID, "subagent")
	appendCodexRecords(t, thread,
		`{"timestamp":"2026-11-03T10:00:05Z","type":"response_item","ordinal":5,"payload":{"type":"custom_tool_call","name":"exec","input":"slow build","call_id":"call_thread_slow"}}
`,
		`{"timestamp":"2026-11-03T10:00:06Z","type":"response_item","ordinal":6,"payload":{"type":"custom_tool_call_output","call_id":"call_thread_slow","output":[{"type":"input_text","text":"Script completed\nWall time 600.0 seconds\nOutput:\n"}]}}
`)
	f := findFinding(t, overviewJSON(t, env, codexLiveID), "tool-hotspots")
	assertValue(t, f, "slowest_call_id", "call_thread_slow", "recorded")
	assertMeasurement(t, f, "slowest_call_ms", 600000, "recorded")
	if want := "in subagent run " + codexChildID; !strings.Contains(f.Summary, want) {
		t.Errorf("summary = %q, want it to contain %q", f.Summary, want)
	}
	r := run(t, env, "evidence", "--json", codexLiveID, "tool-hotspots")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, item := range e.Evidence {
		if strings.HasPrefix(item.Detail, "exec call call_thread_slow") && item.Log == thread && (item.Line == 6 || item.Line == 7) {
			found++
		}
	}
	if found != 2 {
		t.Errorf("found %d thread evidence items for call_thread_slow, want its call and output", found)
	}
}
