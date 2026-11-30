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

// Find returns the rollout logs under root whose file name carries the
// session id. A missing root has no matches.
func Find(root, id string) ([]string, error) {
	suffix := "-" + id + ".jsonl"
	var matches []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "rollout-") && strings.HasSuffix(d.Name(), suffix) {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", root, err)
	}
	return matches, nil
}
