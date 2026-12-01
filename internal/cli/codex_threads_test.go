package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	codexChildID  = "01a20000-0000-7000-8000-000000000030"
	codexReviewID = "01a20000-0000-7000-8000-000000000032"
)

func installCodexThread(t *testing.T, env map[string]string, id, fixture string) string {
	t.Helper()
	path := filepath.Join(env["CODEX_HOME"], "sessions", "2026", "11", "03", "rollout-2026-11-03T10-00-00-"+id+".jsonl")
	copyFile(t, "testdata/codex/"+fixture+".jsonl", path)
	return path
}

func TestCodexOverviewTotalsThreadUsageAndListsItsLog(t *testing.T) {
	env, root := installCodexLive(t, finishedLog)
	thread := installCodexThread(t, env, codexChildID, "subagent")
	for _, ref := range []string{codexLiveID, root} {
		t.Run(ref, func(t *testing.T) {
			o := overviewJSON(t, env, ref)
			if want := []string{root, thread}; !slices.Equal(o.Session.Logs, want) {
				t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
			}
			f := findFinding(t, o, "token-usage")
			assertMeasurement(t, f, "total_tokens", 5500, "derived")
			assertMeasurement(t, f, "subagent_runs", 1, "derived")
			assertMeasurement(t, f, "subagent_total_tokens", 1000, "derived")
			assertMeasurement(t, f, "main_thread_total_tokens", 4500, "derived")
			assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 3, "derived")
			assertMeasurement(t, findFinding(t, o, "failed-attempts"), "failed_calls", 1, "derived")
			if o.Coverage.TurnsStarted != 2 {
				t.Errorf("turns started = %d, want 2", o.Coverage.TurnsStarted)
			}
		})
	}
}

func TestCodexEvidenceNamesReviewThreadSource(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	review := installCodexThread(t, env, codexReviewID, "nested-review")
	r := run(t, env, "evidence", "--json", codexLiveID, "token-usage")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out evidenceResult
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	for _, item := range out.Evidence {
		if item.Log == review && strings.Contains(item.Detail, "guardian_review") {
			return
		}
	}
	t.Fatalf("no guardian_review evidence for %s in %+v", review, out.Evidence)
}

func TestCodexOverviewCountsForkAndNestedReviewOnce(t *testing.T) {
	env, root := installCodexLive(t, finishedLog)
	fork := installCodexThread(t, env, codexChildID, "subagent-fork")
	review := installCodexThread(t, env, codexReviewID, "nested-review")
	o := overviewJSON(t, env, codexLiveID)
	if want := []string{root, fork, review}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "total_tokens", 5700, "derived")
	assertMeasurement(t, f, "subagent_runs", 2, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 1200, "derived")
	assertMeasurement(t, f, "main_thread_total_tokens", 4500, "derived")
}

func TestCodexOverviewMakesTotalsUnavailableForAnIncompleteThread(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"unreadable", "records could not be read"},
		{"unreadable metadata", "no readable session_meta record"},
		{"unknown fork point", "subagent_history_start_ordinal 99"},
		{"missing fork point", "has no subagent_history_start_ordinal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := installCodexLive(t, finishedLog)
			thread := installCodexThread(t, env, codexChildID, "subagent-fork")
			data, err := os.ReadFile(thread)
			if err != nil {
				t.Fatal(err)
			}
			log := string(data)
			switch tc.name {
			case "unreadable":
				log += "{bad json\n"
			case "unreadable metadata":
				log = "{bad json\n"
			case "unknown fork point":
				log = strings.Replace(log, `"subagent_history_start_ordinal":2`, `"subagent_history_start_ordinal":99`, 1)
			case "missing fork point":
				log = strings.Replace(log, `,"subagent_history_start_ordinal":2`, "", 1)
			}
			if err := os.WriteFile(thread, []byte(log), 0o644); err != nil {
				t.Fatal(err)
			}
			o := overviewJSON(t, env, codexLiveID)
			f := findFinding(t, o, "token-usage")
			for _, name := range []string{"total_tokens", "subagent_runs", "subagent_total_tokens", "main_thread_total_tokens"} {
				assertUnavailable(t, f, name)
				if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, tc.reason) {
					t.Errorf("%s reason = %q, want %q", name, m.Reason, tc.reason)
				}
			}
		})
	}
}

func TestCodexOverviewCurrentMakesTotalsUnavailableWithThreads(t *testing.T) {
	env, _ := installCodexLive(t, codexLiveLog)
	installCodexThread(t, env, codexChildID, "subagent")
	o := overviewJSON(t, env, "current")
	f := findFinding(t, o, "token-usage")
	for _, name := range []string{"total_tokens", "subagent_runs", "subagent_total_tokens", "main_thread_total_tokens"} {
		assertUnavailable(t, f, name)
		if m := findMeasurement(t, f, name); !strings.Contains(m.Reason, "before the request turn") {
			t.Errorf("%s reason = %q, want it to mention the request turn", name, m.Reason)
		}
	}
	assertMeasurement(t, findFinding(t, o, "tool-activity"), "tool_calls", 3, "derived")
}

func TestCodexOverviewOfThreadByIDIncludesOnlyItsOwnUsage(t *testing.T) {
	env, _ := installCodexLive(t, finishedLog)
	fork := installCodexThread(t, env, codexChildID, "subagent-fork")
	installCodexThread(t, env, codexReviewID, "nested-review")
	o := overviewJSON(t, env, codexChildID)
	if want := []string{fork}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "total_tokens", 1000, "recorded")
	assertMeasurement(t, f, "subagent_runs", 0, "derived")
}
