package cli_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// compressRollout replaces the rollout at path with a zstd-compressed copy at
// path+".zst", as Codex stores older rollouts, and returns the new path.
func compressRollout(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	zst := path + ".zst"
	if err := os.WriteFile(zst, enc.EncodeAll(data, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	return zst
}

func TestCodexOverviewReadsCompressedRolloutByID(t *testing.T) {
	env, root := installCodexLive(t, finishedLog)
	plain := findFinding(t, overviewJSON(t, env, codexLiveID), "token-usage")
	zst := compressRollout(t, root)

	o := overviewJSON(t, env, codexLiveID)
	if want := []string{zst}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	f := findFinding(t, o, "token-usage")
	for _, name := range []string{"total_tokens", "input_tokens", "output_tokens", "responses"} {
		if got, want := findMeasurement(t, f, name).Value, findMeasurement(t, plain, name).Value; got != want {
			t.Errorf("%s = %v, want %v as from the plain rollout", name, got, want)
		}
	}
}

func TestCodexOverviewAttachesCompressedThread(t *testing.T) {
	env, root := installCodexLive(t, finishedLog)
	zstRoot := compressRollout(t, root)
	thread := compressRollout(t, installCodexThread(t, env, codexChildID, "subagent"))

	o := overviewJSON(t, env, codexLiveID)
	if want := []string{zstRoot, thread}; !slices.Equal(o.Session.Logs, want) {
		t.Errorf("session.logs = %v, want %v", o.Session.Logs, want)
	}
	f := findFinding(t, o, "token-usage")
	assertMeasurement(t, f, "subagent_runs", 1, "derived")
	assertMeasurement(t, f, "subagent_total_tokens", 1000, "recorded")
}

func TestCodexOverviewReadsCompressedLogPath(t *testing.T) {
	_, root := installCodexLive(t, finishedLog)
	zst := compressRollout(t, root)

	o := overviewJSON(t, nil, zst)
	if o.Session.Agent != "codex" || o.Session.ID != codexLiveID {
		t.Errorf("session = %s %s, want codex %s", o.Session.Agent, o.Session.ID, codexLiveID)
	}
}

func TestCodexSessionsListsRolloutPresentPlainAndCompressedOnce(t *testing.T) {
	_, root := installCodexLive(t, finishedLog)
	home := strings.SplitN(root, "/sessions/", 2)[0]
	data, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	zst := compressRollout(t, root)
	if err := os.WriteFile(root, data, 0o644); err != nil {
		t.Fatal(err)
	}

	out := sessionsJSON(t, map[string]string{"CODEX_HOME": home}, "--all-projects")
	if len(out.Sessions) != 1 || out.Sessions[0].Log != root {
		t.Errorf("sessions = %+v, want one row from %s, not %s", out.Sessions, root, zst)
	}
}

func TestCodexOverviewOfCorruptCompressedRolloutNamesFile(t *testing.T) {
	_, root := installCodexLive(t, finishedLog)
	zst := root + ".zst"
	if err := os.WriteFile(zst, []byte("not zstd data"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := run(t, nil, "overview", "--json", zst)
	if r.code != 1 || !strings.Contains(r.stderr, zst) {
		t.Errorf("exit %d, stderr %q, want exit 1 naming %s", r.code, r.stderr, zst)
	}
}
