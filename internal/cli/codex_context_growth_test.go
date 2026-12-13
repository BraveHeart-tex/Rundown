package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

const codexGrowthMeta = `{"timestamp":"2026-11-06T10:00:00Z","type":"session_meta","payload":{"id":"01a20000-0000-7000-8000-000000000097","cwd":"/work/example","cli_version":"0.200.0"}}`

// codexUsage is a token_usage_record for response id with the given input.
func codexUsage(second int, turn, id string, input int) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-06T10:00:%02dZ","type":"token_usage_record","payload":{"turn_id":"%s","response_id":"%s","usage":{"input_tokens":%d,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":%d}}}`,
		second, turn, id, input, input+10)
}

func codexCall(second int, id string) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-06T10:00:%02dZ","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"read %s","call_id":"%s"}}`, second, id, id)
}

func codexOutput(second int, id string) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-06T10:00:%02dZ","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"%s","output":"sanitized output of %s"}}`, second, id, id)
}

func codexTurn(second int, kind, turn string) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-06T10:00:%02dZ","type":"event_msg","payload":{"type":"%s","turn_id":"%s"}}`, second, kind, turn)
}

// writeCodexGrowthLog writes a two-turn Codex log. In turn-1 resp_1 issues
// call_big and resp_2 issues call_small: each usage record follows its calls
// and precedes their outputs. call_early's output precedes resp_3's record,
// so it has no issuing response; were it linked to resp_3, its step (20500
// tokens) would be the largest. turn-2's responses carry nothing from turn-1.
func writeCodexGrowthLog(t *testing.T) string {
	t.Helper()
	return writeLog(t, "codex-growth.jsonl", []string{
		codexGrowthMeta,
		codexTurn(1, "task_started", "turn-1"),
		codexCall(2, "call_big"),
		codexUsage(3, "turn-1", "resp_1", 1000),
		codexOutput(4, "call_big"),
		codexCall(5, "call_small"),
		codexUsage(6, "turn-1", "resp_2", 9000),
		codexOutput(7, "call_small"),
		codexCall(8, "call_early"),
		codexOutput(9, "call_early"),
		codexUsage(10, "turn-1", "resp_3", 9500),
		codexUsage(11, "turn-1", "resp_4", 30000),
		codexTurn(12, "task_complete", "turn-1"),
		codexTurn(13, "task_started", "turn-2"),
		codexUsage(14, "turn-2", "resp_5", 40000),
		codexUsage(15, "turn-2", "resp_6", 50000),
		codexUsage(16, "turn-2", "resp_7", 60000),
		codexTurn(17, "task_complete", "turn-2"),
	})
}

// Catches a Codex call linked to the wrong response, or growth taken from
// anything but the per-response inputs around its output.
func TestCodexToolHotspotsMeasureContextGrowth(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, writeCodexGrowthLog(t)), "tool-hotspots")
	// resp_1 1000 -> resp_2 9000.
	assertMeasurement(t, f, "largest_context_growth_tokens", 8000, "derived")
	assertValue(t, f, "largest_context_growth_call_id", "call_big", "recorded")
}

// Catches carried tokens counting responses outside the call's turn: turn-2's
// three responses would raise call_big's 2 later responses to 5.
func TestCodexToolHotspotsCarryWithinTheTurn(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, writeCodexGrowthLog(t)), "tool-hotspots")
	// call_big: 8000 x (resp_3, resp_4); call_small: 500 x resp_4.
	assertMeasurement(t, f, "largest_carried_tokens", 16000, "hypothesis")
	assertValue(t, f, "largest_carried_call_id", "call_big", "recorded")
	assertMeasurement(t, f, "carried_tokens_total", 16500, "hypothesis")
}

// Catches a call linked to a usage record logged after its output.
func TestCodexToolHotspotsSkipCallsAnsweredBeforeTheNextResponse(t *testing.T) {
	log := writeCodexGrowthLog(t)
	f := findFinding(t, overviewJSON(t, nil, log), "tool-hotspots")
	assertMeasurement(t, f, "carried_tokens_total", 16500, "hypothesis")
	for _, item := range evidenceJSON(t, log, "tool-hotspots").Evidence {
		if strings.Contains(item.Detail, "call_early") && strings.Contains(item.Detail, "context growth") {
			t.Errorf("call_early attributed context growth: %+v", item)
		}
	}
}

// Catches a Codex log with calls but no per-response usage reporting no
// growth as if measured, and a hotspots measurement dropped.
func TestCodexToolHotspotsLeaveContextGrowthUnavailableWithoutUsageRecords(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, codexHotspotsLog), "tool-hotspots")
	if len(f.Measurements) != len(toolHotspotsMeasurements) {
		t.Errorf("measurements = %+v, want %v", f.Measurements, toolHotspotsMeasurements)
	}
	for _, name := range toolHotspotsMeasurements[10:] {
		assertUnavailable(t, f, name)
		if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, "token_usage_record") {
			t.Errorf("%s reason = %q, want it to name token_usage_record", name, m.Reason)
		}
	}
}

// installCodexGrowthThread installs the live root with per-response usage and
// a subagent thread in which resp_t1 issues call_thread_big and resp_t2 grows
// 60000 tokens after its output. extra records follow resp_t2's line 9.
func installCodexGrowthThread(t *testing.T, extra ...string) (env map[string]string, thread string) {
	t.Helper()
	env, root := installCodexLive(t, codexSpawnLog)
	// Give the root's covered turn per-response usage after its spawn call.
	data, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	const tokenCount = `{"timestamp":"2026-11-01T10:00:03Z"`
	rootUsage := `{"timestamp":"2026-11-01T10:00:03Z","type":"token_usage_record","ordinal":3,"payload":{"turn_id":"turn-root","response_id":"resp_root","usage":{"input_tokens":90,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":100}}}` + "\n"
	if err := os.WriteFile(root, []byte(strings.Replace(string(data), tokenCount, rootUsage+tokenCount, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	thread = installCodexThread(t, env, codexChildID, "subagent")
	item := func(ordinal int, payload string) string {
		return fmt.Sprintf(`{"timestamp":"2026-11-03T10:00:%02dZ","type":"response_item","ordinal":%d,"payload":%s}`+"\n", ordinal, ordinal, payload)
	}
	usage := func(ordinal int, id string, input int) string {
		return fmt.Sprintf(`{"timestamp":"2026-11-03T10:00:%02dZ","type":"token_usage_record","ordinal":%d,"payload":{"turn_id":"turn-child","response_id":"%s","usage":{"input_tokens":%d,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":%d}}}`+"\n",
			ordinal, ordinal, id, input, input+10)
	}
	appendCodexRecords(t, thread, append([]string{
		item(5, `{"type":"custom_tool_call","name":"exec","input":"read big","call_id":"call_thread_big"}`),
		usage(6, "resp_t1", 1000),
		item(7, `{"type":"custom_tool_call_output","call_id":"call_thread_big","output":"sanitized"}`),
		usage(8, "resp_t2", 61000),
	}, extra...)...)
	return env, thread
}

// Catches a thread response without usage measured across, as if the
// responses around it were adjacent.
func TestCodexToolHotspotsLeaveThreadGrowthUnavailableWithoutResponseUsage(t *testing.T) {
	env, _ := installCodexGrowthThread(t,
		`{"timestamp":"2026-11-03T10:00:10Z","type":"token_usage_record","ordinal":9,"payload":{"turn_id":"turn-child","response_id":"resp_t_bare"}}`+"\n",
		`{"timestamp":"2026-11-03T10:00:11Z","type":"token_usage_record","ordinal":10,"payload":{"turn_id":"turn-child","response_id":"resp_t3","usage":{"input_tokens":61500,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":61510}}}`+"\n")
	f := findFinding(t, overviewJSON(t, env, codexLiveID), "tool-hotspots")
	assertUnavailable(t, f, "largest_context_growth_tokens")
	if m := findMeasurement(t, f, "largest_context_growth_tokens"); !strings.Contains(m.Reason, "subagent run "+codexChildID) {
		t.Errorf("reason = %q, want it to name the run", m.Reason)
	}
}

// Catches a thread's output growth left out, measured against main-thread
// responses, or cited outside its thread log.
func TestCodexToolHotspotsAttributeThreadGrowthWithinItsThread(t *testing.T) {
	env, thread := installCodexGrowthThread(t,
		`{"timestamp":"2026-11-03T10:00:09Z","type":"token_usage_record","ordinal":9,"payload":{"turn_id":"turn-child","response_id":"resp_t3","usage":{"input_tokens":61500,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":61510}}}`+"\n")
	f := findFinding(t, overviewJSON(t, env, codexLiveID), "tool-hotspots")
	assertMeasurement(t, f, "largest_context_growth_tokens", 60000, "derived")
	assertValue(t, f, "largest_context_growth_call_id", "call_thread_big", "recorded")
	assertMeasurement(t, f, "largest_carried_tokens", 60000, "hypothesis")
	r := run(t, env, "evidence", "--json", codexLiveID, "tool-hotspots")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	// resp_t2's record is the thread log's line 9.
	want := "response resp_t2 input 61000 tokens, 60000 more than response resp_t1; context growth after call_thread_big"
	if !strings.Contains(r.stdout, want) {
		t.Fatalf("evidence lacks %q:\n%s", want, r.stdout)
	}
	var e evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatal(err)
	}
	for _, ev := range e.Evidence {
		if ev.Detail == want && (ev.Log != thread || ev.Line != 9) {
			t.Errorf("growth evidence cited at %s:%d, want %s:9", ev.Log, ev.Line, thread)
		}
	}
}

// Catches Codex retry overhead left unavailable once calls link to their
// issuing responses, or summed over the wrong response.
func TestCodexRetryOverheadCountsTheIssuingResponse(t *testing.T) {
	call := func(second int, id string) string {
		return fmt.Sprintf(`{"timestamp":"2026-11-06T10:00:%02dZ","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}","call_id":"%s"}}`, second, id)
	}
	output := func(second int, id, text string) string {
		return fmt.Sprintf(`{"timestamp":"2026-11-06T10:00:%02dZ","type":"response_item","payload":{"type":"function_call_output","call_id":"%s","output":"%s"}}`, second, id, text)
	}
	log := writeLog(t, "codex-retry.jsonl", []string{
		codexGrowthMeta,
		codexTurn(1, "task_started", "turn-1"),
		call(2, "call_fail"),
		codexUsage(3, "turn-1", "resp_1", 1000),
		output(4, "call_fail", `Process exited with code 1\nOutput:\nFAIL`),
		call(5, "call_retry"),
		codexUsage(6, "turn-1", "resp_2", 2000),
		output(7, "call_retry", "ok"),
		codexUsage(8, "turn-1", "resp_3", 2500),
		codexTurn(9, "task_complete", "turn-1"),
	})
	f := findFinding(t, overviewJSON(t, nil, log), "failed-attempts")
	assertMeasurement(t, f, "subsequent_attempts", 1, "derived")
	// resp_2 issued call_retry: 2000 input plus 10 output.
	assertMeasurement(t, f, "retry_overhead_tokens", 2010, "hypothesis")
}

// Catches a subsequent attempt with no issuing response blamed on a
// response's missing usage.
func TestCodexRetryOverheadNamesAttemptsWithoutAnIssuingResponse(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, "testdata/codex/per-response-only.jsonl"), "failed-attempts")
	assertUnavailable(t, f, "retry_overhead_tokens")
	// call_2's output precedes the next usage record.
	if m := findMeasurement(t, f, "retry_overhead_tokens"); m.Reason != "1 of 1 subsequent attempts have no issuing response" {
		t.Errorf("reason = %q", m.Reason)
	}
}
