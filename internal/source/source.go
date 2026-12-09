// Package source resolves a session reference to a session log and reads it
// with the matching provider reader.
package source

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/claude"
	"github.com/BraveHeart-tex/Rundown/internal/codex"
	"github.com/BraveHeart-tex/Rundown/internal/logfile"
)

// maxMatches caps the matches an AmbiguousError lists.
const maxMatches = 10

// AmbiguousError reports a session reference that matches more than one log.
// Matches lists at most maxMatches of them, newest last event first; a match
// whose log cannot be read carries only its Log.
type AmbiguousError struct {
	Ref     string
	Total   int
	Matches []Entry
}

func (e *AmbiguousError) Error() string {
	logs := make([]string, len(e.Matches))
	for i, m := range e.Matches {
		logs[i] = m.Log
	}
	more := ""
	if e.Total > len(e.Matches) {
		more = fmt.Sprintf("\n  (%d more)", e.Total-len(e.Matches))
	}
	return fmt.Sprintf("session %q matches %d logs; pass one id or log path:\n  %s%s",
		e.Ref, e.Total, strings.Join(logs, "\n  "), more)
}

type provider struct {
	agent string
	root  func(func(string) string) string
	// logID returns the session id a log's file name carries.
	logID      func(path string) string
	read       func(path string) (*analysis.Session, error)
	readBefore func(path string, line int) (*analysis.Session, error)
	recognizes func(line []byte) bool
	// list returns every session log under root.
	list func(root string) ([]string, error)
}

var providers = []provider{
	{"codex", codex.Root, codex.LogID, codex.Read, codex.ReadBefore, codex.Recognizes, codex.List},
	{"claude-code", claude.Root, claude.LogID, claude.Read, claude.ReadBefore, claude.Recognizes, claude.List},
}

// Agents returns the agent names a listing can be narrowed to.
func Agents() []string {
	var names []string
	for _, p := range providers {
		names = append(names, p.agent)
	}
	return names
}

// Entry is one session in a listing.
type Entry struct {
	ID        string
	Agent     string
	CWD       string
	LastEvent time.Time
	Log       string
	// Live is true only for the requester's own live session.
	Live bool
}

// SkippedLog is a session log a listing could not read.
type SkippedLog struct {
	Log string
	Err error
}

// List returns the sessions whose recorded cwd equals project, newest last
// event first; project "" lists every project. Threads are not listed. agent
// narrows the listing to one agent; "" lists every agent. Logs that cannot be
// read are returned as skipped rather than failing the listing.
func List(getenv func(string) string, agent, project string) ([]Entry, []SkippedLog, error) {
	liveAgent, live := requester(getenv)
	var entries []Entry
	var skipped []SkippedLog
	located := false
	for _, p := range providers {
		if agent != "" && p.agent != agent {
			continue
		}
		root := p.root(getenv)
		if root == "" {
			continue
		}
		located = true
		logs, err := p.list(root)
		if err != nil {
			return nil, nil, err
		}
		for _, l := range logs {
			s, err := p.read(l)
			if err != nil {
				skipped = append(skipped, SkippedLog{Log: l, Err: err})
				continue
			}
			if (project != "" && s.CWD != project) || s.Thread {
				continue
			}
			entries = append(entries, Entry{
				ID: s.ID, Agent: s.Agent, CWD: s.CWD, LastEvent: s.Last.Timestamp, Log: l,
				Live: live != "" && s.Agent == liveAgent && s.ID == live,
			})
		}
	}
	if !located {
		return nil, nil, errors.New("cannot locate sessions: set CODEX_HOME, CLAUDE_CONFIG_DIR, or HOME")
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if !a.LastEvent.Equal(b.LastEvent) {
			return a.LastEvent.After(b.LastEvent)
		}
		return a.Log < b.Log
	})
	return entries, skipped, nil
}

// Last is the session reference for the most recent prior session.
const Last = "last"

// Current is the session reference for the requester's live conversation,
// up to the turn that made the request.
const Current = "current"

// CutoffUnavailableError reports that the logs cannot establish where the
// request turn of the current conversation starts.
type CutoffUnavailableError struct {
	Reason string
}

func (e *CutoffUnavailableError) Error() string {
	return "current-conversation analysis unavailable: " + e.Reason
}

// Load reads the session that ref names and returns it with a reference that
// names it stably, for commands that point back at it. A reference is a path
// to a session log, Last, Current, or a session id or unique id prefix, looked up
// under each provider's session directory.
func Load(ref string, getenv func(string) string) (*analysis.Session, string, error) {
	if info, err := os.Stat(ref); err == nil && !info.IsDir() {
		p, err := detect(ref)
		if err != nil {
			return nil, "", err
		}
		s, err := readSession(p, ref, getenv)
		return s, ref, err
	}
	switch {
	case ref == "":
		return nil, "", errors.New("empty session reference")
	case ref == Last:
		return loadLast(getenv)
	case ref == Current:
		return loadCurrent(getenv)
	case strings.ContainsRune(ref, filepath.Separator) || strings.HasSuffix(ref, ".jsonl"):
		return nil, "", fmt.Errorf("no session log at %s", ref)
	}

	var searched []string
	var exact, prefixed []match
	for _, p := range providers {
		root := p.root(getenv)
		if root == "" {
			continue
		}
		searched = append(searched, root)
		logs, err := p.list(root)
		if err != nil {
			return nil, "", err
		}
		for _, l := range logs {
			switch id := p.logID(l); {
			case id == ref:
				exact = append(exact, match{p, l})
			case strings.HasPrefix(id, ref):
				prefixed = append(prefixed, match{p, l})
			}
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = prefixed
	}
	switch {
	case len(searched) == 0:
		return nil, "", errors.New("cannot locate sessions: set CODEX_HOME, CLAUDE_CONFIG_DIR, or HOME, or pass a log path")
	case len(matches) == 0:
		return nil, "", fmt.Errorf("no session %q under %s", ref, strings.Join(searched, " or "))
	case len(matches) > 1:
		return nil, "", ambiguous(ref, matches)
	}
	m := matches[0]
	s, err := readSession(m.provider, m.log, getenv)
	if err != nil {
		return nil, "", err
	}
	if len(exact) == 0 {
		// A prefix can come to match other sessions; the full id stays put.
		return s, m.provider.logID(m.log), nil
	}
	return s, ref, nil
}

// readSession reads the selected log and attaches Codex thread work only for
// a resolved report. Listings and ambiguous matches read each log on its own.
func readSession(p provider, path string, getenv func(string) string) (*analysis.Session, error) {
	s, err := p.read(path)
	if err != nil || p.agent != "codex" || s.Thread || s.ID == "" {
		return s, err
	}
	if root := p.root(getenv); root != "" {
		logs, err := p.list(root)
		if err != nil {
			s.UsageUnavailableReason = err.Error()
			s.ToolActivityUnavailableReason = err.Error()
		} else {
			codex.ReadThreads(s, logs)
		}
	}
	return s, nil
}

type match struct {
	provider provider
	log      string
}

// ambiguous describes the matches for ref, newest last event first. Matches
// whose log cannot be read keep their discovery order after the rest.
func ambiguous(ref string, matches []match) *AmbiguousError {
	entries := make([]Entry, len(matches))
	for i, m := range matches {
		entries[i] = Entry{Log: m.log}
		if s, err := m.provider.read(m.log); err == nil {
			entries[i] = Entry{ID: s.ID, Agent: s.Agent, CWD: s.CWD, LastEvent: s.Last.Timestamp, Log: m.log}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].LastEvent.After(entries[j].LastEvent)
	})
	return &AmbiguousError{Ref: ref, Total: len(entries), Matches: entries[:min(len(entries), maxMatches)]}
}

// requester returns the coding agent running rundown and its live session
// id, or "" for both when neither agent identifies itself.
func requester(getenv func(string) string) (agent, live string) {
	if id := getenv("CLAUDE_CODE_SESSION_ID"); getenv("CLAUDECODE") != "" && id != "" {
		return "claude-code", id
	}
	if id := getenv("CODEX_THREAD_ID"); id != "" {
		return "codex", id
	}
	return "", ""
}

// loadLast reads the newest session recorded in the current directory by the
// requesting agent, other than its live session. Without a requesting agent
// it considers every agent. Unreadable logs are skipped.
func loadLast(getenv func(string) string) (*analysis.Session, string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, "", err
	}
	agent, _ := requester(getenv)
	entries, _, err := List(getenv, agent, wd)
	if err != nil {
		return nil, "", err
	}
	for _, e := range entries {
		if e.Live {
			continue
		}
		for _, p := range providers {
			if p.agent == e.Agent {
				s, err := readSession(p, e.Log, getenv)
				if err != nil {
					return nil, "", err
				}
				return s, stableRef(e), nil
			}
		}
	}
	scope := "any agent"
	if agent != "" {
		scope = agent
	}
	return nil, "", fmt.Errorf("no prior %s session recorded in %s", scope, wd)
}

// loadCurrent reads the requester's live session up to its cutoff: the start
// of the request turn. The cutoff moves with each request, so the reference
// stays Current.
func loadCurrent(getenv func(string) string) (*analysis.Session, string, error) {
	agent, live := requester(getenv)
	if agent == "" {
		return nil, "", &CutoffUnavailableError{"no requesting agent: Rundown is not running inside a Codex or Claude Code conversation"}
	}
	var p provider
	for _, c := range providers {
		if c.agent == agent {
			p = c
		}
	}
	root := p.root(getenv)
	if root == "" {
		return nil, "", &CutoffUnavailableError{"cannot locate " + agent + " sessions: set CODEX_HOME, CLAUDE_CONFIG_DIR, or HOME"}
	}
	logs, err := p.list(root)
	if err != nil {
		return nil, "", err
	}
	log := ""
	for _, l := range logs {
		if p.logID(l) == live {
			log = l
			break
		}
	}
	if log == "" {
		return nil, "", &CutoffUnavailableError{fmt.Sprintf("no live %s log for session %s under %s", agent, live, root)}
	}
	full, err := p.read(log)
	if err != nil {
		return nil, "", err
	}
	t, reason := analysis.RequestTurn(full)
	if t == nil {
		return nil, "", &CutoffUnavailableError{reason}
	}
	s, err := p.readBefore(log, t.Started.Line)
	if err != nil {
		return nil, "", err
	}
	// Identity can be recorded only on the request turn's records.
	s.ID, s.CWD, s.AgentVersion, s.Thread = full.ID, full.CWD, full.AgentVersion, full.Thread
	s.Cutoff = &analysis.Cutoff{TurnID: t.ID, Ref: *t.Started}
	if agent == "codex" && !full.Thread {
		codex.ReadThreads(s, logs)
	}
	return s, Current, nil
}

// stableRef names an entry by its id, or by its log when the id is not
// recorded.
func stableRef(e Entry) string {
	if e.ID == "" {
		return e.Log
	}
	return e.ID
}

// detect picks the provider whose reader recognizes the first recognizable
// record in the log.
func detect(path string) (provider, error) {
	f, err := logfile.Open(path)
	if err != nil {
		return provider{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<30)
	for sc.Scan() {
		for _, p := range providers {
			if p.recognizes(sc.Bytes()) {
				return p, nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return provider{}, fmt.Errorf("read %s: %w", path, err)
	}
	return provider{}, fmt.Errorf("%s is not a Codex or Claude Code session log", path)
}
