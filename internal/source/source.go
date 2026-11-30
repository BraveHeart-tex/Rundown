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
)

// AmbiguousError reports a session id that matches more than one log.
type AmbiguousError struct {
	Ref  string
	Logs []string
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("session %q matches %d logs; pass one log path:\n  %s",
		e.Ref, len(e.Logs), strings.Join(e.Logs, "\n  "))
}

type provider struct {
	agent      string
	root       func(func(string) string) string
	find       func(root, id string) ([]string, error)
	read       func(path string) (*analysis.Session, error)
	recognizes func(line []byte) bool
	// list returns every session log under root; nil when the provider
	// does not support listing yet.
	list func(root string) ([]string, error)
}

var providers = []provider{
	{"codex", codex.Root, codex.Find, codex.Read, codex.Recognizes, codex.List},
	{"claude-code", claude.Root, claude.Find, claude.Read, claude.Recognizes, nil},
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
}

// SkippedLog is a session log a listing could not read.
type SkippedLog struct {
	Log string
	Err error
}

// List returns the sessions whose recorded cwd equals project, newest last
// event first. agent narrows the listing to one agent; "" lists every agent.
// Logs that cannot be read are returned as skipped rather than failing the
// listing.
func List(getenv func(string) string, agent, project string) ([]Entry, []SkippedLog, error) {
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
		if p.list == nil {
			continue
		}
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
			if s.CWD != project {
				continue
			}
			entries = append(entries, Entry{ID: s.ID, Agent: s.Agent, CWD: s.CWD, LastEvent: s.Last.Timestamp, Log: l})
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

type match struct {
	provider provider
	log      string
}

// Load reads the session that ref names. A reference is either a path to a
// session log or a session id, which is looked up under each provider's
// session directory.
func Load(ref string, getenv func(string) string) (*analysis.Session, error) {
	if info, err := os.Stat(ref); err == nil && !info.IsDir() {
		p, err := detect(ref)
		if err != nil {
			return nil, err
		}
		return p.read(ref)
	}
	if strings.ContainsRune(ref, filepath.Separator) || strings.HasSuffix(ref, ".jsonl") {
		return nil, fmt.Errorf("no session log at %s", ref)
	}

	var searched []string
	var matches []match
	for _, p := range providers {
		root := p.root(getenv)
		if root == "" {
			continue
		}
		searched = append(searched, root)
		logs, err := p.find(root, ref)
		if err != nil {
			return nil, err
		}
		for _, l := range logs {
			matches = append(matches, match{p, l})
		}
	}
	switch {
	case len(searched) == 0:
		return nil, errors.New("cannot locate sessions: set CODEX_HOME, CLAUDE_CONFIG_DIR, or HOME, or pass a log path")
	case len(matches) == 0:
		return nil, fmt.Errorf("no session %q under %s", ref, strings.Join(searched, " or "))
	case len(matches) > 1:
		amb := &AmbiguousError{Ref: ref}
		for _, m := range matches {
			amb.Logs = append(amb.Logs, m.log)
		}
		return nil, amb
	}
	return matches[0].provider.read(matches[0].log)
}

// detect picks the provider whose reader recognizes the first recognizable
// record in the log.
func detect(path string) (provider, error) {
	f, err := os.Open(path)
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
