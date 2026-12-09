package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	codexFinishedID      = "01a20000-0000-7000-8000-000000000001"
	claudeInterruptedID  = "7c1a0000-0000-4000-8000-000000000011"
	claudeInterruptedLog = "testdata/claude/interrupted.jsonl"
)

type cell struct {
	Value  any    `json:"value"`
	Basis  string `json:"basis"`
	Reason string `json:"reason"`
	Absent bool   `json:"absent"`
}

type compareRow struct {
	Name       string `json:"name"`
	Unit       string `json:"unit"`
	Differs    bool   `json:"differs"`
	Comparable bool   `json:"comparable"`
	Cells      []cell `json:"cells"`
}

type comparison struct {
	Sessions []struct {
		Session  json.RawMessage `json:"session"`
		Coverage json.RawMessage `json:"coverage"`
	} `json:"sessions"`
	Findings []struct {
		ID               string       `json:"id"`
		Title            string       `json:"title"`
		EvidenceCommands []string     `json:"evidence_commands"`
		Rows             []compareRow `json:"rows"`
	} `json:"findings"`
	Recurring recurring `json:"recurring"`
}

type recurring struct {
	Tools []struct {
		Tool     string `json:"tool"`
		Sessions []struct {
			ID               string      `json:"id"`
			RepeatedFailures json.Number `json:"repeated_failures"`
			EvidenceCommand  string      `json:"evidence_command"`
		} `json:"sessions"`
	} `json:"tools"`
	NotCovered []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	} `json:"not_covered"`
}

func compareJSON(t *testing.T, env map[string]string, refs ...string) comparison {
	t.Helper()
	r := run(t, env, append([]string{"compare", "--json"}, refs...)...)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	dec.UseNumber()
	var c comparison
	if err := dec.Decode(&c); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	return c
}

// copyFixture installs a testdata log where id lookup finds it: a Codex
// rollout file under codexHome, or a Claude Code project log under claudeDir.
func copyFixture(t *testing.T, src, path string) string {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// comparedSessionRoots installs the finished Codex fixture and the
// interrupted Claude Code fixture in session roots so ids resolve.
func comparedSessionRoots(t *testing.T) (env map[string]string, claudeLog string) {
	t.Helper()
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	copyFixture(t, finishedLog, filepath.Join(codexHome, "sessions", "2026", "11", "01", "rollout-2026-11-01T10-00-00-"+codexFinishedID+".jsonl"))
	claudeLog = copyFixture(t, claudeInterruptedLog, filepath.Join(claudeDir, "projects", "-work-example", claudeInterruptedID+".jsonl"))
	return lastEnv(codexHome, claudeDir, nil), claudeLog
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestCompareKeepsEachSessionsOverview checks that each session's identity,
// coverage and cells equal its own overview, in ref order, and that a
// measurement one session lacks is absent there rather than zero.
func TestCompareKeepsEachSessionsOverview(t *testing.T) {
	env, _ := comparedSessionRoots(t)
	refs := []string{codexFinishedID, claudeInterruptedID}
	c := compareJSON(t, env, refs...)

	if len(c.Sessions) != len(refs) {
		t.Fatalf("got %d sessions, want %d", len(c.Sessions), len(refs))
	}
	overviews := make([]overview, len(refs))
	for i, ref := range refs {
		overviews[i] = overviewJSON(t, env, ref)
		var id struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(c.Sessions[i].Session, &id); err != nil || id.ID != ref {
			t.Errorf("sessions[%d].session.id = %q, want %q (ref order)", i, id.ID, ref)
		}
		if got, want := mustJSON(t, json.RawMessage(c.Sessions[i].Session)), mustJSON(t, overviews[i].Session); !jsonEqual(t, got, want) {
			t.Errorf("sessions[%d].session = %s, want overview %s", i, got, want)
		}
		if got, want := mustJSON(t, json.RawMessage(c.Sessions[i].Coverage)), mustJSON(t, overviews[i].Coverage); !jsonEqual(t, got, want) {
			t.Errorf("sessions[%d].coverage = %s, want overview %s", i, got, want)
		}
	}

	var execRow bool
	for fi, f := range c.Findings {
		for _, row := range f.Rows {
			for i, o := range overviews {
				var want *measurement
				for _, m := range o.Findings[fi].Measurements {
					if m.Name == row.Name {
						want = &m
					}
				}
				got := row.Cells[i]
				switch {
				case want == nil && !got.Absent:
					t.Errorf("%s %s cell %d = %+v, want absent", f.ID, row.Name, i, got)
				case want != nil && (got.Absent || fmt.Sprint(got.Value) != fmt.Sprint(want.Value) || got.Basis != want.Basis || got.Reason != want.Reason):
					t.Errorf("%s %s cell %d = %+v, want overview %+v", f.ID, row.Name, i, got, *want)
				}
			}
			if f.ID == "failed-attempts" && row.Name == "failed_calls:exec" {
				execRow = true
				if fmt.Sprint(row.Cells[0].Value) != "1" || !row.Cells[1].Absent || row.Cells[1].Value != nil {
					t.Errorf("failed_calls:exec cells = %+v, want 1 and absent", row.Cells)
				}
			}
		}
		for i, o := range overviews {
			for _, m := range o.Findings[fi].Measurements {
				if !hasRow(f.Rows, m.Name) {
					t.Errorf("%s: no row for session %d's %s", f.ID, i, m.Name)
				}
			}
		}
	}
	if !execRow {
		t.Error("no failed_calls:exec row")
	}
}

func hasRow(rows []compareRow, name string) bool {
	for _, r := range rows {
		if r.Name == name {
			return true
		}
	}
	return false
}

func jsonEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

// TestCompareFlagsOnlyFullyAvailableUnequalRows checks the differs and
// comparable rules on a sparse session, whose unavailable values must never be
// flagged or marked comparable.
func TestCompareFlagsOnlyFullyAvailableUnequalRows(t *testing.T) {
	c := compareJSON(t, nil, "testdata/codex/sparse.jsonl", finishedLog)

	kinds := map[string]bool{}
	for _, f := range c.Findings {
		for _, row := range f.Rows {
			available := true
			for _, cl := range row.Cells {
				if cl.Absent || cl.Basis == "unavailable" {
					available = false
				}
			}
			equal := fmt.Sprint(row.Cells[0].Value) == fmt.Sprint(row.Cells[1].Value)
			want := available && !equal
			if row.Differs != want {
				t.Errorf("%s %s differs = %v, want %v (cells %+v)", f.ID, row.Name, row.Differs, want, row.Cells)
			}
			if row.Comparable != available {
				t.Errorf("%s %s comparable = %v, want %v (cells %+v)", f.ID, row.Name, row.Comparable, available, row.Cells)
			}
			switch {
			case !available:
				kinds["unavailable or absent"] = true
			case equal:
				kinds["equal"] = true
			default:
				kinds["unequal"] = true
			}
		}
	}
	for _, k := range []string{"unavailable or absent", "equal", "unequal"} {
		if !kinds[k] {
			t.Errorf("no %s row; the fixture no longer exercises it", k)
		}
	}
}

// TestCompareEvidenceCommandsNameEachSessionsFullID runs every listed
// evidence command and checks it returns that session's evidence.
func TestCompareEvidenceCommandsNameEachSessionsFullID(t *testing.T) {
	env, _ := comparedSessionRoots(t)
	ids := []string{codexFinishedID, claudeInterruptedID}
	c := compareJSON(t, env, "01a2", "7c1a")

	for _, f := range c.Findings {
		if len(f.EvidenceCommands) != len(ids) {
			t.Fatalf("%s: %d evidence commands, want %d", f.ID, len(f.EvidenceCommands), len(ids))
		}
		for i, cmd := range f.EvidenceCommands {
			if want := "rundown evidence " + ids[i] + " " + f.ID; cmd != want {
				t.Errorf("%s evidence command %d = %q, want %q", f.ID, i, cmd, want)
				continue
			}
			args := append(strings.Fields(cmd)[1:], "--json")
			got := run(t, env, args...)
			want := run(t, env, "evidence", "--json", ids[i], f.ID)
			if got.code != 0 || got.stdout != want.stdout {
				t.Errorf("%q: exit %d, stdout differs from rundown evidence %s %s", cmd, got.code, ids[i], f.ID)
			}
		}
	}
}

// TestCompareExcludesInterruptedTurnsFromTiming checks the interrupted
// session's timed turns count only its completed turns.
func TestCompareExcludesInterruptedTurnsFromTiming(t *testing.T) {
	c := compareJSON(t, nil, finishedLog, claudeInterruptedLog)
	var cov struct {
		TurnsCompleted   int `json:"turns_completed"`
		TurnsInterrupted int `json:"turns_interrupted"`
	}
	if err := json.Unmarshal(c.Sessions[1].Coverage, &cov); err != nil {
		t.Fatal(err)
	}
	if cov.TurnsInterrupted == 0 {
		t.Fatal("fixture has no interrupted turn")
	}
	for _, f := range c.Findings {
		for _, row := range f.Rows {
			if f.ID == "turn-timing" && row.Name == "timed_turns" {
				if got := fmt.Sprint(row.Cells[1].Value); got != fmt.Sprint(cov.TurnsCompleted) {
					t.Errorf("timed_turns = %s, want %d completed turns", got, cov.TurnsCompleted)
				}
				return
			}
		}
	}
	t.Fatal("no timed_turns row")
}

func TestCompareRejectsInvalidInvocations(t *testing.T) {
	for name, refs := range map[string][]string{
		"one session":  {finishedLog},
		"six sessions": {finishedLog, finishedLog, finishedLog, finishedLog, finishedLog, finishedLog},
		"current":      {finishedLog, "current"},
	} {
		t.Run(name, func(t *testing.T) {
			r := run(t, nil, append([]string{"compare", "--json"}, refs...)...)
			if r.code != 2 || r.stdout != "" || r.stderr == "" {
				t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
			}
		})
	}
}

func TestCompareRejectsDuplicateSession(t *testing.T) {
	env, claudeLog := comparedSessionRoots(t)
	r := run(t, env, "compare", "--json", claudeInterruptedID, claudeLog)
	if r.code != 1 || !strings.Contains(r.stderr, claudeInterruptedID) {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		Outcome string   `json:"outcome"`
		Session string   `json:"session"`
		Refs    []string `json:"refs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out.Outcome != "duplicate_session" || out.Session != claudeInterruptedID || !reflect.DeepEqual(out.Refs, []string{claudeInterruptedID, claudeLog}) {
		t.Errorf("outcome = %+v", out)
	}
}

func TestCompareReportsAmbiguousRef(t *testing.T) {
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	writeCodexLog(t, codexHome, "abc00001", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:30:00Z")
	writeClaudeLog(t, claudeDir, "-work-a", "abc00002", "/work/a", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")

	r := run(t, lastEnv(codexHome, claudeDir, nil), "compare", "--json", finishedLog, "abc")
	if r.code != 1 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		Outcome string `json:"outcome"`
		Session string `json:"session"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out.Outcome != "ambiguous_session" || out.Session != "abc" {
		t.Errorf("outcome = %+v, want ambiguous_session for abc", out)
	}
}

// TestCompareMarksRowsWithAbsentCellsNotComparable checks that a row whose
// absent cells leave one value is not comparable and does not differ, so its
// differs false is not read as equal.
func TestCompareMarksRowsWithAbsentCellsNotComparable(t *testing.T) {
	c := compareJSON(t, nil, "testdata/codex/sparse.jsonl", finishedLog, codexFailuresLog)

	for _, f := range c.Findings {
		for _, row := range f.Rows {
			if f.ID != "failed-attempts" || row.Name != "failed_calls:exec_command" {
				continue
			}
			if !row.Cells[0].Absent || !row.Cells[1].Absent || row.Cells[2].Absent || fmt.Sprint(row.Cells[2].Value) != "2" {
				t.Fatalf("cells = %+v, want absent, absent, 2; the fixtures no longer exercise this row", row.Cells)
			}
			if row.Comparable || row.Differs {
				t.Errorf("comparable = %v, differs = %v, want both false", row.Comparable, row.Differs)
			}
			return
		}
	}
	t.Fatal("no failed-attempts failed_calls:exec_command row")
}

// TestCompareTextShowsTheSameRows checks each JSON row's name, cells and
// differs flag appear in the text output, and that schema_version does not.
func TestCompareTextShowsTheSameRows(t *testing.T) {
	refs := []string{"testdata/codex/sparse.jsonl", finishedLog, claudeInterruptedLog}
	c := compareJSON(t, nil, refs...)
	r := run(t, nil, append([]string{"compare"}, refs...)...)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	if strings.Contains(r.stdout, "schema_version") {
		t.Error("text output shows schema_version")
	}
	for _, f := range c.Findings {
		if !strings.Contains(r.stdout, f.Title+" ["+f.ID+"]") {
			t.Errorf("stdout missing finding %s", f.ID)
		}
		for _, row := range f.Rows {
			var cells []string
			for _, cl := range row.Cells {
				switch {
				case cl.Absent:
					cells = append(cells, "absent")
				case cl.Basis == "unavailable":
					cells = append(cells, "unavailable")
				default:
					cells = append(cells, fmt.Sprint(cl.Value))
				}
			}
			name := row.Name
			if row.Unit != "" {
				name += " (" + row.Unit + ")"
			}
			line := "  - " + name + ": " + strings.Join(cells, " | ")
			if row.Differs {
				line += " differs"
			}
			if !strings.Contains(r.stdout, line+"\n") {
				t.Errorf("stdout missing row line %q", line)
			}
		}
	}
}

const (
	claudeFailuresID      = "7c1a0000-0000-4000-8000-000000000002"
	claudeRepeatedID      = "7c1a0000-0000-4000-8000-000000000004"
	codexUnlinkedLog      = "testdata/codex/parallel-failure.jsonl"
	codexUnlinkedID       = "01a20000-0000-7000-8000-0000000000f2"
	codexUnlinkedReason   = "1 of 1 failed tool results link to no recorded tool call"
	failedAttemptsCommand = "rundown evidence %s failed-attempts"
)

// TestCompareListsToolsRepeatedInSeveralSessions checks a tool that failed
// at least twice in one turn in two sessions is listed with both, while a
// tool repeated in one session (Read in repeated.jsonl) or failing once per
// turn (Read in failures.jsonl) is not.
func TestCompareListsToolsRepeatedInSeveralSessions(t *testing.T) {
	c := compareJSON(t, nil, claudeFailuresLog, claudeRepeatedLog)

	want := `{"tools":[{"tool":"Bash","sessions":[` +
		`{"id":"` + claudeFailuresID + `","repeated_failures":2,"evidence_command":"` + fmt.Sprintf(failedAttemptsCommand, claudeFailuresLog) + `"},` +
		`{"id":"` + claudeRepeatedID + `","repeated_failures":3,"evidence_command":"` + fmt.Sprintf(failedAttemptsCommand, claudeRepeatedLog) + `"}]}],` +
		`"not_covered":[]}`
	if got := mustJSON(t, c.Recurring); !jsonEqual(t, got, want) {
		t.Errorf("recurring = %s\nwant %s", got, want)
	}
}

// TestCompareExcludesUncoveredSessionsFromRecurrence checks a session whose
// failed attempts are unavailable is named as not covered and counts toward
// no tool, so Bash, repeated in one covered session, is not listed.
func TestCompareExcludesUncoveredSessionsFromRecurrence(t *testing.T) {
	c := compareJSON(t, nil, claudeFailuresLog, codexUnlinkedLog)

	want := `{"tools":[],"not_covered":[{"id":"` + codexUnlinkedID + `","reason":"` + codexUnlinkedReason + `"}]}`
	if got := mustJSON(t, c.Recurring); !jsonEqual(t, got, want) {
		t.Errorf("recurring = %s\nwant %s", got, want)
	}
}

func TestCompareTextShowsRecurringTools(t *testing.T) {
	r := run(t, nil, "compare", claudeFailuresLog, claudeRepeatedLog, codexUnlinkedLog)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	for _, line := range []string{
		"\nRecurring repeated failures\n",
		"  - Bash: [1] 2 | [2] 3\n",
		"  not covered [3] " + codexUnlinkedID + ": " + codexUnlinkedReason + "\n",
	} {
		if !strings.Contains(r.stdout, line) {
			t.Errorf("stdout missing %q\n%s", line, r.stdout)
		}
	}

	r = run(t, nil, "compare", claudeFailuresLog, finishedLog)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	if line := "\nRecurring repeated failures\n  No tool failed at least twice in one turn in 2 or more sessions.\n"; !strings.Contains(r.stdout, line) {
		t.Errorf("stdout missing %q\n%s", line, r.stdout)
	}
}
