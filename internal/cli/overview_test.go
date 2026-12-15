package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/cli"
)

const finishedLog = "testdata/codex/finished.jsonl"

type result struct {
	code   int
	stdout string
	stderr string
}

func run(t *testing.T, env map[string]string, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(args, &stdout, &stderr, func(k string) string { return env[k] })
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

type measurement struct {
	Name   string `json:"name"`
	Value  any    `json:"value"`
	Unit   string `json:"unit"`
	Basis  string `json:"basis"`
	Reason string `json:"reason"`
}

type finding struct {
	ID              string        `json:"id"`
	Title           string        `json:"title"`
	Summary         string        `json:"summary"`
	Measurements    []measurement `json:"measurements"`
	EvidenceCommand string        `json:"evidence_command"`
}

type overview struct {
	Session struct {
		ID           string   `json:"id"`
		Agent        string   `json:"agent"`
		Logs         []string `json:"logs"`
		CWD          string   `json:"cwd"`
		AgentVersion string   `json:"agent_version"`
	} `json:"session"`
	Coverage struct {
		FirstEventAt        string `json:"first_event_at"`
		LastEventAt         string `json:"last_event_at"`
		TurnsStarted        int    `json:"turns_started"`
		TurnsCompleted      int    `json:"turns_completed"`
		TurnsInterrupted    int    `json:"turns_interrupted"`
		TurnsWithoutOutcome int    `json:"turns_without_outcome"`
		InjectedTurns       int    `json:"injected_turns"`
		RecordsRead         int    `json:"records_read"`
		RecordsSkipped      int    `json:"records_skipped"`
	} `json:"coverage"`
	Findings []finding `json:"findings"`
}

func overviewJSON(t *testing.T, env map[string]string, ref string) overview {
	t.Helper()
	r := run(t, env, "overview", "--json", ref)
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	if r.stderr != "" {
		t.Errorf("unexpected stderr: %q", r.stderr)
	}
	var o overview
	if err := json.Unmarshal([]byte(r.stdout), &o); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	return o
}

func findFinding(t *testing.T, o overview, id string) finding {
	t.Helper()
	for _, f := range o.Findings {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("finding %q missing; got %+v", id, o.Findings)
	return finding{}
}

func findMeasurement(t *testing.T, f finding, name string) measurement {
	t.Helper()
	for _, m := range f.Measurements {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("measurement %q missing from %q; got %+v", name, f.ID, f.Measurements)
	return measurement{}
}

func assertMeasurement(t *testing.T, f finding, name string, value float64, basis string) {
	t.Helper()
	m := findMeasurement(t, f, name)
	if m.Basis != basis {
		t.Errorf("%s.%s basis = %q, want %q", f.ID, name, m.Basis, basis)
	}
	got, ok := m.Value.(float64)
	if !ok || got != value {
		t.Errorf("%s.%s value = %v, want %v", f.ID, name, m.Value, value)
	}
}

func TestOverviewIdentifiesSessionCoverage(t *testing.T) {
	o := overviewJSON(t, nil, finishedLog)

	if o.Session.ID != "01a20000-0000-7000-8000-000000000001" || o.Session.Agent != "codex" {
		t.Errorf("session = %+v", o.Session)
	}
	if o.Session.CWD != "/work/example" || o.Session.AgentVersion != "0.200.0" {
		t.Errorf("session = %+v", o.Session)
	}
	if len(o.Session.Logs) != 1 || o.Session.Logs[0] != finishedLog {
		t.Errorf("logs = %v", o.Session.Logs)
	}
	c := o.Coverage
	if c.FirstEventAt != "2026-11-01T10:00:00Z" || c.LastEventAt != "2026-11-01T10:05:20.5Z" {
		t.Errorf("coverage span = %s .. %s", c.FirstEventAt, c.LastEventAt)
	}
	if c.TurnsStarted != 2 || c.TurnsCompleted != 2 || c.TurnsInterrupted != 0 || c.TurnsWithoutOutcome != 0 {
		t.Errorf("coverage turns = %+v", c)
	}
	if c.RecordsRead != 24 || c.RecordsSkipped != 0 {
		t.Errorf("coverage records = %+v", c)
	}
}

func TestOverviewDerivesElapsedSpan(t *testing.T) {
	o := overviewJSON(t, nil, finishedLog)
	f := findFinding(t, o, "elapsed-span")
	assertMeasurement(t, f, "elapsed_ms", 320500, "derived")
	if f.EvidenceCommand != "rundown evidence "+finishedLog+" elapsed-span" {
		t.Errorf("evidence command = %q", f.EvidenceCommand)
	}
}

func TestOverviewSummarizesRecordedTurnTiming(t *testing.T) {
	o := overviewJSON(t, nil, finishedLog)
	f := findFinding(t, o, "turn-timing")
	assertMeasurement(t, f, "timed_turns", 2, "derived")
	assertMeasurement(t, f, "total_turn_duration_ms", 59900, "derived")
	assertMeasurement(t, f, "longest_turn_duration_ms", 39900, "recorded")
	if m := findMeasurement(t, f, "longest_turn_id"); m.Value != "turn-1" || m.Basis != "recorded" {
		t.Errorf("longest_turn_id = %+v", m)
	}
}

func TestOverviewTotalsTokenUsageFromCumulativeAndPerResponseCounts(t *testing.T) {
	// The fixture records each response once in token_usage_record and repeats
	// one cumulative token_count event; naive summing would double count.
	o := overviewJSON(t, nil, finishedLog)
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "input_tokens", 4100, "recorded")
	assertMeasurement(t, f, "cached_input_tokens", 2000, "recorded")
	assertMeasurement(t, f, "uncached_input_tokens", 1900, "derived")
	assertMeasurement(t, f, "cache_write_input_tokens", 200, "recorded")
	assertMeasurement(t, f, "output_tokens", 400, "recorded")
	assertMeasurement(t, f, "reasoning_output_tokens", 50, "recorded")
	assertMeasurement(t, f, "total_tokens", 4500, "recorded")
	assertMeasurement(t, f, "responses", 3, "derived")
	assertMeasurement(t, f, "per_response_total_tokens", 4500, "derived")
}

func TestCodexOverviewRequiresCacheWritesForInputSplit(t *testing.T) {
	t.Run("a response omits them", func(t *testing.T) {
		f := findFinding(t, overviewJSON(t, nil, "testdata/codex/missing-response-cache-writes.jsonl"), "token-usage")
		const reason = "cache_write_input_tokens is missing"
		assertTokens(t, f, []tokenWant{
			{name: "input_tokens", value: 100, basis: "derived"},
			{name: "uncached_input_tokens", reason: reason},
			{name: "cache_write_input_tokens", reason: reason},
		})
	})

	t.Run("only the running total omits them", func(t *testing.T) {
		// Every response states its cache writes, so the two fields sum those.
		f := findFinding(t, overviewJSON(t, nil, "testdata/codex/missing-cumulative-cache-writes.jsonl"), "token-usage")
		assertMeasurement(t, f, "input_tokens", 100, "recorded")
		assertMeasurement(t, f, "uncached_input_tokens", 30, "derived")
		assertMeasurement(t, f, "cache_write_input_tokens", 20, "derived")
	})

	t.Run("explicit zero", func(t *testing.T) {
		o := overviewJSON(t, nil, withoutUnreadableLines(t, "testdata/codex/per-response-only.jsonl"))
		f := findFinding(t, o, "token-usage")
		assertMeasurement(t, f, "cache_write_input_tokens", 0, "derived")
		assertMeasurement(t, f, "uncached_input_tokens", 2100, "derived")
	})
}

func TestOverviewTotalsTokenUsageFromRepeatedCumulativeCountsOnly(t *testing.T) {
	o := overviewJSON(t, nil, "testdata/codex/cumulative-only.jsonl")
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "total_tokens", 4500, "recorded")
	assertMeasurement(t, f, "input_tokens", 4100, "recorded")
	for _, name := range []string{"responses", "per_response_total_tokens"} {
		if m := findMeasurement(t, f, name); m.Basis != "unavailable" || m.Reason == "" {
			t.Errorf("%s = %+v, want unavailable with reason", name, m)
		}
	}
}

func TestOverviewSummarizesRecordedToolActivity(t *testing.T) {
	o := overviewJSON(t, nil, finishedLog)
	f := findFinding(t, o, "tool-activity")
	assertMeasurement(t, f, "tool_calls", 3, "derived")
	assertMeasurement(t, f, "calls:exec", 2, "derived")
	assertMeasurement(t, f, "calls:spawn_agent", 1, "derived")
	assertMeasurement(t, f, "failed_tool_items", 1, "derived")
	// The failed item carries no call_id; it links to call_1, the one call
	// awaiting its output.
	fa := findFinding(t, o, "failed-attempts")
	assertMeasurement(t, fa, "failed_calls:exec", 1, "derived")
	assertMeasurement(t, fa, "subsequent_attempts", 1, "derived")
}

func assertUnavailable(t *testing.T, f finding, name string) {
	t.Helper()
	m := findMeasurement(t, f, name)
	if m.Basis != "unavailable" || m.Value != nil || m.Reason == "" {
		t.Errorf("%s.%s = %+v, want unavailable with a reason and no value", f.ID, name, m)
	}
}

func TestOverviewShowsAbsentCostEstimateAsUnavailable(t *testing.T) {
	o := overviewJSON(t, nil, finishedLog)
	assertUnavailable(t, findFinding(t, o, "cost-estimate"), "source_reported_cost_usd")
}

func TestOverviewShowsMissingMeasurementsAsUnavailable(t *testing.T) {
	o := overviewJSON(t, nil, "testdata/codex/sparse.jsonl")
	// The final turn has neither a completion nor an interrupt marker.
	if c := o.Coverage; c.TurnsStarted != 1 || c.TurnsInterrupted != 0 || c.TurnsWithoutOutcome != 1 {
		t.Errorf("coverage = %+v", o.Coverage)
	}
	timing := findFinding(t, o, "turn-timing")
	assertUnavailable(t, timing, "total_turn_duration_ms")
	assertUnavailable(t, timing, "longest_turn_duration_ms")
	tokens := findFinding(t, o, "token-usage")
	assertUnavailable(t, tokens, "total_tokens")
	assertUnavailable(t, tokens, "input_tokens")
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 0, "derived")
	assertUnavailable(t, findFinding(t, o, "cost-estimate"), "source_reported_cost_usd")
}

func TestOverviewTextShowsTheSameFindingsAsJSON(t *testing.T) {
	o := overviewJSON(t, nil, finishedLog)
	r := run(t, nil, "overview", finishedLog)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	for _, f := range o.Findings {
		for _, want := range []string{"[" + f.ID + "]", f.Summary, f.EvidenceCommand} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("text missing %q:\n%s", want, r.stdout)
			}
		}
	}
	for _, want := range []string{
		"total_tokens: 4500 tokens (recorded)",
		"elapsed_ms: 320500 ms (derived)",
		"source_reported_cost_usd: unavailable (Codex logs record no cost estimate)",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text missing %q:\n%s", want, r.stdout)
		}
	}
}

func TestOverviewResolvesSessionIDUnderCodexHome(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "11", "01")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(finishedLog)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-2026-11-01T10-00-00-01a20000-0000-7000-8000-000000000001.jsonl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	o := overviewJSON(t, map[string]string{"CODEX_HOME": home}, "01a20000-0000-7000-8000-000000000001")
	if len(o.Session.Logs) != 1 || o.Session.Logs[0] != path {
		t.Errorf("logs = %v, want %s", o.Session.Logs, path)
	}
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "total_tokens", 4500, "recorded")
	if want := "rundown evidence 01a20000-0000-7000-8000-000000000001 token-usage"; f.EvidenceCommand != want {
		t.Errorf("evidence command = %q, want %q", f.EvidenceCommand, want)
	}
}

func TestOverviewFailsForUnknownSession(t *testing.T) {
	r := run(t, map[string]string{"CODEX_HOME": t.TempDir()}, "overview", "--json", "01a2ffff-0000-7000-8000-000000000000")
	if r.code != 1 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
	if !strings.Contains(r.stderr, "no session") {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func TestInvalidInvocationsExitTwo(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"bogus"},
		{"overview"},
		{"overview", "--nope", finishedLog},
		{"evidence", finishedLog},
		{"overview", finishedLog, "extra"},
	} {
		r := run(t, nil, args...)
		if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "Usage:") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, r.code, r.stdout, r.stderr)
		}
	}
}

func TestOverviewDerivesTokenTotalsFromDistinctPerResponseRecords(t *testing.T) {
	// No cumulative counts; one per-response record is repeated and one
	// record is not valid JSON.
	o := overviewJSON(t, nil, "testdata/codex/per-response-only.jsonl")
	if o.Coverage.RecordsSkipped != 1 {
		t.Errorf("records_skipped = %d, want 1", o.Coverage.RecordsSkipped)
	}
	f := findFinding(t, overviewJSON(t, nil, withoutUnreadableLines(t, "testdata/codex/per-response-only.jsonl")), "token-usage")
	assertMeasurement(t, f, "total_tokens", 4500, "derived")
	assertMeasurement(t, f, "input_tokens", 4100, "derived")
	assertMeasurement(t, f, "output_tokens", 400, "derived")
	assertMeasurement(t, f, "responses", 3, "derived")
}

func TestOverviewQuotesEvidenceCommandForPathsWithSpaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(finishedLog)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout.jsonl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	o := overviewJSON(t, nil, path)
	f := findFinding(t, o, "elapsed-span")
	if want := "rundown evidence '" + path + "' elapsed-span"; f.EvidenceCommand != want {
		t.Errorf("evidence command = %q, want %q", f.EvidenceCommand, want)
	}
}

func TestOverviewAcceptsArgumentsAfterDoubleDash(t *testing.T) {
	r := run(t, nil, "overview", "--json", "--", finishedLog)
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
}

func TestOverviewListsLogsForAmbiguousSessionID(t *testing.T) {
	home := t.TempDir()
	const id = "01a20000-0000-7000-8000-000000000001"
	var paths []string
	for _, day := range []string{"01", "02"} {
		dir := filepath.Join(home, "sessions", "2026", "11", day)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "rollout-2026-11-"+day+"T10-00-00-"+id+".jsonl")
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	env := map[string]string{"CODEX_HOME": home}

	r := run(t, env, "overview", "--json", id)
	if r.code != 1 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		Outcome string `json:"outcome"`
		Session string `json:"session"`
		Matches []struct {
			Log string `json:"log"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out.Outcome != "ambiguous_session" || out.Session != id || len(out.Matches) != 2 ||
		out.Matches[0].Log != paths[0] || out.Matches[1].Log != paths[1] {
		t.Errorf("outcome = %+v", out)
	}
	// Refused, not merged: no overview is printed.
	if strings.Contains(r.stdout, `"findings"`) || strings.Contains(r.stdout, `"coverage"`) {
		t.Errorf("printed an overview for an ambiguous id: %s", r.stdout)
	}

	r = run(t, env, "overview", id)
	if r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, paths[0]) || !strings.Contains(r.stderr, paths[1]) {
		t.Errorf("text: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}
