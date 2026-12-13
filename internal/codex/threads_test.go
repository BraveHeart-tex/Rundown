package codex_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

func TestNestedThreadRetainsCoveredRootAndImmediateSpawnTurns(t *testing.T) {
	root := codexFixture("spawn-root.jsonl")
	parent := codexFixture("spawn-early.jsonl")
	nested := codexFixture("spawn-nested-early.jsonl")
	for _, before := range []int{0, 6} {
		session, err := codex.ReadBefore(root, before)
		if err != nil {
			t.Fatal(err)
		}
		if before != 0 {
			session.Cutoff = &analysis.Cutoff{TurnID: "turn-request", Ref: logref.Ref{Log: root, Line: before}}
		}
		codex.ReadThreads(session, []string{nested, parent})
		run := runFromLog(t, session, nested)
		if run.CallID != "call_nested_early" || run.Turn == nil || run.Turn.ID != "turn-early" {
			t.Errorf("cutoff %d: immediate spawn = %+v, want call_nested_early in turn-early", before, run)
		}
		if run.RootTurn != session.Turns[0] || run.RootTurnUnavailableReason != "" {
			t.Errorf("cutoff %d: root turn = %+v, reason = %q, want the selected session's turn-root", before, run.RootTurn, run.RootTurnUnavailableReason)
		}
	}
}

func TestThreadRetainsReasonWhenRootSpawnTurnIsUnresolved(t *testing.T) {
	root := codexFixture("spawn-root.jsonl")
	parent := codexFixture("spawn-early.jsonl")
	nested := codexFixture("spawn-nested-early.jsonl")
	data, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	ambiguousRoot := filepath.Join(t.TempDir(), "ambiguous.jsonl")
	ambiguous := string(data) + `{"timestamp":"2026-11-01T10:00:10Z","type":"response_item","payload":{"type":"function_call_output","call_id":"call_late","output":"{\"task_name\":\"/root/early\"}"}}` + "\n"
	if err := os.WriteFile(ambiguousRoot, []byte(ambiguous), 0600); err != nil {
		t.Fatal(err)
	}
	rootWithoutStart := filepath.Join(t.TempDir(), "no-root-start.jsonl")
	withoutStart := strings.Replace(string(data), `"type":"task_started","turn_id":"turn-root"`, `"type":"turn_context","turn_id":"turn-root"`, 1)
	if err := os.WriteFile(rootWithoutStart, []byte(withoutStart), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, root, reason string
		logs               []string
		verifiedParent     bool
	}{
		{"missing parent", root, "immediate parent rollout could not be verified", []string{nested}, false},
		{"ambiguous ancestor", ambiguousRoot, "ambiguous spawn_agent match", []string{parent, nested}, true},
		{"missing root turn", rootWithoutStart, "root spawn call has no covered turn", []string{parent, nested}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, err := codex.Read(tc.root)
			if err != nil {
				t.Fatal(err)
			}
			codex.ReadThreads(session, tc.logs)
			run := runFromLog(t, session, nested)
			if run.RootTurn != nil || !strings.Contains(run.RootTurnUnavailableReason, tc.reason) {
				t.Errorf("root turn = %+v, reason = %q, want unresolved with %q", run.RootTurn, run.RootTurnUnavailableReason, tc.reason)
			}
			if tc.verifiedParent && (run.CallID != "call_nested_early" || run.UnlinkedReason != "") {
				t.Errorf("immediate spawn = %+v, want the verified call_nested_early link", run)
			}
		})
	}
}

func runFromLog(t *testing.T, session *analysis.Session, log string) *analysis.SubagentRun {
	t.Helper()
	for _, run := range session.SubagentRuns {
		if run.Log == log {
			return run
		}
	}
	t.Fatalf("no run from %s", log)
	return nil
}
