package analysis

import (
	"regexp"
	"strings"
)

var simpleCDPrefix = regexp.MustCompile(`^cd[ \t]+(?:[-./~+@:%=\w]+|'[^']+'|"[^"$\x60\\]+")[ \t]*&&[ \t]*`)

func (fl failure) expectedExit() bool {
	d := fl.diagnostics
	if fl.outcome.DenialSource != "" || d == nil || d.ExitCode == nil || *d.ExitCode != 1 || !d.OutputEmpty {
		return false
	}
	switch fl.call.Name {
	case "Bash", "exec_command", "shell_command":
	default:
		return false
	}

	line := strings.TrimSpace(fl.call.Input)
	if prefix := simpleCDPrefix.FindStringIndex(line); prefix != nil {
		line = line[prefix[1]:]
	}
	word := line
	if end := strings.IndexAny(line, " \t"); end >= 0 {
		word = line[:end]
	}
	switch word {
	case "grep", "rg", "diff", "cmp", "test", "[":
		return simpleShellLine(line)
	default:
		return false
	}
}

// simpleShellLine rejects visible shell control syntax and substitutions on the
// captured line. Quotes and escapes can make operator characters literal.
func simpleShellLine(line string) bool {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case escaped:
			escaped = false
		case c == quote:
			quote = 0
		case quote == '\'':
			continue
		case c == '\\':
			escaped = true
		case c == '`' || (c == '$' && i+1 < len(line) && strings.ContainsRune("([", rune(line[i+1]))):
			return false
		case quote != 0:
			continue
		case c == '$' && i+1 < len(line) && line[i+1] == '\'':
			return false // ANSI-C quoting has its own escape rules.
		case c == '\'' || c == '"':
			quote = c
		case strings.ContainsRune(";&|<>()", rune(c)):
			return false
		}
	}
	return quote == 0 && !escaped
}
