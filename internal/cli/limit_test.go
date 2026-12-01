package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// responseTokens gives response i (1-30) a distinct size: a permutation of
// 1..30 so the largest responses are spread through the log.
func responseTokens(i int) int { return (7 * i) % 31 }

func writeLog(t *testing.T, name string, lines []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeClaudeResponses writes a Claude Code log with 30 responses and no
// cumulative total.
func writeClaudeResponses(t *testing.T) string {
	const head = `"isSidechain":false,"userType":"external","cwd":"/work/example","sessionId":"7c1a0000-0000-4000-8000-000000000001","version":"2.1.300","gitBranch":"main"`
	lines := []string{`{"parentUuid":null,` + head + `,"type":"user","message":{"role":"user","content":"Run the tests."},"uuid":"u1","timestamp":"2026-11-02T09:00:00.000Z","promptId":"p1"}`}
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf(`{"parentUuid":"u1",%s,"type":"assistant","message":{"id":"msg_%d","type":"message","role":"assistant","model":"claude-sanitized","content":[{"type":"text","text":"sanitized"}],"stop_reason":"end_turn","usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":%d}},"requestId":"req_%d","uuid":"a%d","timestamp":"2026-11-02T09:00:%02d.000Z"}`,
			head, i, responseTokens(i), i, i, i))
	}
	return writeLog(t, "claude.jsonl", lines)
}

// writeCodexResponses writes a Codex log with 30 responses followed by the
// cumulative total.
func writeCodexResponses(t *testing.T) string {
	const thread = "01a20000-0000-7000-8000-000000000001"
	usage := func(n int) string {
		return fmt.Sprintf(`{"input_tokens":0,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":%d,"reasoning_output_tokens":0,"total_tokens":%d}`, n, n)
	}
	lines := []string{
		`{"timestamp":"2026-11-01T10:00:00.000Z","type":"session_meta","payload":{"id":"` + thread + `","session_id":"` + thread + `","timestamp":"2026-11-01T10:00:00.000Z","cwd":"/work/example","originator":"codex_cli","cli_version":"0.200.0","source":"cli"}}`,
		`{"timestamp":"2026-11-01T10:00:00.100Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1","root_turn_id":"turn-1","started_at":1793527200,"model_context_window":475000}}`,
		`{"timestamp":"2026-11-01T10:00:00.300Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Run the tests."}]}}`,
	}
	sum := 0
	for i := 1; i <= 30; i++ {
		sum += responseTokens(i)
		lines = append(lines, fmt.Sprintf(`{"timestamp":"2026-11-01T10:00:%02d.000Z","type":"token_usage_record","payload":{"thread_id":"%s","turn_id":"turn-1","response_id":"resp_%d","usage":%s,"turn_token_usage":%s,"thread_token_usage":%s}}`,
			i, thread, i, usage(responseTokens(i)), usage(sum), usage(sum)))
	}
	lines = append(lines,
		fmt.Sprintf(`{"timestamp":"2026-11-01T10:00:31.000Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":%s,"last_token_usage":%s,"model_context_window":475000},"rate_limits":null}}`, usage(sum), usage(responseTokens(30))),
		`{"timestamp":"2026-11-01T10:00:40.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1","root_turn_id":"turn-1","started_at":1793527200,"completed_at":1793527240,"duration_ms":40000,"last_agent_message":"Done."}}`,
	)
	return writeLog(t, "codex.jsonl", lines)
}

type limitedEvidence struct {
	evidenceResult
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

func evidenceJSON(t *testing.T, args ...string) limitedEvidence {
	t.Helper()
	r := run(t, nil, append([]string{"evidence", "--json"}, args...)...)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var e limitedEvidence
	if err := json.Unmarshal([]byte(r.stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	return e
}

// responseIDs returns the response numbers named by per-response items, in
// order, and fails when items are out of log order.
func responseIDs(t *testing.T, e limitedEvidence, prefix string) []int {
	t.Helper()
	var ids []int
	for i, item := range e.Evidence {
		if i > 0 && item.Line <= e.Evidence[i-1].Line {
			t.Errorf("item %d at line %d is out of log order", i, item.Line)
		}
		var n, tokens int
		if _, err := fmt.Sscanf(item.Detail, "response "+prefix+"%d reported %d tokens", &n, &tokens); err == nil {
			ids = append(ids, n)
		}
	}
	return ids
}

func TestEvidenceKeepsTheLargestTwentyResponsesByDefault(t *testing.T) {
	log := writeClaudeResponses(t)

	e := evidenceJSON(t, log, "token-usage")
	if len(e.Evidence) != 20 || e.Total != 30 || !e.Truncated {
		t.Fatalf("got %d items, total %d, truncated %v; want 20, 30, true", len(e.Evidence), e.Total, e.Truncated)
	}
	want := []int{2, 3, 4, 6, 7, 8, 11, 12, 13, 15, 16, 17, 20, 21, 22, 24, 25, 26, 29, 30}
	if got := responseIDs(t, e, "msg_"); !equalInts(got, want) {
		t.Errorf("kept responses = %v, want %v", got, want)
	}

	all := evidenceJSON(t, "--limit", "0", log, "token-usage")
	if len(all.Evidence) != 30 || all.Total != 30 || all.Truncated {
		t.Errorf("--limit 0: got %d items, total %d, truncated %v; want 30, 30, false", len(all.Evidence), all.Total, all.Truncated)
	}
}

func TestCodexEvidenceAlwaysKeepsTheCumulativeTotal(t *testing.T) {
	e := evidenceJSON(t, writeCodexResponses(t), "token-usage")
	if len(e.Evidence) != 20 || e.Total != 31 || !e.Truncated {
		t.Fatalf("got %d items, total %d, truncated %v; want 20, 31, true", len(e.Evidence), e.Total, e.Truncated)
	}
	if last := e.Evidence[19]; last.Record != "event_msg:token_count" || !strings.HasPrefix(last.Detail, "latest cumulative total") {
		t.Errorf("last item = %+v, want the cumulative total", last)
	}
	want := []int{2, 3, 4, 7, 8, 11, 12, 13, 15, 16, 17, 20, 21, 22, 24, 25, 26, 29, 30}
	if got := responseIDs(t, e, "resp_"); !equalInts(got, want) {
		t.Errorf("kept responses = %v, want %v", got, want)
	}
}

func TestEvidenceLimitKeepsTheFirstItemsOfOtherFindings(t *testing.T) {
	e := evidenceJSON(t, "--limit", "2", finishedLog, "tool-activity")
	if len(e.Evidence) != 2 || e.Total != 4 || !e.Truncated {
		t.Fatalf("got %d items, total %d, truncated %v; want 2, 4, true", len(e.Evidence), e.Total, e.Truncated)
	}
	if e.Evidence[0].Line != 7 || e.Evidence[1].Line != 8 {
		t.Errorf("lines = %d, %d; want 7, 8", e.Evidence[0].Line, e.Evidence[1].Line)
	}
}

func TestEvidenceTextStatesHowManyItemsItShows(t *testing.T) {
	log := writeClaudeResponses(t)
	r := run(t, nil, "evidence", log, "token-usage")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	if !strings.Contains(r.stdout, "Showing 20 of 30") || strings.Count(r.stdout, "response msg_") != 20 {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	all := run(t, nil, "evidence", "--limit", "0", log, "token-usage")
	if !strings.Contains(all.stdout, "Showing 30 of 30") {
		t.Errorf("--limit 0 stdout:\n%s", all.stdout)
	}
}

func TestEvidenceCapsEachDetail(t *testing.T) {
	long := strings.Repeat("é", 400)
	log := rewriteLog(t, claudeFinishedLog, `"name":"Bash"`, `"name":"`+long+`"`)

	e := evidenceJSON(t, log, "tool-activity")
	var capped, short bool
	for _, item := range e.Evidence {
		switch {
		case strings.HasPrefix(item.Detail, "call to é"):
			capped = true
			if n := utf8.RuneCountInString(item.Detail); n != 300 || !strings.HasSuffix(item.Detail, "…") {
				t.Errorf("long detail has %d runes, ends %q; want 300 ending in …", n, item.Detail[len(item.Detail)-6:])
			}
		case item.Detail == "call to Read":
			short = true
		}
	}
	if !capped || !short {
		t.Errorf("capped %v, short unchanged %v; evidence = %+v", capped, short, e.Evidence)
	}
}

func TestEvidenceRejectsInvalidLimit(t *testing.T) {
	for _, limit := range []string{"-1", "abc"} {
		r := run(t, nil, "evidence", "--json", "--limit", limit, finishedLog, "token-usage")
		if r.code != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("--limit %s: exit %d, stdout %q, stderr %q", limit, r.code, r.stdout, r.stderr)
		}
	}
}
