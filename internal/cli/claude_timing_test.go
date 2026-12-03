package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	claudeTimingFirst  = `{"type":"cost-state","startTime":1793610000000,"totalAPIDuration":700,"totalAPIDurationWithoutRetries":600,"totalToolDuration":200}`
	claudeTimingLatest = `{"type":"cost-state","startTime":1793610000000,"totalAPIDuration":2500,"totalAPIDurationWithoutRetries":1750,"totalToolDuration":1200,"totalCostUSD":0.5,"hasUnknownModelCost":false}`
)

func TestClaudeOverviewReportsLatestSnapshotTiming(t *testing.T) {
	log := writeLog(t, "snapshots.jsonl", []string{claudeCostPrompt, claudeTimingFirst, claudeTimingLatest})
	f := findFinding(t, overviewJSON(t, nil, log), "turn-timing")
	assertMeasurement(t, f, "timed_turns", 0, "derived")
	assertMeasurement(t, f, "model_time_ms", 2500, "recorded")
	assertMeasurement(t, f, "tool_time_ms", 1200, "recorded")
	assertMeasurement(t, f, "model_retry_time_ms", 750, "derived")
}

func TestClaudeOverviewValidatesSnapshotTimingInputs(t *testing.T) {
	const (
		noSnapshot = "no covered Claude Code main-log cost-state snapshot"
		noStart    = "a covered cost-state snapshot records no startTime"
		badStart   = "a covered cost-state snapshot has an invalid startTime"
		mixedStart = "covered cost-state snapshots disagree on startTime"
		noAPI      = "latest cost-state records no totalAPIDuration"
		badAPI     = "latest cost-state has an invalid totalAPIDuration"
		noRetry    = "latest cost-state records no totalAPIDurationWithoutRetries"
		badRetry   = "latest cost-state has an invalid totalAPIDurationWithoutRetries"
		noTool     = "latest cost-state records no totalToolDuration"
		badTool    = "latest cost-state has an invalid totalToolDuration"
	)
	for _, tc := range []struct {
		name, first, latest string
		model, tool, retry  any // Each expectation is a value in ms or an unavailability reason.
	}{
		{"no snapshot", "", "", noSnapshot, noSnapshot, noSnapshot},
		{"earlier start missing", strings.Replace(claudeTimingFirst, `"startTime":1793610000000,`, "", 1), claudeTimingLatest, noStart, noStart, noStart},
		{"earlier start invalid", strings.Replace(claudeTimingFirst, "1793610000000", `"invalid"`, 1), claudeTimingLatest, badStart, badStart, badStart},
		{"earlier start differs", strings.Replace(claudeTimingFirst, "1793610000000", "1793609900000", 1), claudeTimingLatest, mixedStart, mixedStart, mixedStart},
		{"API time missing", claudeTimingFirst, strings.Replace(claudeTimingLatest, `"totalAPIDuration":2500,`, "", 1), noAPI, 1200, noAPI},
		{"API time malformed", claudeTimingFirst, strings.Replace(claudeTimingLatest, "2500", `"2500"`, 1), badAPI, 1200, badAPI},
		{"tool time missing", claudeTimingFirst, strings.Replace(claudeTimingLatest, `"totalToolDuration":1200,`, "", 1), 2500, noTool, 750},
		{"tool time negative", claudeTimingFirst, strings.Replace(claudeTimingLatest, "1200", "-1", 1), 2500, badTool, 750},
		{"API time without retries null", claudeTimingFirst, strings.Replace(claudeTimingLatest, "1750", "null", 1), 2500, 1200, noRetry},
		{"API time without retries negative", claudeTimingFirst, strings.Replace(claudeTimingLatest, "1750", "-1", 1), 2500, 1200, badRetry},
		{"retry difference negative", claudeTimingFirst, strings.Replace(claudeTimingLatest, "1750", "2501", 1), 2500, 1200, "latest cost-state reports API time without retries greater than total API time"},
		{"durations are zero", claudeTimingFirst, strings.NewReplacer("2500", "0", "1750", "0", "1200", "0").Replace(claudeTimingLatest), 0, 0, 0},
		{"pricing unknown", claudeTimingFirst, strings.Replace(claudeTimingLatest, "false", "true", 1), 2500, 1200, 750},
		{"pricing malformed", claudeTimingFirst, strings.Replace(claudeTimingLatest, "false", `"invalid"`, 1), 2500, 1200, 750},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := writeLog(t, "snapshots.jsonl", []string{claudeCostPrompt, tc.first, tc.latest})
			f := findFinding(t, overviewJSON(t, nil, log), "turn-timing")
			assertSnapshotTiming(t, f, tc.model, tc.tool, tc.retry)
		})
	}
}

func TestCodexOverviewShowsSnapshotTimingUnavailable(t *testing.T) {
	f := findFinding(t, overviewJSON(t, nil, finishedLog), "turn-timing")
	const reason = "Codex logs record no session API or tool timing totals"
	assertSnapshotTiming(t, f, reason, reason, reason)
}

func TestClaudeCurrentReportsOnlyPreCutoffSnapshotTiming(t *testing.T) {
	request := strings.NewReplacer("u1", "u2", "p1", "p2", "09:00:00", "09:00:03").Replace(claudeCostPrompt)
	later := strings.NewReplacer("1793610000000", "1793610100000", "2500", "5500", "1750", "3000", "1200", "2000").Replace(claudeTimingLatest)
	for _, tc := range []struct {
		name   string
		before []string
	}{
		{"covered snapshots", []string{claudeTimingFirst, claudeTimingLatest}},
		{"only later snapshot", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{claudeCostPrompt, claudeCostReply}
			lines = append(lines, tc.before...)
			lines = append(lines, request, later)
			env, _ := installClaudeLive(t, writeLog(t, "current.jsonl", lines))
			o := overviewJSON(t, env, "current")
			assertMeasurement(t, findFinding(t, o, "elapsed-span"), "elapsed_ms", 2000, "derived")
			f := findFinding(t, o, "turn-timing")
			if len(tc.before) == 0 {
				const reason = "no covered Claude Code main-log cost-state snapshot"
				assertSnapshotTiming(t, f, reason, reason, reason)
				return
			}
			assertSnapshotTiming(t, f, 2500, 1200, 750)
		})
	}
}

func TestClaudeTimingEvidenceCitesLatestSnapshotWithoutTimestamp(t *testing.T) {
	log := writeLog(t, "snapshots.jsonl", []string{claudeCostPrompt, claudeTimingFirst, claudeTimingLatest})
	r := run(t, nil, "evidence", "--json", log, "turn-timing")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		Evidence []struct {
			Log       string
			Line      int
			Record    string
			Timestamp *string
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if len(out.Evidence) != 1 {
		t.Fatalf("evidence = %+v, want one snapshot", out.Evidence)
	}
	item := out.Evidence[0]
	if item.Log != log || item.Line != 3 || item.Record != "cost-state" {
		t.Errorf("evidence = %+v, want cost-state at %s:3", item, log)
	}
	if item.Timestamp == nil || *item.Timestamp != "" {
		t.Errorf("want timestamp field with an empty string in %s", r.stdout)
	}
}

func assertSnapshotTiming(t *testing.T, f finding, model, tool, retry any) {
	t.Helper()
	for _, m := range []struct {
		name, basis string
		want        any
	}{
		{"model_time_ms", "recorded", model},
		{"tool_time_ms", "recorded", tool},
		{"model_retry_time_ms", "derived", retry},
	} {
		switch want := m.want.(type) {
		case int:
			assertMeasurement(t, f, m.name, float64(want), m.basis)
		case string:
			assertUnavailable(t, f, m.name)
			if got := findMeasurement(t, f, m.name).Reason; got != want {
				t.Errorf("%s reason = %q, want %q", m.name, got, want)
			}
		default:
			t.Fatalf("%s has an invalid test expectation %v", m.name, m.want)
		}
	}
}
