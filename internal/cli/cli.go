// Package cli implements the rundown command line: argument parsing, session
// resolution, and rendering reports as text or JSON.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
)

const (
	exitOK      = 0
	exitFailed  = 1
	exitInvalid = 2
)

const usage = `Usage:
  rundown overview [--json] <session>
  rundown evidence [--json] <session> <finding-id>

<session> is a Codex session id or a path to a Codex rollout log.
`

// errUsage marks an invalid invocation.
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

// Run executes rundown with args (excluding the program name) and returns the
// process exit code. getenv supplies environment variables.
func Run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	err := run(args, stdout, getenv)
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

func run(args []string, stdout io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return errUsage{"missing command"}
	}
	switch args[0] {
	case "overview":
		return overview(args[1:], stdout, getenv)
	case "evidence":
		return evidence(args[1:], stdout, getenv)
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
	path, err := codex.Locate(ref, getenv)
	if err != nil {
		return nil, err
	}
	s, err := codex.Read(path)
	if err != nil {
		return nil, err
	}
	return analysis.Build(s, ref), nil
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

// ambiguousOutcome is the JSON result for a session id matching several logs.
type ambiguousOutcome struct {
	Outcome string         `json:"outcome"`
	Session string         `json:"session"`
	Matches []sessionMatch `json:"matches"`
}

type sessionMatch struct {
	Log string `json:"log"`
}

// outcome turns a load failure into an actionable JSON result where one
// exists. The command still fails.
func outcome(err error, asJSON bool, stdout io.Writer) error {
	var amb *codex.AmbiguousError
	if !asJSON || !errors.As(err, &amb) {
		return err
	}
	o := ambiguousOutcome{Outcome: "ambiguous_session", Session: amb.Ref}
	for _, l := range amb.Logs {
		o.Matches = append(o.Matches, sessionMatch{Log: l})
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
