package codex_test

// Temporary parity test: the accounting input and the superseded usage fields
// come from the same reader pass, so token-usage and accounting must agree on
// every fixture, except the measurements an approved correction changes.
// Remove it with the superseded fields (#108).

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
)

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
	// A log that records no usage has no run to total: accounting reports a
	// zero subagent total where token-usage reports it unavailable with the rest.
	noRuns := map[string]bool{"subagent_total_tokens": true}
	// A skipped record is a gap: no total can claim to cover its log.
	skipped := unavailable("input_tokens", "uncached_input_tokens", "cached_input_tokens", "cache_write_input_tokens",
		"output_tokens", "reasoning_output_tokens", "total_tokens", "main_thread_total_tokens")
	return map[string]map[string]bool{
		"expected-exit.jsonl":            noRuns,
		"failure-missing-data.jsonl":     noRuns,
		"failures.jsonl":                 noRuns,
		"hotspots.jsonl":                 noRuns,
		"marked.jsonl":                   noRuns,
		"marker-unmatched.jsonl":         noRuns,
		"parallel-failure.jsonl":         noRuns,
		"script-failures.jsonl":          noRuns,
		"sparse.jsonl":                   noRuns,
		"unmatched-script-failure.jsonl": noRuns,
		// The running total omits cache writes but every call states them, so only
		// the measurements that depend on the missing field are available again.
		"missing-cumulative-cache-writes.jsonl": {"uncached_input_tokens": true, "cache_write_input_tokens": true},
		"per-response-only.jsonl":               skipped,
		// The fork's missing cache writes already made those two unavailable.
		"per-response-only.jsonl with subagent-fork": unavailable("input_tokens", "cached_input_tokens",
			"output_tokens", "reasoning_output_tokens", "total_tokens", "main_thread_total_tokens"),
	}
}()

// scenarios pairs a root fixture with the thread rollouts that belong to it.
// The fixtures hold several independent thread groups under one root id, so
// every fixture is also read alone.
var scenarios = []struct {
	root    string
	threads []string
}{
	{"finished", []string{"subagent-fork", "nested-review"}},
	{"cumulative-only", []string{"subagent-fork", "nested-review"}},
	{"live", []string{"subagent", "nested-review"}},
	{"per-response-only", []string{"subagent-fork"}},
	{"missing-cumulative-cache-writes", []string{"review-turn"}},
	{"spawn-root", []string{"spawn-early", "spawn-nested-early", "spawn-late", "spawn-nested-late"}},
}

func TestAccountingMatchesTokenUsageOnEveryFixture(t *testing.T) {
	logs, err := filepath.Glob(codexFixture("*.jsonl"))
	if err != nil || len(logs) == 0 {
		t.Fatalf("found %d fixtures: %v", len(logs), err)
	}
	type run struct {
		name, root string
		threads    []string
	}
	var runs []run
	for _, path := range logs {
		runs = append(runs, run{name: filepath.Base(path), root: path})
	}
	for _, sc := range scenarios {
		r := run{name: sc.root + ".jsonl with " + strings.Join(sc.threads, ", "), root: codexFixture(sc.root + ".jsonl")}
		for _, thread := range sc.threads {
			r.threads = append(r.threads, codexFixture(thread+".jsonl"))
		}
		runs = append(runs, r)
	}
	used := map[string]bool{}
	for _, r := range runs {
		rel, path := r.name, r.root
		t.Run(rel, func(t *testing.T) {
			s, err := codex.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			codex.ReadThreads(s, r.threads)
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
				// Whether a value is recorded or derived is the provenance #105
				// switches; the value and its availability must agree.
				same := (m.Basis == analysis.Unavailable) == (v.Basis == accounting.Unavailable) &&
					(v.Basis == accounting.Unavailable || fmt.Sprint(m.Value) == fmt.Sprint(v.N))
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
