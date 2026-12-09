// Package cli implements the rundown command line: argument parsing, session
// resolution, and rendering reports as text or JSON.
package cli

import (
	"bytes"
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
  rundown turns [--json] [--sort order|tokens|activity] [--limit <n>] <session>
  rundown evidence [--json] [--limit <n>] <session> <finding-id>
  rundown sessions [--json] [--agent codex|claude-code]
                   [--project <dir> | --all-projects] [--limit <n>]
  rundown compare [--json] <session> <session> [<session>...]

<session> is a Codex or Claude Code session id, a unique id prefix, "last"
for the most recent prior session in this directory, "current" for the
earlier turns of the conversation running rundown, or a path to a session
log. compare takes 2 to 5 sessions and does not accept "current".
evidence returns at most 20 records unless --limit says otherwise; 0 returns all.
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
	case "turns":
		return turns(args[1:], stdout, getenv)
	case "evidence":
		return evidence(args[1:], stdout, getenv)
	case "sessions":
		return sessions(args[1:], stdout, stderr, getenv)
	case "compare":
		return compare(args[1:], stdout, getenv)
	default:
		return errUsage{fmt.Sprintf("unknown command %q", args[0])}
	}
}

// parseArgs parses flags that may appear before, between, or after positional
// arguments, and requires one positional argument per name. Everything after
// "--" is positional.
func parseArgs(fs *flag.FlagSet, args []string, names ...string) ([]string, error) {
	pos, err := parsePositional(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) < len(names) {
		return nil, errUsage{"missing " + names[len(pos)]}
	}
	if len(pos) > len(names) {
		return nil, errUsage{fmt.Sprintf("unexpected argument %q", pos[len(names)])}
	}
	return pos, nil
}

// parsePositional parses flags anywhere among args and returns the positional
// arguments.
func parsePositional(fs *flag.FlagSet, args []string) ([]string, error) {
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

// defaultEvidenceLimit bounds evidence output so it stays a small part of an
// agent's context.
const defaultEvidenceLimit = 20

// evidenceResult is the JSON result of the evidence command.
type evidenceResult struct {
	SessionID string                  `json:"session_id"`
	Finding   *analysis.Finding       `json:"finding"`
	Evidence  []analysis.EvidenceItem `json:"evidence"`
	Total     int                     `json:"total"`
	Truncated bool                    `json:"truncated"`
}

func evidence(args []string, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("evidence", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	limit := fs.Int("limit", defaultEvidenceLimit, "maximum evidence records; 0 for all")
	pos, err := parseArgs(fs, args, "<session>", "<finding-id>")
	if err != nil {
		return err
	}
	if *limit < 0 {
		return errUsage{fmt.Sprintf("--limit takes 0 or a positive integer, got %d", *limit)}
	}
	r, err := loadReport(pos[0], getenv)
	if err != nil {
		return outcome(err, *asJSON, stdout)
	}
	f, ok := r.Finding(pos[1])
	if !ok {
		return fmt.Errorf("unknown finding %q; available: %s", pos[1], strings.Join(r.FindingIDs(), ", "))
	}
	items, total := f.Evidence(*limit)
	if *asJSON {
		return writeJSON(stdout, evidenceResult{SessionID: r.Session.ID, Finding: f, Evidence: items,
			Total: total, Truncated: len(items) < total})
	}
	return writeEvidenceText(stdout, r, f, items, total)
}

const (
	minCompared = 2
	maxCompared = 5
)

func compare(args []string, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	refs, err := parsePositional(fs, args)
	if err != nil {
		return err
	}
	if len(refs) < minCompared || len(refs) > maxCompared {
		return errUsage{fmt.Sprintf("compare takes %d to %d sessions, got %d", minCompared, maxCompared, len(refs))}
	}
	if slices.Contains(refs, source.Current) {
		return errUsage{`compare does not accept "current"; pass finished sessions`}
	}
	reports := make([]*analysis.Report, len(refs))
	for i, ref := range refs {
		r, err := loadReport(ref, getenv)
		if err != nil {
			return outcome(err, *asJSON, stdout)
		}
		for j, prev := range reports[:i] {
			if sameSession(prev.Session, r.Session) {
				err := &duplicateError{ID: r.Session.ID, Refs: []string{refs[j], ref}}
				return outcome(err, *asJSON, stdout)
			}
		}
		reports[i] = r
	}
	c := analysis.Compare(reports)
	if *asJSON {
		return writeJSON(stdout, c)
	}
	return writeCompareText(stdout, c)
}

// sameSession reports whether two reports cover one session: the same
// recorded id from the same agent, or the same logs when no id is recorded.
func sameSession(a, b analysis.SessionInfo) bool {
	if a.Agent != b.Agent {
		return false
	}
	if a.ID != "" || b.ID != "" {
		return a.ID == b.ID
	}
	return slices.Equal(a.Logs, b.Logs)
}

// duplicateError reports two compare references that resolve to one session.
type duplicateError struct {
	ID   string
	Refs []string
}

func (e *duplicateError) Error() string {
	return fmt.Sprintf("%q and %q both resolve to session %s; compare distinct sessions", e.Refs[0], e.Refs[1], e.ID)
}

// duplicateOutcome is the JSON result for compare references that resolve to
// one session.
type duplicateOutcome struct {
	Outcome string   `json:"outcome"`
	Session string   `json:"session"`
	Refs    []string `json:"refs"`
}

// sessionsResult is the JSON result of the sessions command.
type sessionsResult struct {
	Sessions []sessionEntry `json:"sessions"`
	// Total counts the rows before --limit.
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

type sessionEntry struct {
	ID          string `json:"id"`
	Agent       string `json:"agent"`
	CWD         string `json:"cwd"`
	LastEventAt string `json:"last_event_at"`
	Log         string `json:"log"`
	IsLive      bool   `json:"is_live"`
}

func sessions(args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	agent := fs.String("agent", "", "list only this agent's sessions")
	project := fs.String("project", "", "list sessions recorded in this directory")
	allProjects := fs.Bool("all-projects", false, "list sessions from every directory")
	limit := fs.Int("limit", 0, "list at most this many sessions")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	limited := false
	fs.Visit(func(f *flag.Flag) { limited = limited || f.Name == "limit" })
	if limited && *limit < 1 {
		return errUsage{fmt.Sprintf("--limit takes a positive integer, got %d", *limit)}
	}
	if *allProjects && *project != "" {
		return errUsage{"--all-projects and --project cannot be combined"}
	}
	if agents := source.Agents(); *agent != "" && !slices.Contains(agents, *agent) {
		return errUsage{fmt.Sprintf("unknown agent %q; use %s", *agent, strings.Join(agents, " or "))}
	}
	dir := ""
	if !*allProjects {
		var err error
		if dir, err = projectDir(*project); err != nil {
			return err
		}
	}
	entries, skipped, err := source.List(getenv, *agent, dir)
	if err != nil {
		return err
	}
	for _, sk := range skipped {
		fmt.Fprintf(stderr, "rundown: skipped %s: %s\n", sk.Log, sk.Err)
	}
	res := sessionsResult{Sessions: []sessionEntry{}, Total: len(entries)}
	if limited && len(entries) > *limit {
		entries, res.Truncated = entries[:*limit], true
	}
	for _, e := range entries {
		res.Sessions = append(res.Sessions, sessionEntry{
			ID: e.ID, Agent: e.Agent, CWD: e.CWD, Log: e.Log,
			LastEventAt: e.LastEvent.UTC().Format(time.RFC3339Nano),
			IsLive:      e.Live,
		})
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	return writeSessionsText(stdout, res)
}

// projectDir returns the absolute directory a listing matches: dir, or the
// working directory when dir is "".
func projectDir(dir string) (string, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = wd
	}
	return filepath.Abs(dir)
}

// ambiguousOutcome is the JSON result for a session id matching several logs.
type ambiguousOutcome struct {
	Outcome   string         `json:"outcome"`
	Session   string         `json:"session"`
	Matches   []sessionMatch `json:"matches"`
	Total     int            `json:"total"`
	Truncated bool           `json:"truncated"`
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
	var dup *duplicateError
	switch {
	case !asJSON:
		return err
	case errors.As(err, &dup):
		if werr := writeJSON(stdout, duplicateOutcome{Outcome: "duplicate_session", Session: dup.ID, Refs: dup.Refs}); werr != nil {
			return werr
		}
		return err
	case errors.As(err, &cut):
		if werr := writeJSON(stdout, cutoffOutcome{Outcome: "cutoff_unavailable", Session: source.Current, Reason: cut.Reason}); werr != nil {
			return werr
		}
		return err
	case !errors.As(err, &amb):
		return err
	}
	o := ambiguousOutcome{Outcome: "ambiguous_session", Session: amb.Ref,
		Total: amb.Total, Truncated: len(amb.Matches) < amb.Total}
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

// schemaVersion versions every top-level JSON result and outcome. It is raised
// only on an incompatible change; objects nested in a result do not repeat it.
const schemaVersion = 1

// writeJSON writes v, which must encode as a JSON object, as one indented
// object led by schema_version.
func writeJSON(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(body) < 2 || body[0] != '{' {
		return fmt.Errorf("JSON result %T is not an object", v)
	}
	versioned := fmt.Appendf(nil, `{"schema_version":%d`, schemaVersion)
	if body[1] != '}' {
		versioned = append(versioned, ',')
	}
	versioned = append(versioned, body[1:]...)
	var out bytes.Buffer
	if err := json.Indent(&out, versioned, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	_, err = out.WriteTo(w)
	return err
}
