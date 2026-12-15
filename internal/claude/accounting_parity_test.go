package claude_test

// Temporary parity test: token-usage moved to accounting, so every fixture must
// report what it did on 611ab06, except the listed approved corrections.
// Remove it with the superseded fields (#108).

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/claude"
)

// columns orders the measurements of a frozen row.
var columns = []string{"input_tokens", "uncached_input_tokens", "cached_input_tokens", "cache_write_input_tokens",
	"output_tokens", "reasoning_output_tokens", "total_tokens", "responses", "per_response_total_tokens",
	"subagent_runs", "subagent_total_tokens", "main_thread_total_tokens"}

// frozen holds what token-usage reported on 611ab06 for each fixture, one
// cell per column: the value with r for recorded or d for derived, or - for
// unavailable.
var frozen = map[string]string{
	"activity.jsonl":            "- - - - - - - - - - - -",
	"denials.jsonl":             "133d 113d 20d 0d 13d 0d 146d 3d 146d 0d 0d 146d",
	"failure-inputs.jsonl":      "- - - - - - - - - - - -",
	"failures.jsonl":            "7d 7d 0d 0d 7d 0d 14d 7d 14d 0d 0d 14d",
	"finished.jsonl":            "6259d 9d 4900d 1350d 220d 20d 6479d 5d 6479d 0d 0d 6479d",
	"hotspots.jsonl":            "7d 7d 0d 0d 7d - 14d 7d 14d 0d 0d 14d",
	"injected-no-origin.jsonl":  "7760d 10d 6400d 1350d 240d 20d 8000d 6d 8000d 0d 0d 8000d",
	"injected.jsonl":            "9361d 11d 8000d 1350d 250d 20d 9611d 7d 9611d 0d 0d 9611d",
	"interrupted.jsonl":         "1806d 6d 1500d 300d 60d 0d 1866d 3d 1866d 0d 0d 1866d",
	"live-injected.jsonl":       "9271d 11d 7900d 1360d 260d 20d 9531d 7d 9531d 0d 0d 9531d",
	"live.jsonl":                "7770d 10d 6400d 1360d 240d 20d 8010d 6d 8010d 0d 0d 8010d",
	"missing-cache-write.jsonl": "137d 7d 30d - 11d - 148d 2d 148d 0d 0d 148d",
	"next-step.jsonl":           "2520d 2520d 0d 0d 980d 0d 3500d 7d 3500d 0d 0d 3500d",
	"repeated.jsonl":            "91d 91d 0d 0d 3493d 0d 3584d 6d 3584d 0d 0d 3584d",
	"resumed.jsonl":             "1806d 6d 1500d 300d 60d 0d 1866d 3d 1866d 0d 0d 1866d",
	"subagents/7c1a0000-0000-4000-8000-000000000010.jsonl": "3415d 15d 1500d 1900d 150d 15d 3565d 5d 3565d 2d 1370d 2195d",
	"uneven.jsonl": "2222d 22d 1600d 600d 77d - 2299d 4d 2299d 0d 0d 2299d",
	"unreadable-subagent/7c1a0000-0000-4000-8000-000000000011.jsonl": "- - - - - - - - - - - -",
}

// corrected lists, per fixture, each measurement an approved correction
// changes, with the cell it reports now.
var corrected = map[string]map[string]string{
	// Their calls report no usage, so the counts and the absent runs are known
	// to be zero.
	"activity.jsonl":       {"responses": "0d", "subagent_runs": "0d", "subagent_total_tokens": "0d"},
	"failure-inputs.jsonl": {"responses": "0d", "subagent_runs": "0d", "subagent_total_tokens": "0d"},
	// Input and total depend on the cache write one call omits.
	"missing-cache-write.jsonl": unavailable("input_tokens", "total_tokens", "per_response_total_tokens", "main_thread_total_tokens"),
	// A skipped record is a gap: no sum or count can claim to cover its log.
	// Its reasoning was already unavailable.
	"uneven.jsonl": unavailable("input_tokens", "uncached_input_tokens", "cached_input_tokens", "cache_write_input_tokens",
		"output_tokens", "total_tokens", "responses", "per_response_total_tokens", "main_thread_total_tokens"),
	// The main log's msg_3 is a model call that reports no usage.
	"subagents/7c1a0000-0000-4000-8000-000000000010.jsonl": unavailable("input_tokens", "uncached_input_tokens",
		"cached_input_tokens", "cache_write_input_tokens", "output_tokens", "reasoning_output_tokens", "total_tokens",
		"per_response_total_tokens", "main_thread_total_tokens"),
	// An unreadable run is a gap on its run, so the main thread keeps its total.
	"unreadable-subagent/7c1a0000-0000-4000-8000-000000000011.jsonl": {"main_thread_total_tokens": "2195d"},
}

// unavailable is the corrected cells of measurements a gap now blocks.
func unavailable(names ...string) map[string]string {
	m := map[string]string{}
	for _, n := range names {
		m[n] = "-"
	}
	return m
}

func TestTokenUsageMatchesItsFrozenValuesOnEveryFixture(t *testing.T) {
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
	ran, used := map[string]bool{}, map[string]bool{}
	for _, path := range logs {
		rel, _ := filepath.Rel(fixtures, path)
		rel = filepath.ToSlash(rel)
		ran[rel] = true
		t.Run(rel, func(t *testing.T) {
			s, err := claude.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			checkFrozen(t, rel, s, used)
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
