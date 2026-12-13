package codex_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
)

func read(t *testing.T, path string) *analysis.Session {
	t.Helper()
	s, err := codex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// wantAmount asserts one amount: present with n and basis, or absent.
func wantAmount(t *testing.T, name string, a accounting.Amount, n int64, basis accounting.Basis) {
	t.Helper()
	if v := a.Value(); v.Basis != basis || (basis != accounting.Unavailable && v.N != n) {
		t.Errorf("%s = %+v, want %d %s", name, v, n, basis)
	}
}

func wantAbsent(t *testing.T, name string, a accounting.Amount, reasonPart string) {
	t.Helper()
	v := a.Value()
	if v.Basis != accounting.Unavailable || !strings.Contains(v.Reason, reasonPart) {
		t.Errorf("%s = %+v, want absent with a reason naming %q", name, v, reasonPart)
	}
}

func TestReadStatesEachResponseOnceAsALogScopedCall(t *testing.T) {
	s := read(t, writeRollout(t,
		`"type":"token_usage_record","payload":{"response_id":"resp_a","usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":10,"output_tokens":5,"reasoning_output_tokens":2,"total_tokens":105}}`,
		`"type":"token_usage_record","payload":{"response_id":"resp_a","usage":{"input_tokens":900,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":90,"total_tokens":990}}`,
		`"type":"token_usage_record","payload":{"usage":{"input_tokens":7,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":1,"total_tokens":8}}`,
		`"type":"token_usage_record","payload":{"usage":{"input_tokens":7,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":1,"total_tokens":8}}`,
		`"type":"token_usage_record","payload":{"response_id":"resp_empty"}`,
		`"type":"token_usage_record","payload":{"turn_id":"t1"}`,
	))
	calls := s.Accounting.Calls
	if len(calls) != 4 {
		t.Fatalf("got %d calls, want 4: the repeated response once, two without a response_id, and the one without usage", len(calls))
	}
	a := calls[0]
	if a.ID != "resp_a" || a.SessionWide || a.Scope != accounting.MainLog() || a.Ref.Line != 1 || a.Run != nil {
		t.Errorf("repeated response = id %q session-wide %v scope %v line %d, want resp_a identified within its log from line 1", a.ID, a.SessionWide, a.Scope, a.Ref.Line)
	}
	wantAmount(t, "input", a.Usage.Input, 100, accounting.Recorded)
	wantAmount(t, "cached", a.Usage.CachedInput, 40, accounting.Recorded)
	wantAmount(t, "cache writes", a.Usage.CacheWriteInput, 10, accounting.Recorded)
	wantAmount(t, "uncached", a.Usage.UncachedInput, 50, accounting.Derived)
	wantAmount(t, "output", a.Usage.Output, 5, accounting.Recorded)
	wantAmount(t, "reasoning", a.Usage.ReasoningOutput, 2, accounting.Recorded)
	wantAmount(t, "total", a.Usage.Total, 105, accounting.Recorded)

	for i, c := range calls[1:3] {
		if c.ID != "" || c.SessionWide || c.Ref.Line != 3+i {
			t.Errorf("usage without response_id %d = id %q session-wide %v line %d, want its own call with no identity at line %d", i, c.ID, c.SessionWide, c.Ref.Line, 3+i)
		}
		wantAmount(t, "no-id total", c.Usage.Total, 8, accounting.Recorded)
	}

	empty := calls[3]
	if empty.ID != "resp_empty" || empty.Ref.Line != 5 {
		t.Errorf("response without usage = id %q line %d, want resp_empty at line 5", empty.ID, empty.Ref.Line)
	}
	for name, amount := range map[string]accounting.Amount{
		"input": empty.Usage.Input, "uncached": empty.Usage.UncachedInput, "cached": empty.Usage.CachedInput,
		"cache writes": empty.Usage.CacheWriteInput, "output": empty.Usage.Output,
		"reasoning": empty.Usage.ReasoningOutput, "total": empty.Usage.Total,
	} {
		wantAbsent(t, "usage-less "+name, amount, "reports usage")
	}
}

func TestReadStatesMissingCacheWritesOfACallAndARunningTotal(t *testing.T) {
	response := read(t, codexFixture("missing-response-cache-writes.jsonl"))
	if len(response.Accounting.Calls) != 2 {
		t.Fatalf("got %d calls, want 2", len(response.Accounting.Calls))
	}
	with, without := response.Accounting.Calls[0], response.Accounting.Calls[1]
	wantAmount(t, "recorded cache writes", with.Usage.CacheWriteInput, 10, accounting.Recorded)
	wantAmount(t, "recorded uncached", with.Usage.UncachedInput, 30, accounting.Derived)
	wantAbsent(t, "missing cache writes", without.Usage.CacheWriteInput, "cache_write_input_tokens")
	wantAbsent(t, "missing uncached", without.Usage.UncachedInput, "cache_write_input_tokens")
	wantAmount(t, "input", without.Usage.Input, 40, accounting.Recorded)
	wantAmount(t, "total", without.Usage.Total, 45, accounting.Recorded)

	total := read(t, codexFixture("missing-cumulative-cache-writes.jsonl"))
	if len(total.Accounting.Calls) != 1 || total.Accounting.Cumulative == nil {
		t.Fatalf("calls = %d, cumulative = %v, want one call and a running total", len(total.Accounting.Calls), total.Accounting.Cumulative)
	}
	wantAmount(t, "call cache writes", total.Accounting.Calls[0].Usage.CacheWriteInput, 20, accounting.Recorded)
	u := total.Accounting.Cumulative.Usage
	wantAbsent(t, "running total cache writes", u.CacheWriteInput, "cache_write_input_tokens")
	wantAbsent(t, "running total uncached", u.UncachedInput, "cache_write_input_tokens")
	wantAmount(t, "running total input", u.Input, 100, accounting.Recorded)
	wantAmount(t, "running total total", u.Total, 110, accounting.Recorded)
}

// writeLines writes records verbatim, so a record can be unreadable.
func writeLines(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunningTotalIsProvenOnlyWhenNoSkippedRecordFollowsIt(t *testing.T) {
	const (
		meta     = `{"timestamp":"2026-11-01T10:00:00Z","type":"session_meta","payload":{"id":"main"}}`
		total    = `{"timestamp":"2026-11-01T10:00:01Z","type":"token_usage_record","payload":{"response_id":"r","usage":{"input_tokens":9,"total_tokens":10},"thread_token_usage":{"input_tokens":9,"cache_write_input_tokens":0,"output_tokens":1,"total_tokens":10}}}`
		badStamp = `{"timestamp":"yesterday","type":"event_msg","payload":{"type":"task_started"}}`
	)
	for _, tc := range []struct {
		name      string
		lines     []string
		proven    bool
		gapLines  []int
		gapReason string
	}{
		{"none skipped", []string{meta, total}, true, nil, ""},
		{"skipped before", []string{meta, "not json", total}, true, []int{2}, "is not a readable record"},
		{"skipped after", []string{meta, total, badStamp}, false, []int{3}, "has no readable timestamp"},
		{"skipped before and after", []string{meta, "{", total, "not json"}, false, []int{2, 4}, "is not a readable record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := read(t, writeLines(t, tc.lines...))
			in := s.Accounting
			if in.Cumulative == nil {
				t.Fatal("no running total")
			}
			if got := in.Cumulative.Proof != ""; got != tc.proven {
				t.Errorf("proof = %q, want proven %v", in.Cumulative.Proof, tc.proven)
			}
			if len(in.Gaps) != len(tc.gapLines) {
				t.Fatalf("gaps = %+v, want one per skipped line %v", in.Gaps, tc.gapLines)
			}
			for i, g := range in.Gaps {
				if g.Position != accounting.At(int64(tc.gapLines[i])) || g.Ref.Line != tc.gapLines[i] || g.Scope != accounting.MainLog() ||
					g.Placement != (accounting.Placement{}) || !strings.Contains(g.Reason, "line ") {
					t.Errorf("gap %d = %+v, want an unplaced main-log gap at line %d", i, g, tc.gapLines[i])
				}
			}
			if tc.gapReason != "" && !strings.Contains(in.Gaps[0].Reason, tc.gapReason) {
				t.Errorf("gap reason = %q, want %q", in.Gaps[0].Reason, tc.gapReason)
			}
			// Accounting honors the reader's word: a proven total replaces the
			// per-call sum, and an unproven one leaves it.
			var b accounting.Builder
			for _, c := range in.Calls {
				c.Placement = accounting.BeforeTurns()
				b.AddModelCall(c.ModelCall)
			}
			for _, g := range in.Gaps {
				g.Placement = accounting.BeforeTurns()
				b.AddGap(g.Gap)
			}
			b.AddCumulative(*in.Cumulative)
			input := b.Build().Totals(accounting.MainThread()).Input
			if tc.proven && (input.Basis == accounting.Unavailable || input.N != 9) {
				t.Errorf("proven total input = %+v, want 9", input)
			}
		})
	}
}

func TestRunningTotalOfAForkIsProvenAndOfAMarkerOnlyThreadIsNot(t *testing.T) {
	fork := read(t, codexFixture("subagent-fork.jsonl"))
	if fork.Accounting.Cumulative == nil || fork.Accounting.Cumulative.Proof == "" {
		t.Fatalf("fork running total = %+v, want a proof: it restarts at zero for the fork's own work", fork.Accounting.Cumulative)
	}
	wantAmount(t, "fork total", fork.Accounting.Cumulative.Usage.Total, 1000, accounting.Recorded)
	if len(fork.Accounting.Gaps) != 0 {
		t.Errorf("fork gaps = %+v, want none", fork.Accounting.Gaps)
	}

	marker := read(t, writeRollout(t,
		`"type":"session_meta","payload":{"id":"thread","source":{"subagent":{}},"subagent_history_start_ordinal":2}`,
		`"type":"token_usage_record","payload":{"response_id":"inherited","usage":{"total_tokens":99},"thread_token_usage":{"total_tokens":99}}`,
		`"type":"event_msg","payload":{"type":"task_started","turn_id":"own"}`,
		`"type":"token_usage_record","payload":{"response_id":"own","usage":{"total_tokens":10},"thread_token_usage":{"total_tokens":109}}`,
	))
	if marker.Accounting.Cumulative == nil {
		t.Fatal("marker-only thread has no running total")
	}
	if p := marker.Accounting.Cumulative.Proof; p != "" {
		t.Errorf("marker-only thread proof = %q, want none: its total can include inherited history", p)
	}
	if len(marker.Accounting.Gaps) != 0 || len(marker.Accounting.Calls) != 1 {
		t.Errorf("marker-only thread gaps = %+v, calls = %d, want no gap and its own call only", marker.Accounting.Gaps, len(marker.Accounting.Calls))
	}
}

func TestUnknownForkPointIsAGapOnTheLogsOwnWork(t *testing.T) {
	s := read(t, codexFixture("marker-unmatched.jsonl"))
	if len(s.Accounting.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want the fork point's", s.Accounting.Gaps)
	}
	g := s.Accounting.Gaps[0]
	if g.Scope != accounting.MainLog() || g.Position != (accounting.Position{}) || !strings.Contains(g.Reason, "subagent_history_start_ordinal 99 matches no record") {
		t.Errorf("gap = %+v, want an unpositioned main-log gap naming marker 99", g)
	}
	if s.Accounting.Cumulative != nil && s.Accounting.Cumulative.Proof != "" {
		t.Errorf("running total proof = %q, want none while the fork point is unknown", s.Accounting.Cumulative.Proof)
	}
}
