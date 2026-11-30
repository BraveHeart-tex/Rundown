package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// Root returns the directory searched for Codex rollout logs:
// $CODEX_HOME/sessions, or ~/.codex/sessions when CODEX_HOME is unset. It
// returns "" when neither variable is set.
func Root(getenv func(string) string) string {
	home := getenv("CODEX_HOME")
	if home == "" {
		userHome := getenv("HOME")
		if userHome == "" {
			return ""
		}
		home = filepath.Join(userHome, ".codex")
	}
	return filepath.Join(home, "sessions")
}

// LogID returns the session id carried in a rollout log's file name,
// rollout-<timestamp>-<id>.jsonl, or "" when the name has another form.
func LogID(path string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "rollout-"), ".jsonl")
	// The timestamp is YYYY-MM-DDTHH-MM-SS.
	const stamp = len("2006-01-02T15-04-05")
	if len(name) <= stamp+1 || name[stamp] != '-' {
		return ""
	}
	return name[stamp+1:]
}

// List returns every rollout log under root. A missing root has none.
func List(root string) ([]string, error) {
	return walk(root, func(name string) bool { return strings.HasSuffix(name, ".jsonl") })
}

// walk returns the rollout logs under root whose file name keep accepts.
func walk(root string, keep func(name string) bool) ([]string, error) {
	var matches []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "rollout-") && keep(d.Name()) {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", root, err)
	}
	return matches, nil
}
