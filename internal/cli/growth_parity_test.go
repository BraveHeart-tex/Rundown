package cli_test

// Temporary parity test: retry overhead, potential savings and context growth
// moved to accounting (#107), so every fixture must report what it did on
// 9fa2171, except the approved corrections in growthCorrections. Remove it
// with the superseded fields (#108).

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// parityColumns orders the measurements of a frozen row.
var parityColumns = []struct{ finding, name string }{
	{"failed-attempts", "retry_overhead_tokens"},
	{"next-step", "potential_savings_tokens"},
	{"tool-hotspots", "largest_context_growth_tokens"},
	{"tool-hotspots", "largest_context_growth_call_id"},
	{"tool-hotspots", "largest_carried_tokens"},
	{"tool-hotspots", "largest_carried_call_id"},
	{"tool-hotspots", "carried_tokens_total"},
	{"tool-hotspots", "context_resets"},
}

// frozenGrowth holds what each fixture reported on 9fa2171, one cell per
// column: the value with r for recorded, d for derived or h for hypothesis,
// or - for unavailable.
var frozenGrowth = map[string]string{
	"claude/activity.jsonl":                                       "0d - - - - - - -",
	"claude/denials.jsonl":                                        "127h 102h 102d toolu_1r 102h toolu_1r 109h 1d",
	"claude/failure-inputs.jsonl":                                 "0d - - - - - - -",
	"claude/failures.jsonl":                                       "4h - - - - - 0h 0d",
	"claude/finished.jsonl":                                       "0d - 199d toolu_1r 199h toolu_1r 199h 0d",
	"claude/hotspots.jsonl":                                       "0d - - - - - 0h 0d",
	"claude/injected-no-origin.jsonl":                             "0d - 199d toolu_1r 199h toolu_1r 199h 0d",
	"claude/injected.jsonl":                                       "0d - 199d toolu_1r 199h toolu_1r 199h 0d",
	"claude/interrupted.jsonl":                                    "0d - - - - - 0h 0d",
	"claude/live-injected.jsonl":                                  "0d - 199d toolu_1r 199h toolu_1r 199h 0d",
	"claude/live.jsonl":                                           "0d - 199d toolu_1r 199h toolu_1r 199h 0d",
	"claude/missing-cache-write.jsonl":                            "0d - - - - - - -",
	"claude/next-step.jsonl":                                      "70h 1050h 1050d toolu_5r 1050h toolu_5r 1050h 0d",
	"claude/repeated.jsonl":                                       "3570h 570h 6d toolu_1r 24h toolu_1r 48h 1d",
	"claude/resumed.jsonl":                                        "0d - - - - - 0h 0d",
	"claude/uneven.jsonl":                                         "0d - - - - - 0h 1d",
	"claude/subagents/7c1a0000-0000-4000-8000-000000000010.jsonl": "521h - - - - - - -",
	"claude/unreadable-subagent/7c1a0000-0000-4000-8000-000000000011.jsonl": "- - - - - - - -",
	"codex/cumulative-only.jsonl":                                           "- - - - - - - -",
	"codex/expected-exit.jsonl":                                             "- - - - - - - -",
	"codex/failure-missing-data.jsonl":                                      "- - - - - - - -",
	"codex/failures.jsonl":                                                  "- - - - - - - -",
	"codex/finished.jsonl":                                                  "- - - - - - 0h 0d",
	"codex/fork.jsonl":                                                      "0d - - - - - - -",
	"codex/hotspots.jsonl":                                                  "- - - - - - - -",
	"codex/interrupted.jsonl":                                               "0d - - - - - 0h 0d",
	"codex/live.jsonl":                                                      "- - - - - - 0h 0d",
	"codex/marked.jsonl":                                                    "0d - - - - - 0h 0d",
	"codex/marker-unmatched.jsonl":                                          "- - - - - - - -",
	"codex/missing-cumulative-cache-writes.jsonl":                           "0d - - - - - 0h 0d",
	"codex/missing-response-cache-writes.jsonl":                             "0d - - - - - - -",
	"codex/nested-review.jsonl":                                             "0d - - - - - - -",
	"codex/parallel-failure.jsonl":                                          "- - - - - - - -",
	"codex/per-response-only.jsonl":                                         "- - - - - - 0h 0d",
	"codex/resumed.jsonl":                                                   "0d - - - - - 0h 0d",
	"codex/review-turn.jsonl":                                               "0d - - - - - - -",
	"codex/script-failures.jsonl":                                           "- - - - - - - -",
	"codex/sparse.jsonl":                                                    "0d - - - - - 0h 0d",
	"codex/spawn-early.jsonl":                                               "- - - - - - - -",
	"codex/spawn-late.jsonl":                                                "- - - - - - - -",
	"codex/spawn-nested-early.jsonl":                                        "- - - - - - - -",
	"codex/spawn-nested-late.jsonl":                                         "0d - - - - - 0h 0d",
	"codex/spawn-root.jsonl":                                                "- - - - - - - -",
	"codex/subagent-fork.jsonl":                                             "0d - - - - - - -",
	"codex/subagent.jsonl":                                                  "- - - - - - - -",
	"codex/unmatched-script-failure.jsonl":                                  "- - - - - - - -",
}

// growthCorrections are the fixtures whose sequences hold a gap: an unreadable
// main-log line, or no token_usage_record so the log's model calls are
// unknown. Their context growth is now unavailable (decision on #107).
var growthCorrections = map[string]string{
	"claude/uneven.jsonl":           "0d - - - - - - -",
	"codex/marked.jsonl":            "0d - - - - - - -",
	"codex/per-response-only.jsonl": "- - - - - - - -",
	"codex/sparse.jsonl":            "0d - - - - - - -",
	"codex/spawn-nested-late.jsonl": "0d - - - - - - -",
}

func TestGrowthMatchesFrozenOverviews(t *testing.T) {
	var logs []string
	for _, pattern := range []string{"*/*.jsonl", "*/*/*.jsonl"} {
		found, err := filepath.Glob(filepath.Join("testdata", pattern))
		if err != nil {
			t.Fatal(err)
		}
		logs = append(logs, found...)
	}
	if len(logs) != len(frozenGrowth) {
		t.Errorf("%d fixtures, %d frozen rows", len(logs), len(frozenGrowth))
	}
	for _, log := range logs {
		key := filepath.ToSlash(strings.TrimPrefix(log, "testdata"+string(filepath.Separator)))
		want, ok := growthCorrections[key]
		if !ok {
			want, ok = frozenGrowth[key]
		}
		if !ok {
			t.Errorf("%s has no frozen row", key)
			continue
		}
		if got := parityRow(overviewJSON(t, nil, log)); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func parityRow(o overview) string {
	cells := make([]string, len(parityColumns))
	for i, c := range parityColumns {
		cells[i] = "absent"
		for _, f := range o.Findings {
			if f.ID != c.finding {
				continue
			}
			for _, m := range f.Measurements {
				switch {
				case m.Name != c.name:
				case m.Basis == "unavailable":
					cells[i] = "-"
				default:
					cells[i] = fmt.Sprintf("%v%s", m.Value, m.Basis[:1])
				}
			}
		}
	}
	return strings.Join(cells, " ")
}
