package claude_test

// Temporary parity test: the accounting input and the superseded usage fields
// come from the same reader pass, so token-usage and accounting must agree on
// every fixture, except the measurements an approved correction changes.
// Remove it with the superseded fields (#108).

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/claude"
)

var sessionFields = []string{"input_tokens", "uncached_input_tokens", "cached_input_tokens",
	"cache_write_input_tokens", "output_tokens", "reasoning_output_tokens", "total_tokens"}

// excepted lists, per fixture, each measurement an approved correction
// changes and whether accounting reports it available.
var excepted = func() map[string]map[string]bool {
	unavailable := func(names ...string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = false
		}
		return m
	}
	// A call missing from any field makes the session and main-thread totals of
	// that field unavailable.
	everything := append(append([]string{}, sessionFields...), "main_thread_total_tokens")
	var withoutReasoning []string
	for _, n := range everything {
		if n != "reasoning_output_tokens" {
			withoutReasoning = append(withoutReasoning, n)
		}
	}
	return map[string]map[string]bool{
		// A missing cache write makes cache writes, input and total absent,
		// where token-usage reports input and total over a zero cache write.
		"missing-cache-write.jsonl": unavailable("input_tokens", "total_tokens", "main_thread_total_tokens"),
		// A skipped record is a gap: no total can claim to cover its log.
		// Its reasoning was already unavailable.
		"uneven.jsonl": unavailable(withoutReasoning...),
		// A session with no usage at all reports no subagent total, though it
		// has no run to total either.
		"activity.jsonl":       {"subagent_total_tokens": true},
		"failure-inputs.jsonl": {"subagent_total_tokens": true},
		// The main log's msg_3 is a model call that reports no usage.
		"subagents/7c1a0000-0000-4000-8000-000000000010.jsonl": unavailable(everything...),
		// An unreadable run is a gap on its run: the main thread keeps its own
		// total, which token-usage made unavailable with the rest.
		"unreadable-subagent/7c1a0000-0000-4000-8000-000000000011.jsonl": {"main_thread_total_tokens": true},
	}
}()

func TestAccountingMatchesTokenUsageOnEveryFixture(t *testing.T) {
	var logs []string
	err := filepath.WalkDir(fixtures, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "subagents" && filepath.Dir(path) != fixtures {
			return fs.SkipDir
		}
		if err == nil && strings.HasSuffix(path, ".jsonl") {
			logs = append(logs, path)
		}
		return err
	})
	if err != nil || len(logs) == 0 {
		t.Fatalf("found %d fixtures: %v", len(logs), err)
	}
	used := map[string]bool{}
	for _, path := range logs {
		rel, _ := filepath.Rel(fixtures, path)
		rel = filepath.ToSlash(rel)
		t.Run(rel, func(t *testing.T) {
			s, err := claude.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			finding, ok := analysis.Build(s, "").Finding("token-usage")
			if !ok {
				t.Fatal("no token-usage finding")
			}
			today := map[string]analysis.Measurement{}
			for _, m := range finding.Measurements {
				today[m.Name] = m
			}
			acct := accountingOf(s)
			session, main, runs := acct.Totals(accounting.Session()), acct.Totals(accounting.MainThread()), acct.Totals(accounting.AllRuns())
			got := map[string]accounting.Value{
				"input_tokens": session.Input, "uncached_input_tokens": session.UncachedInput,
				"cached_input_tokens": session.CachedInput, "cache_write_input_tokens": session.CacheWriteInput,
				"output_tokens": session.Output, "reasoning_output_tokens": session.ReasoningOutput,
				"total_tokens": session.Total, "main_thread_total_tokens": main.Total, "subagent_total_tokens": runs.Total,
			}
			for name, v := range got {
				m := today[name]
				same := string(m.Basis) == string(v.Basis) && (v.Basis == accounting.Unavailable || fmt.Sprint(m.Value) == fmt.Sprint(v.N))
				available, isExcepted := excepted[rel][name]
				switch {
				case !isExcepted && !same:
					t.Errorf("%s: token-usage %v %s, accounting %d %s (%s)", name, m.Value, m.Basis, v.N, v.Basis, v.Reason)
				case isExcepted && same:
					t.Errorf("%s: listed as excepted but token-usage and accounting agree on %v %s", name, m.Value, m.Basis)
				case isExcepted && (v.Basis != accounting.Unavailable) != available:
					t.Errorf("%s: accounting %d %s (%s), excepted as available=%v", name, v.N, v.Basis, v.Reason, available)
				}
				if isExcepted {
					used[rel+" "+name] = true
				}
			}
		})
	}
	for rel, names := range excepted {
		for name := range names {
			if !used[rel+" "+name] {
				t.Errorf("excepted measurement %s of %s matched no fixture run", name, rel)
			}
		}
	}
}
