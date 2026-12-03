package claude_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/claude"
)

func writeLog(t *testing.T, records string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(records), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadDeduplicatesMainThreadResponsesByTurn(t *testing.T) {
	path := writeLog(t, `{"type":"assistant","sessionId":"session-1","timestamp":"2026-11-02T09:00:00Z","message":{"id":"msg_pre","usage":{"input_tokens":1,"output_tokens":1}}}
{"type":"user","timestamp":"2026-11-02T09:00:02Z","promptId":"turn_dev","message":{"content":"Start work"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_dev","usage":{"input_tokens":2,"output_tokens":1}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:03Z","message":{"id":"msg_dev","usage":{"input_tokens":2,"output_tokens":3}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:04Z","message":{"id":"msg_dev","stop_reason":"end_turn"}}
{"type":"user","timestamp":"2026-11-02T09:00:05Z","promptId":"turn_injected","origin":{"kind":"task-notification"},"message":{"content":"Background work finished"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:06Z","requestId":"req_injected","message":{"usage":{"input_tokens":4,"output_tokens":2}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:07Z","requestId":"req_injected","message":{"usage":{"input_tokens":4,"output_tokens":5}}}
{"type":"assistant","isSidechain":true,"timestamp":"2026-11-02T09:00:08Z","message":{"id":"msg_side","usage":{"input_tokens":6,"output_tokens":7}}}
`)
	session, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	responses := session.MainThreadResponses
	if len(responses) != 3 {
		t.Fatalf("got %d main-thread responses, want 3", len(responses))
	}
	pre := responses[0]
	if pre.ResponseID != "msg_pre" || pre.Ref.Log != path || pre.Ref.Line != 1 || pre.Turn != nil || pre.TurnUnlinkedReason != "" {
		t.Errorf("pre-turn response = %+v", pre)
	}
	if len(session.Turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(session.Turns))
	}
	dev, injected := responses[1], responses[2]
	if dev.ResponseID != "msg_dev" || dev.Turn != session.Turns[0] || dev.Turn.ID != "turn_dev" || dev.Turn.Injected {
		t.Errorf("developer response = %+v", dev)
	}
	if dev.Usage == nil || dev.Usage.Line != 4 || dev.Usage.Usage.Output != 3 {
		t.Errorf("developer usage = %+v, want final reported output 3 at line 4", dev.Usage)
	}
	if injected.ResponseID != "req_injected" || injected.Turn != session.Turns[1] || injected.Turn.ID != "turn_injected" || !injected.Turn.Injected {
		t.Errorf("injected response = %+v", injected)
	}
	if injected.Usage == nil || injected.Usage.Line != 8 || injected.Usage.Usage.Output != 5 {
		t.Errorf("injected usage = %+v, want final reported output 5 at line 8", injected.Usage)
	}
}

func TestReadLeavesConflictingResponseOwnershipUnresolved(t *testing.T) {
	path := writeLog(t, `{"type":"user","sessionId":"session-1","timestamp":"2026-11-02T09:00:00Z","promptId":"turn_first","message":{"content":"Start work"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","message":{"id":"msg_1","usage":{"output_tokens":1}}}
{"type":"user","timestamp":"2026-11-02T09:00:02Z","promptId":"turn_second","message":{"content":"Continue work"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:03Z","message":{"id":"msg_1","usage":{"output_tokens":2}}}
{"type":"assistant","timestamp":"2026-11-02T09:00:04Z","message":{"id":"msg_1","usage":{"output_tokens":3}}}
`)
	session, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.MainThreadResponses) != 1 {
		t.Fatalf("got %d main-thread responses, want 1", len(session.MainThreadResponses))
	}
	response := session.MainThreadResponses[0]
	if response.Turn != nil || response.TurnUnlinkedReason == "" {
		t.Errorf("conflicting response = %+v, want nil turn and an attribution reason", response)
	}
	if response.Usage == nil || response.Usage.Usage.Output != 3 {
		t.Errorf("conflicting response usage = %+v, want final reported output 3", response.Usage)
	}

	covered, err := claude.ReadBefore(path, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(covered.MainThreadResponses) != 1 || len(covered.Turns) != 1 {
		t.Fatalf("cutoff covered %d responses and %d turns, want 1 each", len(covered.MainThreadResponses), len(covered.Turns))
	}
	response = covered.MainThreadResponses[0]
	if response.Turn != covered.Turns[0] || response.TurnUnlinkedReason != "" {
		t.Errorf("covered response = %+v, want first turn and no attribution reason", response)
	}
	if response.Usage == nil || response.Usage.Usage.Output != 1 {
		t.Errorf("covered response usage = %+v, want covered output 1", response.Usage)
	}
}

func TestReadRetainsModelResponseWithoutUsage(t *testing.T) {
	path := writeLog(t, `{"type":"user","sessionId":"session-1","timestamp":"2026-11-02T09:00:00Z","promptId":"turn_first","message":{"content":"Start work"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:01Z","requestId":"req_1","message":{"content":[{"type":"text","text":"Model response"}]}}
{"type":"assistant","timestamp":"2026-11-02T09:00:02Z","requestId":"req_1","message":{"content":[{"type":"text","text":"Final block"}]}}
{"type":"user","timestamp":"2026-11-02T09:00:03Z","promptId":"turn_second","message":{"content":"Continue work"}}
{"type":"assistant","timestamp":"2026-11-02T09:00:04Z","message":{"id":"msg_synthetic","model":"<synthetic>","content":[{"type":"text","text":"Local status"}]}}
{"type":"assistant","timestamp":"2026-11-02T09:00:05Z","message":{"content":[{"type":"text","text":"Local status without an ID"}]}}
`)
	session, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.MainThreadResponses) != 1 || len(session.Turns) != 2 {
		t.Fatalf("got %d main-thread responses and %d turns, want 1 and 2", len(session.MainThreadResponses), len(session.Turns))
	}
	response := session.MainThreadResponses[0]
	if response.ResponseID != "req_1" || response.Ref.Line != 2 || response.Turn != session.Turns[0] || response.Usage != nil {
		t.Errorf("response = %+v, want one response for the first turn with unavailable usage", response)
	}
}
