package cli_test

import (
	"encoding/json"
	"testing"
)

// lastEnv returns the environment for a `last` test: both agents' session
// roots plus any requesting-agent variables.
func lastEnv(codexHome, claudeDir string, agentVars map[string]string) map[string]string {
	env := map[string]string{"CODEX_HOME": codexHome, "CLAUDE_CONFIG_DIR": claudeDir}
	for k, v := range agentVars {
		env[k] = v
	}
	return env
}

// writeLastFixtures records, in the current directory, a prior and a live
// session for each agent, plus a newer Codex session in another directory.
// The live Claude Code session is the newest one overall.
func writeLastFixtures(t *testing.T) (codexHome, claudeDir string) {
	t.Helper()
	codexHome, claudeDir = t.TempDir(), t.TempDir()
	wd := workingDir(t)
	writeCodexLog(t, codexHome, "codex-prior", wd, "2026-11-01T08:00:00Z", "2026-11-01T08:30:00Z")
	writeClaudeLog(t, claudeDir, "-wd", "claude-prior", wd, "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	writeCodexLog(t, codexHome, "codex-live", wd, "2026-11-01T10:00:00Z", "2026-11-01T10:30:00Z")
	writeClaudeLog(t, claudeDir, "-wd", "claude-live", wd, "2026-11-01T11:00:00Z", "2026-11-01T11:30:00Z")
	writeCodexLog(t, codexHome, "codex-elsewhere", "/work/elsewhere", "2026-11-01T12:00:00Z", "2026-11-01T12:30:00Z")
	return codexHome, claudeDir
}

func TestOverviewLastFromClaudeCodeSkipsLiveSession(t *testing.T) {
	codexHome, claudeDir := writeLastFixtures(t)
	env := lastEnv(codexHome, claudeDir, map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": "claude-live"})

	o := overviewJSON(t, env, "last")

	if o.Session.ID != "claude-prior" {
		t.Fatalf("session = %q, want claude-prior", o.Session.ID)
	}
	if got := o.Findings[0].EvidenceCommand; got != "rundown evidence claude-prior "+o.Findings[0].ID {
		t.Errorf("evidence_command = %q, want the resolved id", got)
	}
}

func TestOverviewLastFromCodexSkipsLiveSession(t *testing.T) {
	codexHome, claudeDir := writeLastFixtures(t)
	env := lastEnv(codexHome, claudeDir, map[string]string{"CODEX_THREAD_ID": "codex-live"})

	if o := overviewJSON(t, env, "last"); o.Session.ID != "codex-prior" {
		t.Fatalf("session = %q, want codex-prior", o.Session.ID)
	}
}

func TestOverviewLastWithoutRequestingAgentPicksNewestFromEitherSource(t *testing.T) {
	codexHome, claudeDir := writeLastFixtures(t)

	if o := overviewJSON(t, lastEnv(codexHome, claudeDir, nil), "last"); o.Session.ID != "claude-live" {
		t.Fatalf("session = %q, want claude-live", o.Session.ID)
	}
}

func TestOverviewLastFailsWithoutEligibleSession(t *testing.T) {
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	writeClaudeLog(t, claudeDir, "-wd", "claude-live", workingDir(t), "2026-11-01T11:00:00Z", "2026-11-01T11:30:00Z")
	env := lastEnv(codexHome, claudeDir, map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": "claude-live"})

	r := run(t, env, "overview", "--json", "last")
	if r.code != 1 || r.stdout != "" || r.stderr == "" {
		t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

func TestOverviewResolvesUniqueIDPrefix(t *testing.T) {
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	writeCodexLog(t, codexHome, "019a3b00-0000-7000-8000-000000000001", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:30:00Z")
	writeClaudeLog(t, claudeDir, "-work-a", "5d2e0000-0000-4000-8000-000000000001", "/work/a", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	env := lastEnv(codexHome, claudeDir, nil)

	if o := overviewJSON(t, env, "019a3b"); o.Session.ID != "019a3b00-0000-7000-8000-000000000001" {
		t.Errorf("codex prefix: session = %q", o.Session.ID)
	}
	if o := overviewJSON(t, env, "5d2e"); o.Session.ID != "5d2e0000-0000-4000-8000-000000000001" {
		t.Errorf("claude-code prefix: session = %q", o.Session.ID)
	}
}

func TestOverviewListsEnrichedMatchesForAmbiguousPrefix(t *testing.T) {
	codexHome, claudeDir := t.TempDir(), t.TempDir()
	for i := range 10 {
		writeCodexLog(t, codexHome, "abc0000"+string(rune('a'+i)), "/work/a",
			"2026-11-01T08:00:00Z", "2026-11-01T08:1"+string(rune('0'+i))+":00Z")
	}
	claudeLog := writeClaudeLog(t, claudeDir, "-work-b", "abc0000z", "/work/b", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	env := lastEnv(codexHome, claudeDir, nil)

	r := run(t, env, "overview", "--json", "abc")
	if r.code != 1 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	out := ambiguousJSON(t, r)
	if out.Outcome != "ambiguous_session" || out.Session != "abc" || len(out.Matches) != 10 {
		t.Fatalf("outcome = %s %q with %d matches, want ambiguous_session with 10", out.Outcome, out.Session, len(out.Matches))
	}
	if out.Total != 11 || !out.Truncated {
		t.Errorf("total %d, truncated %v; want 11, true", out.Total, out.Truncated)
	}
	want := listedSession{ID: "abc0000z", Agent: "claude-code", CWD: "/work/b", LastEventAt: "2026-11-01T09:30:00Z", Log: claudeLog}
	if out.Matches[0] != want {
		t.Errorf("newest match = %+v, want %+v", out.Matches[0], want)
	}
	if out.Matches[1].ID != "abc0000j" || out.Matches[1].Agent != "codex" || out.Matches[1].CWD != "/work/a" {
		t.Errorf("second match = %+v, want abc0000j from codex", out.Matches[1])
	}

	two := t.TempDir()
	writeCodexLog(t, two, "abd0000a", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:10:00Z")
	writeCodexLog(t, two, "abd0000b", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:20:00Z")
	r = run(t, lastEnv(two, t.TempDir(), nil), "overview", "--json", "abd")
	if out := ambiguousJSON(t, r); r.code != 1 || len(out.Matches) != 2 || out.Total != 2 || out.Truncated {
		t.Errorf("two matches: exit %d, %d matches, total %d, truncated %v; want 1, 2, 2, false",
			r.code, len(out.Matches), out.Total, out.Truncated)
	}
}

type ambiguousResult struct {
	Outcome   string          `json:"outcome"`
	Session   string          `json:"session"`
	Matches   []listedSession `json:"matches"`
	Total     int             `json:"total"`
	Truncated bool            `json:"truncated"`
}

func ambiguousJSON(t *testing.T, r result) ambiguousResult {
	t.Helper()
	var out ambiguousResult
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	return out
}

func TestOverviewLastFromCodexSkipsNewerThreads(t *testing.T) {
	for _, kind := range []string{"subagent", "guardian_review", "fork"} {
		t.Run(kind, func(t *testing.T) {
			codexHome := t.TempDir()
			wd := workingDir(t)
			writeCodexMainSession(t, codexHome, "01a20000-0000-7000-8000-000000000001", wd, "2026-11-01T08:00:00Z")
			writeCodexMainSession(t, codexHome, "01a20000-0000-7000-8000-000000000009", wd, "2026-11-01T12:00:00Z")
			writeCodexThread(t, codexHome, kind, "01a20000-0000-7000-8000-000000000002", "01a20000-0000-7000-8000-000000000001", wd, "2026-11-01T09:00:00Z")
			env := lastEnv(codexHome, t.TempDir(), map[string]string{"CODEX_THREAD_ID": "01a20000-0000-7000-8000-000000000009"})

			if o := overviewJSON(t, env, "last"); o.Session.ID != "01a20000-0000-7000-8000-000000000001" {
				t.Fatalf("session = %q, want the main session", o.Session.ID)
			}
		})
	}
}

func TestOverviewResolvesCodexThreadByIDPrefixAndLog(t *testing.T) {
	codexHome := t.TempDir()
	const id = "01a20000-0000-7000-8000-000000000002"
	log := writeCodexThread(t, codexHome, "guardian_review", id, "01a20000-0000-7000-8000-000000000001", workingDir(t), "2026-11-01T09:00:00Z")
	env := lastEnv(codexHome, t.TempDir(), nil)

	for _, ref := range []string{id, "01a20000-0000-7000-8000-00000000000", log} {
		if o := overviewJSON(t, env, ref); o.Session.ID != id {
			t.Errorf("overview %s: session = %q, want %q", ref, o.Session.ID, id)
		}
	}
}
