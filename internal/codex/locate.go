package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Locate resolves a session reference to a Codex rollout log. A reference is
// either a path to a log or a session id. Ids are looked up by rollout file
// name under $CODEX_HOME/sessions (default ~/.codex/sessions).
func Locate(ref string, getenv func(string) string) (string, error) {
	if info, err := os.Stat(ref); err == nil && !info.IsDir() {
		return ref, nil
	}
	if strings.ContainsRune(ref, filepath.Separator) || strings.HasSuffix(ref, ".jsonl") {
		return "", fmt.Errorf("no Codex log at %s", ref)
	}

	home := getenv("CODEX_HOME")
	if home == "" {
		userHome := getenv("HOME")
		if userHome == "" {
			return "", errors.New("cannot locate Codex sessions: set CODEX_HOME or HOME, or pass a log path")
		}
		home = filepath.Join(userHome, ".codex")
	}
	root := filepath.Join(home, "sessions")
	suffix := "-" + ref + ".jsonl"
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
		return "", fmt.Errorf("search %s: %w", root, err)
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no Codex session %q under %s", ref, root)
	case 1:
		return matches[0], nil
	default:
		return "", &AmbiguousError{Ref: ref, Logs: matches}
	}
}

// AmbiguousError reports a session id that matches more than one log.
type AmbiguousError struct {
	Ref  string
	Logs []string
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("session %q matches %d logs; pass one log path:\n  %s",
		e.Ref, len(e.Logs), strings.Join(e.Logs, "\n  "))
}
