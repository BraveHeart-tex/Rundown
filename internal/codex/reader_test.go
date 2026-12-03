package codex_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/codex"
)

func TestResponseUsageFollowsCoveredTurn(t *testing.T) {
	path := writeRollout(t,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}`,
		`"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1"}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-2"}`,
		`"type":"token_usage_record","payload":{"response_id":"resp_late","turn_id":"turn-1","usage":{"total_tokens":12}}`,
		`"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-2"}`,
		`"type":"token_usage_record","payload":{"response_id":"resp_legacy","usage":{"total_tokens":7}}`,
	)
	session, err := codex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Responses) != 2 {
		t.Fatalf("responses = %+v, want two", session.Responses)
	}
	late, legacy := session.Responses[0], session.Responses[1]
	if late.RecordedTurnID != "turn-1" || late.Turn != session.Turns[0] || late.Usage.Total != 12 {
		t.Errorf("late usage = %+v, want 12 tokens owned by turn-1", late)
	}
	if legacy.RecordedTurnID != "" || legacy.Turn != session.Turns[1] || legacy.Usage.Total != 7 {
		t.Errorf("legacy usage = %+v, want 7 tokens owned by turn-2", legacy)
	}
}

func writeRollout(t *testing.T, records ...string) string {
	t.Helper()
	var log strings.Builder
	for i, record := range records {
		fmt.Fprintf(&log, "{\"timestamp\":\"2026-11-01T10:00:00Z\",\"ordinal\":%d,%s}\n", i, record)
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(log.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResponseUsageRequiresUniqueCoveredOwnership(t *testing.T) {
	path := writeRollout(t,
		`"type":"session_meta","payload":{"id":"thread","source":{"subagent":{}},"subagent_history_start_ordinal":2}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"inherited"}`,
		`"type":"token_usage_record","payload":{"response_id":"outside_span","usage":{"total_tokens":1}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"duplicate"}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"duplicate"}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"covered"}`,
		`"type":"token_usage_record","payload":{"response_id":"missing","turn_id":"unknown","usage":{"total_tokens":2}}`,
		`"type":"token_usage_record","payload":{"response_id":"ambiguous","turn_id":"duplicate","usage":{"total_tokens":3}}`,
		`"type":"token_usage_record","payload":{"response_id":"replayed","turn_id":"inherited","usage":{"total_tokens":4}}`,
		`"type":"token_usage_record","payload":{"response_id":"cutoff","turn_id":"request","usage":{"total_tokens":5}}`,
		`"type":"token_usage_record","payload":{"response_id":"conflict","turn_id":"covered","usage":{"total_tokens":6}}`,
		`"type":"token_usage_record","payload":{"response_id":"conflict","turn_id":"duplicate","usage":{"total_tokens":60}}`,
		`"type":"token_usage_record","payload":{"response_id":"recovered","usage":{"total_tokens":7}}`,
		`"type":"token_usage_record","payload":{"response_id":"recovered","turn_id":"covered"}`,
		`"type":"token_usage_record","payload":{"response_id":"multiple_spans","usage":{"total_tokens":8}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"last-covered"}`,
		`"type":"token_usage_record","payload":{"response_id":"multiple_spans","usage":{"total_tokens":8}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"request"}`,
	)
	session, err := codex.ReadBefore(path, 18)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		responseID, recordedID, reason string
	}{
		{"outside_span", "", "no unique covered log-order span"},
		{"missing", "unknown", "no unique covered start"},
		{"ambiguous", "duplicate", "no unique covered start"},
		{"replayed", "inherited", "no unique covered start"},
		{"cutoff", "request", "no unique covered start"},
		{"conflict", "", "conflicting turn IDs"},
		{"recovered", "covered", ""},
		{"multiple_spans", "", "no unique covered log-order span"},
	}
	if len(session.Responses) != len(want) {
		t.Fatalf("responses = %+v, want %d", session.Responses, len(want))
	}
	for i, expected := range want {
		record := session.Responses[i]
		if record.ResponseID != expected.responseID || record.RecordedTurnID != expected.recordedID || record.Usage.Total != int64(i+1) {
			t.Errorf("response %d = %+v, want %s with %d tokens and recorded ID %q", i, record, expected.responseID, i+1, expected.recordedID)
		}
		if expected.reason != "" {
			if record.Turn != nil || !strings.Contains(record.TurnUnavailableReason, expected.reason) {
				t.Errorf("%s: turn = %+v, reason = %q, want unresolved with %q", expected.responseID, record.Turn, record.TurnUnavailableReason, expected.reason)
			}
		} else if record.Turn == nil || record.Turn.ID != "covered" || record.TurnUnavailableReason != "" {
			t.Errorf("%s: turn = %+v, reason = %q, want covered turn", expected.responseID, record.Turn, record.TurnUnavailableReason)
		}
	}
}

func TestCumulativeOnlyUsageLeavesResponsesAbsent(t *testing.T) {
	session, err := codex.Read(codexFixture("cumulative-only.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if session.Cumulative == nil || session.Cumulative.Usage.Total != 4500 || session.Cumulative.Line != 19 {
		t.Errorf("cumulative usage = %+v, want 4500 tokens from line 19", session.Cumulative)
	}
	if len(session.Responses) != 0 {
		t.Errorf("responses = %+v, want no per-response values", session.Responses)
	}
}

func codexFixture(name string) string {
	return filepath.Join("..", "cli", "testdata", "codex", name)
}
