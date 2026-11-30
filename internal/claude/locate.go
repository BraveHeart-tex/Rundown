package claude

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Root returns the directory searched for Claude Code session logs:
// $CLAUDE_CONFIG_DIR/projects, or ~/.claude/projects when CLAUDE_CONFIG_DIR
// is unset. It returns "" when neither variable is set.
func Root(getenv func(string) string) string {
	dir := getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			return ""
		}
		dir = filepath.Join(home, ".claude")
	}
	return filepath.Join(dir, "projects")
}

// Find returns the session logs named <id>.jsonl in the project directories
// under root. A missing root has no matches.
func Find(root, id string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", root, err)
	}
	var matches []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(root, e.Name(), id+".jsonl")
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			matches = append(matches, p)
		}
	}
	return matches, nil
}

// List returns every session log directly inside the project directories
// under root. Subagent logs under <id>/subagents/ are not listed. A missing
// root has none.
func List(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", root, err)
	}
	var logs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("search %s: %w", dir, err)
		}
		for _, f := range files {
			if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".jsonl") {
				logs = append(logs, filepath.Join(dir, f.Name()))
			}
		}
	}
	return logs, nil
}
