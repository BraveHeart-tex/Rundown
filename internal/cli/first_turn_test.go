package cli_test

import (
	"os"
	"strings"
	"testing"
)

// logLines returns the given 1-based lines of log.
func logLines(t *testing.T, log string, lines ...int) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	out := make([]string, len(lines))
	for i, n := range lines {
		out[i] = all[n-1]
	}
	return out
}

const firstTurnSummary = "No earlier turns to analyze."

func TestOverviewCurrentReportsWhetherEarlierTurnsExist(t *testing.T) {
	// claudePrompt is the request prompt p3 and its open response.
	claudePrompt := func(t *testing.T) []string { return logLines(t, claudeLiveLog, 16, 17) }
	tests := []struct {
		name      string
		install   func(t *testing.T) map[string]string
		firstTurn bool
		elapsedMS float64
		injected  int
	}{
		{
			name: "claude first turn after queue records",
			install: func(t *testing.T) map[string]string {
				queue := []string{
					`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-02T09:04:59.994Z","sessionId":"` + claudeLiveID + `","content":"How did this conversation go?"}`,
					`{"type":"queue-operation","operation":"dequeue","timestamp":"2026-11-02T09:05:00.000Z","sessionId":"` + claudeLiveID + `"}`,
				}
				env, _ := installClaudeLive(t, writeLog(t, "live.jsonl", append(queue, claudePrompt(t)...)))
				return env
			},
			firstTurn: true,
			elapsedMS: 6,
		},
		{
			name: "codex first turn",
			install: func(t *testing.T) map[string]string {
				env, _ := installCodexLive(t, writeLog(t, "live.jsonl", logLines(t, codexLiveLog, 1, 25, 26, 27, 28, 29)))
				return env
			},
			firstTurn: true,
			elapsedMS: 0,
		},
		{
			name: "claude earlier developer turns",
			install: func(t *testing.T) map[string]string {
				env, _ := installClaudeLive(t, claudeLiveLog)
				return env
			},
			elapsedMS: 70000,
		},
		{
			// Zero earlier developer turns, but one earlier injected turn.
			name: "claude earlier injected turn",
			install: func(t *testing.T) map[string]string {
				injected := logLines(t, "testdata/claude/live-injected.jsonl", 19, 20)
				injected[0] = strings.Replace(injected[0], "2026-11-02T09:05:04.100Z", "2026-11-02T09:04:00.100Z", 1)
				injected[1] = strings.Replace(injected[1], "2026-11-02T09:05:05.000Z", "2026-11-02T09:04:01.000Z", 1)
				env, _ := installClaudeLive(t, writeLog(t, "live.jsonl", append(injected, claudePrompt(t)...)))
				return env
			},
			elapsedMS: 900,
			injected:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := tt.install(t)
			o := overviewJSON(t, env, "current")
			if c := o.Coverage; (tt.firstTurn && c.TurnsStarted != 0) || c.InjectedTurns != tt.injected {
				t.Errorf("coverage = %+v", c)
			}
			f := findFinding(t, o, "elapsed-span")
			assertMeasurement(t, f, "elapsed_ms", tt.elapsedMS, "derived")
			if got := f.Summary == firstTurnSummary; got != tt.firstTurn {
				t.Errorf("summary = %q, first-turn summary wanted: %v", f.Summary, tt.firstTurn)
			}
			r := run(t, env, "overview", "current")
			if r.code != 0 || !strings.Contains(r.stdout, "Elapsed span [elapsed-span]\n  "+f.Summary+"\n") {
				t.Errorf("text: exit %d, want summary %q in:\n%s", r.code, f.Summary, r.stdout)
			}
		})
	}
}
