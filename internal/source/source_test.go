package source_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/source"
)

func TestFailedSessionListingIsASessionGapOfUnknownPlacement(t *testing.T) {
	home := t.TempDir()
	sessions := filepath.Join(home, "sessions")
	blocked := filepath.Join(sessions, "2026")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "rollout.jsonl")
	rollout := `{"timestamp":"2026-11-01T10:00:00Z","type":"session_meta","payload":{"id":"root"}}` + "\n" +
		`{"timestamp":"2026-11-01T10:00:01Z","type":"token_usage_record","payload":{"response_id":"r","usage":{"input_tokens":9,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":1,"total_tokens":10}}}` + "\n"
	if err := os.WriteFile(log, []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
	if _, err := os.ReadDir(blocked); err == nil {
		t.Skip("directory permissions are not enforced here")
	}

	s, _, err := source.Load(log, func(k string) string {
		if k == "CODEX_HOME" {
			return home
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Accounting.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want the failed listing's", s.Accounting.Gaps)
	}
	g := s.Accounting.Gaps[0]
	if g.Ref.Log != sessions || g.Placement != accounting.Unknown(g.Reason) || !strings.Contains(g.Reason, "search "+sessions) {
		t.Errorf("gap = %+v, want a gap of unknown placement on %s naming the failed search", g, sessions)
	}
	if s.UsageUnavailableReason != g.Reason {
		t.Errorf("usage unavailable reason = %q, want %q", s.UsageUnavailableReason, g.Reason)
	}

	var b accounting.Builder
	for _, c := range s.Accounting.Calls {
		b.AddModelCall(c.ModelCall)
	}
	for _, g := range s.Accounting.Gaps {
		b.AddGap(g.Gap)
	}
	a := b.Build()
	if v := a.Totals(accounting.MainThread()).Total; v.Basis == accounting.Unavailable || v.N != 10 {
		t.Errorf("main thread total = %+v, want 10: its own log was read", v)
	}
	if v := a.Totals(accounting.Session()).Total; v.Basis != accounting.Unavailable || !strings.Contains(v.Reason, "search "+sessions) {
		t.Errorf("session total = %+v, want unavailable naming the failed search", v)
	}
}
