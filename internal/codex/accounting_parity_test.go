package codex_test

// Temporary parity test: token-usage moved to accounting, so every fixture must
// report what it did on 611ab06, except the listed approved corrections.
// Remove it with the superseded fields (#108).

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
)

// columns orders the measurements of a frozen row.
var columns = []string{"input_tokens", "uncached_input_tokens", "cached_input_tokens", "cache_write_input_tokens",
	"output_tokens", "reasoning_output_tokens", "total_tokens", "responses", "per_response_total_tokens",
	"subagent_runs", "subagent_total_tokens", "main_thread_total_tokens"}

// frozen holds what token-usage reported on 611ab06 for each fixture run, one
// cell per column: the value with r for recorded or d for derived, or - for
// unavailable.
var frozen = map[string]string{
	"cumulative-only.jsonl":                            "4100r 2100d 2000r 0r 400r 50r 4500r - - 0d 0d 4500d",
	"expected-exit.jsonl":                              "- - - - - - - - - - - -",
	"failure-missing-data.jsonl":                       "- - - - - - - - - - - -",
	"failures.jsonl":                                   "- - - - - - - - - - - -",
	"finished.jsonl":                                   "4100r 1900d 2000r 200r 400r 50r 4500r 3d 4500d 0d 0d 4500d",
	"fork.jsonl":                                       "900r - 0r - 100r 0r 1000r 1d 1000d 0d 0d 1000d",
	"hotspots.jsonl":                                   "- - - - - - - - - - - -",
	"interrupted.jsonl":                                "1800r 1000d 800r 0r 200r 0r 2000r 2d 2000d 0d 0d 2000d",
	"live.jsonl":                                       "6600r 2600d 4000r 0r 450r 50r 7050r 4d 7050d 0d 0d 7050d",
	"marked.jsonl":                                     "- - - - - - - - - - - -",
	"marker-unmatched.jsonl":                           "- - - - - - - - - - - -",
	"missing-cumulative-cache-writes.jsonl":            "100r - 50r - 10r 0r 110r 1d 110d 0d 0d 110d",
	"missing-response-cache-writes.jsonl":              "100d - 35d - 15d 0d 115d 2d 115d 0d 0d 115d",
	"nested-review.jsonl":                              "180d - 0d - 20d 5d 200d 1d 200d 0d 0d 200d",
	"parallel-failure.jsonl":                           "- - - - - - - - - - - -",
	"per-response-only.jsonl":                          "4100d 2100d 2000d 0d 400d 50d 4500d 3d 4500d 0d 0d 4500d",
	"resumed.jsonl":                                    "1800r 1000d 800r 0r 200r 0r 2000r 2d 2000d 0d 0d 2000d",
	"review-turn.jsonl":                                "180d - 0d - 20d 4d 200d 2d 200d 0d 0d 200d",
	"script-failures.jsonl":                            "- - - - - - - - - - - -",
	"sparse.jsonl":                                     "- - - - - - - - - - - -",
	"spawn-early.jsonl":                                "190r - 0r - 10r 0r 200r - - 0d 0d 200d",
	"spawn-late.jsonl":                                 "790r - 0r - 10r 0r 800r - - 0d 0d 800d",
	"spawn-nested-early.jsonl":                         "390r - 0r - 10r 0r 400r - - 0d 0d 400d",
	"spawn-nested-late.jsonl":                          "1590r - 0r - 10r 0r 1600r - - 0d 0d 1600d",
	"spawn-root.jsonl":                                 "890r - 0r - 10r 0r 900r - - 0d 0d 900d",
	"subagent-fork.jsonl":                              "950r - 50r - 50r 10r 1000r 1d 1000d 0d 0d 1000d",
	"subagent.jsonl":                                   "950r - 50r - 50r 10r 1000r - - 0d 0d 1000d",
	"unmatched-script-failure.jsonl":                   "- - - - - - - - - - - -",
	"finished.jsonl with subagent-fork, nested-review": "5230d - 2050d - 470d 65d 5700d 5d 5700d 2d 1200d 4500d",
	"cumulative-only.jsonl with subagent-fork, nested-review":                              "5230d - 2050d - 470d 65d 5700d 2d 1200d 2d 1200d 4500d",
	"live.jsonl with subagent, nested-review":                                              "7730d - 4050d - 520d 65d 8250d 5d 7250d 2d 1200d 7050d",
	"per-response-only.jsonl with subagent-fork":                                           "5050d - 2050d - 450d 60d 5500d 4d 5500d 1d 1000d 4500d",
	"missing-cumulative-cache-writes.jsonl with review-turn":                               "280d - 50d - 30d 4d 310d 3d 310d 1d 200d 110d",
	"spawn-root.jsonl with spawn-early, spawn-nested-early, spawn-late, spawn-nested-late": "3850d - 0d - 50d 0d 3900d - - 4d 3000d 900d",
}

// corrected lists, per fixture, each measurement an approved correction
// changes, with the cell it reports now.
var corrected = func() map[string]map[string]string {
	// A log that records no usage includes no thread, so both are zero.
	noRuns := map[string]string{"subagent_runs": "0d", "subagent_total_tokens": "0d"}
	// The main thread's total is the log's own running total.
	recordedMain := func(total string) map[string]string {
		return map[string]string{"main_thread_total_tokens": total + "r"}
	}
	// A thread that records only a running total leaves the calls unknown.
	unknownCalls := func(total string) map[string]string {
		m := unavailable("responses", "per_response_total_tokens")
		m["main_thread_total_tokens"] = total + "r"
		return m
	}
	// The running total omits cache writes but every call states them.
	callsStateCacheWrites := recordedMain("110")
	callsStateCacheWrites["uncached_input_tokens"], callsStateCacheWrites["cache_write_input_tokens"] = "30d", "20d"
	// A skipped record is a gap: no sum or count can claim to cover its log.
	skipped := unavailable("input_tokens", "uncached_input_tokens", "cached_input_tokens", "cache_write_input_tokens",
		"output_tokens", "reasoning_output_tokens", "total_tokens", "responses", "per_response_total_tokens",
		"main_thread_total_tokens")
	// The fork's missing cache writes already made the input split unavailable,
	// and its own running total is the whole subagent total.
	skippedWithFork := unavailable("input_tokens", "cached_input_tokens", "output_tokens", "reasoning_output_tokens",
		"total_tokens", "responses", "per_response_total_tokens", "main_thread_total_tokens")
	skippedWithFork["subagent_total_tokens"] = "1000r"
	return map[string]map[string]string{
		"expected-exit.jsonl":            noRuns,
		"failure-missing-data.jsonl":     noRuns,
		"failures.jsonl":                 noRuns,
		"hotspots.jsonl":                 noRuns,
		"marked.jsonl":                   noRuns,
		"parallel-failure.jsonl":         noRuns,
		"script-failures.jsonl":          noRuns,
		"sparse.jsonl":                   noRuns,
		"unmatched-script-failure.jsonl": noRuns,

		"cumulative-only.jsonl":    recordedMain("4500"),
		"finished.jsonl":           recordedMain("4500"),
		"fork.jsonl":               recordedMain("1000"),
		"interrupted.jsonl":        recordedMain("2000"),
		"live.jsonl":               recordedMain("7050"),
		"resumed.jsonl":            recordedMain("2000"),
		"spawn-early.jsonl":        recordedMain("200"),
		"spawn-late.jsonl":         recordedMain("800"),
		"spawn-nested-early.jsonl": recordedMain("400"),
		"spawn-nested-late.jsonl":  recordedMain("1600"),
		"spawn-root.jsonl":         recordedMain("900"),
		"subagent-fork.jsonl":      recordedMain("1000"),
		"subagent.jsonl":           recordedMain("1000"),
		"finished.jsonl with subagent-fork, nested-review":                                     recordedMain("4500"),
		"missing-cumulative-cache-writes.jsonl with review-turn":                               recordedMain("110"),
		"spawn-root.jsonl with spawn-early, spawn-nested-early, spawn-late, spawn-nested-late": recordedMain("900"),

		"missing-cumulative-cache-writes.jsonl":                   callsStateCacheWrites,
		"cumulative-only.jsonl with subagent-fork, nested-review": unknownCalls("4500"),
		"live.jsonl with subagent, nested-review":                 unknownCalls("7050"),
		"per-response-only.jsonl":                                 skipped,
		"per-response-only.jsonl with subagent-fork":              skippedWithFork,
	}
}()

// unavailable is the corrected cells of measurements a gap now blocks.
func unavailable(names ...string) map[string]string {
	m := map[string]string{}
	for _, n := range names {
		m[n] = "-"
	}
	return m
}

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

func TestTokenUsageMatchesItsFrozenValuesOnEveryFixture(t *testing.T) {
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
	ran, used := map[string]bool{}, map[string]bool{}
	for _, r := range runs {
		ran[r.name] = true
		t.Run(r.name, func(t *testing.T) {
			s, err := codex.Read(r.root)
			if err != nil {
				t.Fatal(err)
			}
			codex.ReadThreads(s, r.threads)
			checkFrozen(t, r.name, s, used)
		})
	}
	checkAllUsed(t, ran, used)
}

// checkFrozen compares the token-usage finding of a fixture with its frozen
// row, or with an approved correction, which it marks used.
func checkFrozen(t *testing.T, fixture string, s *analysis.Session, used map[string]bool) {
	t.Helper()
	finding, ok := analysis.Build(s, "").Finding("token-usage")
	if !ok {
		t.Fatal("no token-usage finding")
	}
	now := map[string]string{}
	for _, m := range finding.Measurements {
		now[m.Name] = "-"
		if m.Basis != analysis.Unavailable {
			now[m.Name] = fmt.Sprint(m.Value) + string(m.Basis)[:1]
		}
	}
	cells := strings.Fields(frozen[fixture])
	if len(cells) != len(columns) {
		t.Fatalf("frozen row has %d cells, want %d", len(cells), len(columns))
	}
	for i, name := range columns {
		want, isCorrected := corrected[fixture][name]
		switch {
		case !isCorrected:
			want = cells[i]
		case want == cells[i]:
			t.Errorf("%s: the correction repeats the frozen %s", name, want)
		}
		if isCorrected {
			used[fixture+" "+name] = true
		}
		if now[name] != want {
			t.Errorf("%s = %s, want %s (611ab06: %s)", name, now[name], want, cells[i])
		}
	}
}

// checkAllUsed fails on a frozen row or a correction that matched no fixture.
func checkAllUsed(t *testing.T, ran, used map[string]bool) {
	t.Helper()
	for fixture := range frozen {
		if !ran[fixture] {
			t.Errorf("frozen row %s matched no fixture run", fixture)
		}
	}
	for fixture, names := range corrected {
		for name := range names {
			if !used[fixture+" "+name] {
				t.Errorf("corrected measurement %s of %s matched no fixture run", name, fixture)
			}
		}
	}
}
