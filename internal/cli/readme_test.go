package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// readmeFindings returns the README Findings table as id -> row, in order. It
// fails when a listed finding has no section that defines its measurements.
func readmeFindings(t *testing.T) (ids []string, rows map[string]string) {
	t.Helper()
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(data), "\n### Findings\n")
	if !ok {
		t.Fatal("README has no ### Findings section")
	}
	section, _, _ = strings.Cut(section, "\n### ")
	row := regexp.MustCompile("(?m)^\\| `([a-z-]+)` \\|(.*)\\|$")
	rows = map[string]string{}
	for _, m := range row.FindAllStringSubmatch(section, -1) {
		ids = append(ids, m[1])
		rows[m[1]] = m[2]
		if !strings.Contains(section, "\n#### "+m[1]+"\n") {
			t.Errorf("README Findings has no #### %s section", m[1])
		}
	}
	return ids, rows
}

// TestReadmeFindingsMatchOverview keeps the README Findings table, the
// documented contract, in step with what overview reports.
func TestReadmeFindingsMatchOverview(t *testing.T) {
	ids, rows := readmeFindings(t)
	wantOrder := []string{"elapsed-span", "turn-timing", "token-usage", "cost-estimate", "tool-activity", "tool-hotspots", "failed-attempts", "next-step", "turn-concentration"}
	if !slices.Equal(ids, wantOrder) {
		t.Errorf("README finding order = %v, want %v", ids, wantOrder)
	}
	logs, _ := filepath.Glob("testdata/*/*.jsonl")
	if len(logs) == 0 {
		t.Fatal("no fixtures")
	}
	for _, log := range logs {
		o := overviewJSON(t, nil, log)
		var got []string
		for _, f := range o.Findings {
			got = append(got, f.ID)
			row, ok := rows[f.ID]
			if !ok {
				continue
			}
			if f.ID == "turn-concentration" {
				wantNames := []string{"top_token_turn_id", "top_token_turn_share", "top_activity_turn_id", "top_activity_turn_share", "subagent_token_share"}
				var names []string
				for _, m := range f.Measurements {
					names = append(names, m.Name)
				}
				if !slices.Equal(names, wantNames) {
					t.Errorf("%s: turn-concentration measurements = %v, want %v", log, names, wantNames)
				}
			}
			for _, m := range f.Measurements {
				name := m.Name
				if prefix, _, ok := strings.Cut(name, ":"); ok {
					name = prefix + ":<tool>"
				}
				if !strings.Contains(row, "`"+name+"`") {
					t.Errorf("%s: README row for %s does not document measurement %s", log, f.ID, name)
				}
			}
		}
		if strings.Join(got, ",") != strings.Join(ids, ",") {
			t.Errorf("%s: overview findings %v, README Findings table %v", log, got, ids)
		}
	}
}
