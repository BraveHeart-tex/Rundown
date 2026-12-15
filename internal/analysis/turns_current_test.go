package analysis_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/source"
)

func TestTurnRowsUseTheResolvedCurrentCutoff(t *testing.T) {
	const id = "7c1a0000-0000-4000-8000-000000000001"
	config := t.TempDir()
	project := filepath.Join(config, "projects", "-work-example")
	subagents := filepath.Join(project, id, "subagents")
	if err := os.MkdirAll(subagents, 0o755); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("../cli/testdata/claude", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	log := strings.NewReplacer(
		`"id":"toolu_1","name":"Bash"`, `"id":"toolu_1","name":"Agent"`,
		`"id":"toolu_5","name":"Bash"`, `"id":"toolu_5","name":"Agent"`,
	).Replace(read("live.jsonl"))
	write(filepath.Join(project, id+".jsonl"), log)
	for _, run := range []struct{ id, call string }{{"a1", "toolu_1"}, {"a2", "toolu_5"}} {
		file := filepath.Join(subagents, "agent-"+run.id)
		write(file+".jsonl", read("subagents/7c1a0000-0000-4000-8000-000000000010/subagents/agent-"+run.id+".jsonl"))
		write(file+".meta.json", `{"toolUseId":"`+run.call+`"}`)
	}
	env := map[string]string{"CLAUDE_CONFIG_DIR": config, "CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": id}
	load := func() analysis.TurnReport {
		t.Helper()
		session, _, err := source.Load(source.Current, func(key string) string { return env[key] })
		if err != nil {
			t.Fatal(err)
		}
		return analysis.BuildTurnReport(session)
	}
	report := load()
	if len(report.Rows) != 2 || report.Rows[0].ID != "p1" || report.Rows[1].ID != "p2" {
		t.Fatalf("current rows = %+v, want p1 and p2", report.Rows)
	}
	expectMeasure(t, report.Rows[0].SubagentRuns, analysis.Derived, int64(1), "")
	expectMeasure(t, report.Rows[0].SubagentTokens, analysis.Derived, int64(1056), "")
	expectMeasure(t, report.Rows[1].SubagentRuns, analysis.Derived, int64(0), "")
	expectMeasure(t, report.Rows[0].ToolCalls, analysis.Derived, int64(2), "")
	expectMeasure(t, report.Rows[0].FailedCalls, analysis.Derived, int64(1), "")

	// The same later run can no longer be placed when its spawning call is unknown.
	write(filepath.Join(subagents, "agent-a2.meta.json"), `{"toolUseId":"toolu_9"}`)
	report = load()
	expectMeasure(t, report.Rows[0].Tokens.Total, analysis.Unavailable, nil, "inclusion of subagent run a2 in the covered work is undetermined")
	expectMeasure(t, report.Rows[0].ToolCalls, analysis.Unavailable, nil, "cannot be placed against the request turn")
	expectMeasure(t, report.Unassigned.Tokens, analysis.Unavailable, nil, "subagent run a2")
}
