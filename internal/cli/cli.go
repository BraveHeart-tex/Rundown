// Package cli implements the rundown command line: argument parsing, session
// resolution, and rendering reports as text or JSON.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/source"
)

const (
	exitOK      = 0
	exitFailed  = 1
	exitInvalid = 2
)

const usage = `Usage:
  rundown overview [--json] <session>
  rundown evidence [--json] <session> <finding-id>
  rundown sessions [--json] [--agent codex|claude-code] [--project <dir>]

<session> is a Codex or Claude Code session id, a unique id prefix, "last"
for the most recent prior session in this directory, "current" for the
earlier turns of the conversation running rundown, or a path to a session
log.
`

// errUsage marks an invalid invocation.
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

// Run executes rundown with args (excluding the program name) and returns the
// process exit code. getenv supplies environment variables.
func Run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	err := run(args, stdout, stderr, getenv)
	var u errUsage
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &u):
		fmt.Fprintf(stderr, "rundown: %s\n\n%s", u.msg, usage)
		return exitInvalid
	default:
		fmt.Fprintf(stderr, "rundown: %s\n", err)
		return exitFailed
	}
}

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return errUsage{"missing command"}
	}
	switch args[0] {
	case "overview":
		return overview(args[1:], stdout, getenv)
	case "evidence":
		return evidence(args[1:], stdout, getenv)
	case "sessions":
		return sessions(args[1:], stdout, stderr, getenv)
	default:
		return errUsage{fmt.Sprintf("unknown command %q", args[0])}
	}
}

// parseArgs parses flags that may appear before, between, or after positional
// arguments, and requires one positional argument per name. Everything after
// "--" is positional.
func parseArgs(fs *flag.FlagSet, args []string, names ...string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, errUsage{err.Error()}
		}
		rest := fs.Args()
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			pos = append(pos, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	if len(pos) < len(names) {
		return nil, errUsage{"missing " + names[len(pos)]}
	}
	if len(pos) > len(names) {
		return nil, errUsage{fmt.Sprintf("unexpected argument %q", pos[len(names)])}
	}
	return pos, nil
}

func loadReport(ref string, getenv func(string) string) (*analysis.Report, error) {
	s, stable, err := source.Load(ref, getenv)
	if err != nil {
		return nil, err
	}
	return analysis.Build(s, stable), nil
}

func overview(args []string, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("overview", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	pos, err := parseArgs(fs, args, "<session>")
	if err != nil {
		return err
	}
	r, err := loadReport(pos[0], getenv)
	if err != nil {
		return outcome(err, *asJSON, stdout)
	}
	if *asJSON {
		return writeJSON(stdout, r)
	}
	return writeOverviewText(stdout, r)
}

// evidenceResult is the JSON result of the evidence command.
type evidenceResult struct {
	SessionID string                  `json:"session_id"`
	Finding   *analysis.Finding       `json:"finding"`
	Evidence  []analysis.EvidenceItem `json:"evidence"`
}

func evidence(args []string, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("evidence", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	pos, err := parseArgs(fs, args, "<session>", "<finding-id>")
	if err != nil {
		return err
	}
	r, err := loadReport(pos[0], getenv)
	if err != nil {
		return outcome(err, *asJSON, stdout)
	}
	f, ok := r.Finding(pos[1])
	if !ok {
		return fmt.Errorf("unknown finding %q; available: %s", pos[1], strings.Join(r.FindingIDs(), ", "))
	}
	items := f.Evidence()
	if *asJSON {
		return writeJSON(stdout, evidenceResult{SessionID: r.Session.ID, Finding: f, Evidence: items})
	}
	return writeEvidenceText(stdout, r, f, items)
}

// sessionsResult is the JSON result of the sessions command.
type sessionsResult struct {
	Sessions []sessionEntry `json:"sessions"`
}

type sessionEntry struct {
	ID          string `json:"id"`
	Agent       string `json:"agent"`
	CWD         string `json:"cwd"`
	LastEventAt string `json:"last_event_at"`
	Log         string `json:"log"`
}

func sessions(args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	agent := fs.String("agent", "", "list only this agent's sessions")
	project := fs.String("project", "", "list sessions recorded in this directory")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	if agents := source.Agents(); *agent != "" && !slices.Contains(agents, *agent) {
		return errUsage{fmt.Sprintf("unknown agent %q; use %s", *agent, strings.Join(agents, " or "))}
	}
	dir := *project
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		dir = wd
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	entries, skipped, err := source.List(getenv, *agent, dir)
	if err != nil {
		return err
	}
	for _, sk := range skipped {
		fmt.Fprintf(stderr, "rundown: skipped %s: %s\n", sk.Log, sk.Err)
	}
	res := sessionsResult{Sessions: []sessionEntry{}}
	for _, e := range entries {
		res.Sessions = append(res.Sessions, sessionEntry{
			ID: e.ID, Agent: e.Agent, CWD: e.CWD, Log: e.Log,
			LastEventAt: e.LastEvent.UTC().Format(time.RFC3339Nano),
		})
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	return writeSessionsText(stdout, res)
}

// ambiguousOutcome is the JSON result for a session id matching several logs.
type ambiguousOutcome struct {
	Outcome string         `json:"outcome"`
	Session string         `json:"session"`
	Matches []sessionMatch `json:"matches"`
}

// sessionMatch is one session an ambiguous reference matches. Fields other
// than log are omitted when the log cannot be read.
type sessionMatch struct {
	ID          string `json:"id,omitempty"`
	Agent       string `json:"agent,omitempty"`
	CWD         string `json:"cwd,omitempty"`
	LastEventAt string `json:"last_event_at,omitempty"`
	Log         string `json:"log"`
}

// cutoffOutcome is the JSON result for a current-conversation analysis whose
// cutoff the logs cannot establish.
type cutoffOutcome struct {
	Outcome string `json:"outcome"`
	Session string `json:"session"`
	Reason  string `json:"reason"`
}

// outcome turns a load failure into an actionable JSON result where one
// exists. The command still fails.
func outcome(err error, asJSON bool, stdout io.Writer) error {
	var amb *source.AmbiguousError
	var cut *source.CutoffUnavailableError
	switch {
	case !asJSON:
		return err
	case errors.As(err, &cut):
		if werr := writeJSON(stdout, cutoffOutcome{Outcome: "cutoff_unavailable", Session: source.Current, Reason: cut.Reason}); werr != nil {
			return werr
		}
		return err
	case !errors.As(err, &amb):
		return err
	}
	o := ambiguousOutcome{Outcome: "ambiguous_session", Session: amb.Ref}
	for _, m := range amb.Matches {
		sm := sessionMatch{ID: m.ID, Agent: m.Agent, CWD: m.CWD, Log: m.Log}
		if !m.LastEvent.IsZero() {
			sm.LastEventAt = m.LastEvent.UTC().Format(time.RFC3339Nano)
		}
		o.Matches = append(o.Matches, sm)
	}
	if werr := writeJSON(stdout, o); werr != nil {
		return werr
	}
	return err
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
