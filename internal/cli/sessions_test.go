package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type listedSession struct {
	ID          string `json:"id"`
	Agent       string `json:"agent"`
	CWD         string `json:"cwd"`
	LastEventAt string `json:"last_event_at"`
	Log         string `json:"log"`
}

type sessionList struct {
	Sessions []listedSession `json:"sessions"`
}

// writeCodexLog writes a minimal Codex rollout log for id, recorded in cwd,
// whose records start at start and end at last, and returns its path.
func writeCodexLog(t *testing.T, codexHome, id, cwd, start, last string) string {
	t.Helper()
	dir := filepath.Join(codexHome, "sessions", "2026", "11", "01")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-2026-11-01T10-00-00-"+id+".jsonl")
	body := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%q,"cli_version":"0.200.0"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1","duration_ms":1000}}
`, start, id, cwd, start, last)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func workingDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

func sessionsJSON(t *testing.T, env map[string]string, args ...string) sessionList {
	t.Helper()
	r := run(t, env, append([]string{"sessions", "--json"}, args...)...)
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	if r.stderr != "" {
		t.Errorf("unexpected stderr: %q", r.stderr)
	}
	var l sessionList
	if err := json.Unmarshal([]byte(r.stdout), &l); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if l.Sessions == nil {
		t.Fatalf("sessions is not an array: %s", r.stdout)
	}
	return l
}

func ids(l sessionList) []string {
	var out []string
	for _, s := range l.Sessions {
		out = append(out, s.ID)
	}
	return out
}

func TestSessionsListsCodexSessionsInCurrentDirectoryNewestFirst(t *testing.T) {
	home := t.TempDir()
	wd := workingDir(t)
	olderLog := writeCodexLog(t, home, "older", wd, "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	newerLog := writeCodexLog(t, home, "newer", wd, "2026-11-01T08:00:00Z", "2026-11-01T11:00:00.5Z")
	writeCodexLog(t, home, "elsewhere", "/work/other", "2026-11-01T12:00:00Z", "2026-11-01T12:30:00Z")

	l := sessionsJSON(t, map[string]string{"CODEX_HOME": home})

	want := []listedSession{
		{ID: "newer", Agent: "codex", CWD: wd, LastEventAt: "2026-11-01T11:00:00.5Z", Log: newerLog},
		{ID: "older", Agent: "codex", CWD: wd, LastEventAt: "2026-11-01T09:30:00Z", Log: olderLog},
	}
	if fmt.Sprint(l.Sessions) != fmt.Sprint(want) {
		t.Errorf("sessions = %+v, want %+v", l.Sessions, want)
	}
}

func TestSessionsProjectListsAnotherDirectoryOnly(t *testing.T) {
	home := t.TempDir()
	writeCodexLog(t, home, "here", workingDir(t), "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	writeCodexLog(t, home, "other", "/work/other", "2026-11-01T12:00:00Z", "2026-11-01T12:30:00Z")
	writeCodexLog(t, home, "nested", "/work/other/sub", "2026-11-01T13:00:00Z", "2026-11-01T13:30:00Z")
	env := map[string]string{"CODEX_HOME": home}

	if got := ids(sessionsJSON(t, env, "--project", "/work/other/")); fmt.Sprint(got) != "[other]" {
		t.Errorf("--project sessions = %v, want [other]", got)
	}
	if got := ids(sessionsJSON(t, env)); fmt.Sprint(got) != "[here]" {
		t.Errorf("default sessions = %v, want [here]", got)
	}
}

func TestSessionsAgentNarrowsListing(t *testing.T) {
	home := t.TempDir()
	writeCodexLog(t, home, "codex-one", "/work/example", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	env := map[string]string{"CODEX_HOME": home, "HOME": t.TempDir()}

	if got := ids(sessionsJSON(t, env, "--project", "/work/example", "--agent", "codex")); fmt.Sprint(got) != "[codex-one]" {
		t.Errorf("--agent codex sessions = %v, want [codex-one]", got)
	}
	if got := ids(sessionsJSON(t, env, "--project", "/work/example", "--agent", "claude-code")); len(got) != 0 {
		t.Errorf("--agent claude-code sessions = %v, want none", got)
	}

	r := run(t, env, "sessions", "--json", "--agent", "foo")
	if r.code != 2 {
		t.Errorf("--agent foo exit = %d, want 2", r.code)
	}
	if r.stdout != "" {
		t.Errorf("--agent foo stdout = %q, want empty", r.stdout)
	}
	if !strings.Contains(r.stderr, "foo") {
		t.Errorf("--agent foo stderr does not name the agent: %q", r.stderr)
	}
}

func TestSessionsEmptyListingSucceeds(t *testing.T) {
	env := map[string]string{"CODEX_HOME": filepath.Join(t.TempDir(), "missing")}

	r := run(t, env, "sessions", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	if strings.Join(strings.Fields(r.stdout), "") != `{"sessions":[]}` {
		t.Errorf("stdout = %q, want an empty sessions array", r.stdout)
	}

	r = run(t, env, "sessions")
	if r.code != 0 || r.stdout != "No sessions.\n" {
		t.Errorf("text listing = exit %d, %q", r.code, r.stdout)
	}
}

func TestSessionsTextListsOneSessionPerLine(t *testing.T) {
	home := t.TempDir()
	log := writeCodexLog(t, home, "one", "/work/example", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")

	r := run(t, map[string]string{"CODEX_HOME": home}, "sessions", "--project", "/work/example")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	want := "one  codex  2026-11-01T09:30:00Z  /work/example  " + log + "\n"
	if r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
}

func TestSessionsWarnsAndSkipsUnreadableLog(t *testing.T) {
	home := t.TempDir()
	writeCodexLog(t, home, "good", "/work/example", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	bad := filepath.Join(home, "sessions", "2026", "11", "01", "rollout-2026-11-01T10-00-00-bad.jsonl")
	if err := os.WriteFile(bad, []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := run(t, map[string]string{"CODEX_HOME": home}, "sessions", "--json", "--project", "/work/example")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr: %s", r.code, r.stderr)
	}
	var l sessionList
	if err := json.Unmarshal([]byte(r.stdout), &l); err != nil {
		t.Fatalf("stdout is not one JSON object: %v", err)
	}
	if fmt.Sprint(ids(l)) != "[good]" {
		t.Errorf("sessions = %v, want [good]", ids(l))
	}
	if !strings.Contains(r.stderr, bad) {
		t.Errorf("stderr does not name the skipped log: %q", r.stderr)
	}
}

// writeClaudeLog writes a minimal Claude Code log for id, recorded in cwd,
// whose records start at start and end at last, under the project directory
// named dir, and returns its path.
func writeClaudeLog(t *testing.T, configDir, dir, id, cwd, start, last string) string {
	t.Helper()
	projectDir := filepath.Join(configDir, "projects", dir)
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(projectDir, id+".jsonl")
	writeClaudeRecords(t, path, id, cwd, start, last)
	return path
}

func writeClaudeRecords(t *testing.T, path, id, cwd, start, last string) {
	t.Helper()
	body := fmt.Sprintf(`{"parentUuid":null,"isSidechain":false,"cwd":%q,"sessionId":%q,"version":"2.1.300","type":"user","message":{"role":"user","content":"Run the tests."},"uuid":"u1","timestamp":%q,"promptId":"p1"}
{"parentUuid":"u1","isSidechain":false,"cwd":%q,"sessionId":%q,"version":"2.1.300","type":"assistant","message":{"id":"msg_1","role":"assistant","content":[{"type":"text","text":"Done."}],"usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":5}},"uuid":"a1","timestamp":%q}
`, cwd, id, start, cwd, id, last)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSessionsListsClaudeCodeAndCodexTogetherNewestFirst(t *testing.T) {
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	codexLog := writeCodexLog(t, codexHome, "codex-one", "/work/example", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	claudeLog := writeClaudeLog(t, claudeDir, "-work-example", "claude-one", "/work/example", "2026-11-01T10:00:00Z", "2026-11-01T10:30:00Z")
	writeCodexLog(t, codexHome, "codex-newest", "/work/example", "2026-11-01T11:00:00Z", "2026-11-01T11:30:00Z")

	l := sessionsJSON(t, map[string]string{"CODEX_HOME": codexHome, "CLAUDE_CONFIG_DIR": claudeDir}, "--project", "/work/example")

	if got := ids(l); fmt.Sprint(got) != "[codex-newest claude-one codex-one]" {
		t.Fatalf("sessions = %v, want [codex-newest claude-one codex-one]", got)
	}
	want := []listedSession{
		{ID: "claude-one", Agent: "claude-code", CWD: "/work/example", LastEventAt: "2026-11-01T10:30:00Z", Log: claudeLog},
		{ID: "codex-one", Agent: "codex", CWD: "/work/example", LastEventAt: "2026-11-01T09:30:00Z", Log: codexLog},
	}
	if fmt.Sprint(l.Sessions[1:]) != fmt.Sprint(want) {
		t.Errorf("sessions = %+v, want %+v", l.Sessions[1:], want)
	}
	if got := ids(sessionsJSON(t, map[string]string{"CODEX_HOME": codexHome, "CLAUDE_CONFIG_DIR": claudeDir}, "--project", "/work/example", "--agent", "claude-code")); fmt.Sprint(got) != "[claude-one]" {
		t.Errorf("--agent claude-code sessions = %v, want [claude-one]", got)
	}
}

func TestSessionsMatchesClaudeCodeByRecordedCwd(t *testing.T) {
	claudeDir := t.TempDir()
	// The encoded directory name points at /work/example, but the log
	// records /work/other: the recorded cwd decides the project.
	writeClaudeLog(t, claudeDir, "-work-example", "recorded-other", "/work/other", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	parent := writeClaudeLog(t, claudeDir, "-work-other", "parent", "/work/other", "2026-11-01T10:00:00Z", "2026-11-01T10:30:00Z")
	// A subagent log of parent is not a listed session.
	subagents := filepath.Join(filepath.Dir(parent), "parent", "subagents")
	if err := os.MkdirAll(subagents, 0o755); err != nil {
		t.Fatal(err)
	}
	writeClaudeRecords(t, filepath.Join(subagents, "agent-1.jsonl"), "parent", "/work/other", "2026-11-01T10:05:00Z", "2026-11-01T10:10:00Z")
	env := map[string]string{"CLAUDE_CONFIG_DIR": claudeDir, "HOME": t.TempDir()}

	if got := ids(sessionsJSON(t, env, "--project", "/work/other")); fmt.Sprint(got) != "[parent recorded-other]" {
		t.Errorf("/work/other sessions = %v, want [parent recorded-other]", got)
	}
	if got := ids(sessionsJSON(t, env, "--project", "/work/example")); len(got) != 0 {
		t.Errorf("/work/example sessions = %v, want none", got)
	}
}

// writeCodexThread writes a Codex rollout log for a thread that Codex started
// on parent's behalf, recorded in cwd at start, and returns its path. kind is
// "subagent" for a spawned subagent, "guardian_review" for a review thread,
// or "fork" for a spawned subagent whose log embeds the parent's main-session
// session_meta on line 2.
func writeCodexThread(t *testing.T, codexHome, kind, id, parent, cwd, start string) string {
	t.Helper()
	var meta string
	switch kind {
	case "guardian_review":
		meta = fmt.Sprintf(`"source":{"subagent":{"other":"guardian"}},"thread_source":"guardian_review","parent_thread_id":%q`, parent)
	case "subagent", "fork":
		meta = fmt.Sprintf(`"source":{"subagent":{"thread_spawn":{"parent_thread_id":%q,"depth":1,"agent_nickname":"Kant","agent_role":null}}},"thread_source":"subagent","parent_thread_id":%q`, parent, parent)
	default:
		t.Fatalf("unknown thread kind %q", kind)
	}
	body := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%q,"cli_version":"0.200.0",%s}}
`, start, id, cwd, meta)
	if kind == "fork" {
		body += fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%q,"cli_version":"0.200.0","source":"vscode","thread_source":"user"}}
`, start, parent, cwd)
	}
	body += fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1","duration_ms":1000}}
`, start, start)
	dir := filepath.Join(codexHome, "sessions", "2026", "11", "01")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-2026-11-01T10-00-00-"+id+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeCodexMainSession writes a Codex main session that records a string
// source and thread_source "user", and returns its path.
func writeCodexMainSession(t *testing.T, codexHome, id, cwd, start string) string {
	t.Helper()
	path := writeCodexLog(t, codexHome, id, cwd, start, start)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.Replace(string(b), `"cli_version":"0.200.0"}`, `"cli_version":"0.200.0","source":"vscode","thread_source":"user"}`, 1))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSessionsOmitsCodexThreads(t *testing.T) {
	home := t.TempDir()
	wd := workingDir(t)
	mainLog := writeCodexMainSession(t, home, "01a20000-0000-7000-8000-000000000001", wd, "2026-11-01T09:00:00Z")
	writeCodexThread(t, home, "subagent", "01a20000-0000-7000-8000-000000000002", "01a20000-0000-7000-8000-000000000001", wd, "2026-11-01T10:00:00Z")
	writeCodexThread(t, home, "guardian_review", "01a20000-0000-7000-8000-000000000003", "01a20000-0000-7000-8000-000000000001", wd, "2026-11-01T11:00:00Z")

	l := sessionsJSON(t, map[string]string{"CODEX_HOME": home})

	want := []listedSession{{ID: "01a20000-0000-7000-8000-000000000001", Agent: "codex", CWD: wd, LastEventAt: "2026-11-01T09:00:00Z", Log: mainLog}}
	if fmt.Sprint(l.Sessions) != fmt.Sprint(want) {
		t.Errorf("sessions = %+v, want %+v", l.Sessions, want)
	}
}

func TestSessionsOmitsForkedCodexThreadEmbeddingMainSessionMeta(t *testing.T) {
	home := t.TempDir()
	wd := workingDir(t)
	writeCodexThread(t, home, "fork", "01a20000-0000-7000-8000-000000000002", "01a20000-0000-7000-8000-000000000001", wd, "2026-11-01T10:00:00Z")

	if got := ids(sessionsJSON(t, map[string]string{"CODEX_HOME": home})); len(got) != 0 {
		t.Errorf("sessions = %v, want none", got)
	}
}
