package analysis

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
)

// minRivalShare is the share a slow call or carried result needs to be
// suggested.
const minRivalShare = 0.05

// nextStep suggests at most one improvement. The largest group of at least
// two permission denials sharing a denial signature in one failure scope gets
// a suggestion to pre-approve its input, after user denials, or to review the
// recorded refusals, whatever else the session holds. Otherwise, the largest
// group of at least two ordinary failures sharing a failure signature in one
// scope gets a suggestion to check why it fails, unless a rival (a slow call
// or carried result) holds a larger share. Ties between groups go to the
// earliest first failure.
func nextStep(s *Session, acct *accounting.Accounting, timing *Finding) Finding {
	const savings, unit = "potential_savings_tokens", "tokens"
	f := Finding{ID: "next-step", Title: "Next step"}
	failures, reason := linkFailures(s)
	if reason != "" {
		f.Summary = "Next step is unavailable: " + reason + "."
		f.Measurements = []Measurement{unavailable(savings, unit, reason)}
		return f
	}

	failures = slices.DeleteFunc(failures, failure.expectedExit)
	scope := s.failureScopeLabel()
	if scope != "turn" {
		// The reader appends runs by log path. Order their failures with
		// main-thread failures by recorded time before breaking ties.
		sort.SliceStable(failures, func(i, j int) bool {
			return failures[i].outcome.Timestamp.Before(failures[j].outcome.Timestamp)
		})
	}

	var group *signatureGroup
	if s.DenialsUnavailableReason == "" {
		group = largestSignatureGroup(failures, denialSignature)
	}
	if group == nil {
		group = largestSignatureGroup(failures, failureSignature)
	}
	totalTokens := sessionTotalTokens(acct)
	totalActivity, _ := measurement(timing, "total_observed_activity_ms")
	rival, absent := bestRival(s, acct, totalTokens, totalActivity)
	if group == nil {
		if rival != nil {
			return rival.suggest(f)
		}
		parts := append([]string{"no tool failed at least twice with the same input and error in one " + scope}, absent...)
		reason := parts[len(parts)-1]
		if len(parts) > 1 {
			reason = strings.Join(parts[:len(parts)-1], ", ") + " and " + reason
		}
		f.Summary = "No suggestion: " + reason + "."
		f.Measurements = []Measurement{unavailable(savings, unit, reason)}
		return f
	}

	attempts := map[*ToolCall]bool{}
	for _, fl := range group.failures {
		if fl.attempt != nil {
			attempts[fl.attempt] = true
		}
	}
	m := retryOverhead(s, acct, savings, attempts)
	savedTokens, _ := m.Value.(int64)
	share := concentrationShare("suggestion_share", savedTokens, totalTokens, m.Reason)
	// A denial group always wins. A rival outranks a failure group only with
	// a larger share; a group whose share is unknown does not compete.
	if group.key.denialSource == "" && rival != nil {
		if groupShare, ok := share.Value.(float64); !ok || rival.share > groupShare {
			return rival.suggest(f)
		}
	}

	kind, scopeID := s.scopeIdentity(group.failures[0])
	scopeName := strings.ReplaceAll(kind, "_", " ")
	n := len(group.failures)
	signature := map[string]string{"input": group.input, "error": group.error}
	switch source := group.key.denialSource; source {
	case "":
		f.Summary = fmt.Sprintf("Check why %s fails: %q failed %d times with %q in one %s.",
			group.key.tool, group.input, n, group.error, scopeName)
	case "user":
		target, pronoun := group.target()
		f.Summary = fmt.Sprintf("Pre-approve %s: the user denied %s %d times in one %s.", target, pronoun, n, scopeName)
		signature = map[string]string{"input": group.input, "denial_source": source}
	default:
		target, pronoun := group.target()
		f.Summary = fmt.Sprintf("Review the recorded refusals of %s: refusal source %s refused %s %d times in one %s.",
			target, source, pronoun, n, scopeName)
		signature = map[string]string{"input": group.input, "denial_source": source}
	}

	for _, fl := range group.failures {
		f.evidence = append(f.evidence, failureEvidence(fl)...)
	}
	sort.SliceStable(f.evidence, func(i, j int) bool { return f.evidence[i].Line < f.evidence[j].Line })

	suggestionKind := "failures"
	if group.key.denialSource != "" {
		suggestionKind = "denials"
	}
	f.Measurements = []Measurement{m,
		{Name: "suggestion_signature", Value: signature, Unit: "signature", Basis: Derived},
		{Name: "suggestion_scope_kind", Value: kind, Unit: "scope", Basis: Derived},
		{Name: "suggestion_scope_id", Value: scopeID, Unit: "id", Basis: Derived},
		{Name: "suggestion_failures", Value: n, Unit: "calls", Basis: Derived},
		{Name: "suggestion_kind", Value: suggestionKind, Unit: "kind", Basis: Derived},
		share}
	if m.Basis == Hypothesis {
		f.Summary += fmt.Sprintf(" If that removes its subsequent attempts, a run might save the %d tokens of the responses that issued them; this is a hypothesis.", m.Value)
	}
	return f
}

// rival is a slow call or carried result that competes with a failure group.
type rival struct {
	kind  string // slow_call or carried_result
	spot  *hotspot
	share float64
	// carried is a carried result's tokens; later counts the responses that
	// carried them.
	carried int64
	later   int
}

// bestRival returns the slow call or carried result with the largest share
// of at least minRivalShare, preferring the carried result on a tie, or nil.
// absent explains, per rival kind, why none qualified. Only Claude Code
// sessions have rivals.
func bestRival(s *Session, acct *accounting.Accounting, totalTokens, totalActivity Measurement) (best *rival, absent []string) {
	if s.Agent != "claude-code" {
		return nil, nil
	}
	reason := hotspotsUnavailableReason(s)
	var results map[callKey]*ToolOutcome
	var spots []*hotspot
	if reason == "" {
		results, spots = linkHotspots(s)
	}

	carriedReason := reason
	var carried *rival
	if reason == "" {
		g := measureContextGrowth(s, acct, results)
		_, top := topGrowth(g, spots)
		carriedReason = g.reason
		if carriedReason == "" && top == nil {
			carriedReason = "no tool result's context growth is carried by a later response"
		}
		if carriedReason == "" {
			share := g.byResult[top.result]
			carried = &rival{kind: "carried_result", spot: top, carried: share.carried(), later: share.step.later}
		}
	}

	// The slowest call that does not wait on the user: AskUserQuestion's
	// duration is the user's think time.
	slowReason := reason
	var slow *rival
	if reason == "" {
		for _, h := range spots {
			if h.timed && h.call.Name != "AskUserQuestion" && (slow == nil || h.duration > slow.spot.duration) {
				slow = &rival{kind: "slow_call", spot: h}
			}
		}
		if slow == nil {
			slowReason = "no tool call other than AskUserQuestion has a timestamped linked result"
		}
	}

	var carriedTokens, slowMS int64
	if carried != nil {
		carriedTokens = carried.carried
	}
	if slow != nil {
		slowMS = slow.spot.duration.Milliseconds()
	}
	for _, c := range []struct {
		rival       *rival
		value       int64
		reason      string
		denominator Measurement
		name, below string
	}{
		{carried, carriedTokens, carriedReason, totalTokens, "carried result", "no carried result reached 5% of session tokens"},
		{slow, slowMS, slowReason, totalActivity, "slow call", "no slow call reached 5% of observed activity"},
	} {
		share := concentrationShare("", c.value, c.denominator, c.reason)
		value, ok := share.Value.(float64)
		switch {
		case !ok:
			absent = append(absent, "the "+c.name+" share is unavailable ("+share.Reason+")")
		case value < minRivalShare:
			absent = append(absent, c.below)
		case best == nil || value > best.share:
			c.rival.share = value
			best = c.rival
		}
	}
	return best, absent
}

// suggest fills f with the rival's suggestion, measurements and evidence.
func (r *rival) suggest(f Finding) Finding {
	h := r.spot
	savings := unavailable("potential_savings_tokens", "tokens", "a slow call costs time, not tokens")
	detail := "took " + formatMS(h.duration.Milliseconds())
	if r.kind == "slow_call" {
		f.Summary = fmt.Sprintf("Look into the slowest call: %s took %s, %.3g%% of observed activity; the duration includes any permission-prompt wait.",
			h.named(), formatMS(h.duration.Milliseconds()), 100*r.share)
	} else {
		f.Summary = fmt.Sprintf("Trim the result of %s: %d later responses carried its context growth, %d tokens or %.3g%% of session tokens."+
			" If a smaller result avoids that, a run might save up to those %d tokens; this is a hypothesis.",
			h.named(), r.later, r.carried, 100*r.share, r.carried)
		savings = Measurement{Name: "potential_savings_tokens", Value: r.carried, Unit: "tokens", Basis: Hypothesis}
		detail = fmt.Sprintf("carried by %d later responses (%d tokens)", r.later, r.carried)
	}
	label := h.evidenceLabel()
	f.evidence = []EvidenceItem{
		evidence(h.call.Ref, label+": call record; "+detail),
		evidence(h.result.Ref, label+": result record; "+detail),
	}
	f.Measurements = []Measurement{savings,
		{Name: "suggestion_kind", Value: r.kind, Unit: "kind", Basis: Derived},
		{Name: "suggestion_share", Value: r.share, Unit: "fraction", Basis: Derived}}
	return f
}

// signatureKey identifies a failure signature, or a denial signature when
// denialSource is set, within a failure scope. It holds the full, untruncated
// text so that grouping never depends on display caps.
type signatureKey struct {
	tool, input, error, denialSource string
	scope                            failureScope
}

// signatureGroup is the failures of one signature in one scope, with the
// displayed (home-substituted and capped) input and error.
type signatureGroup struct {
	key        signatureKey
	input      string
	error      string
	failures   []failure
	firstIndex int
}

// scopeIdentity names the kind and recorded ID of a failure's scope: a
// Claude Code subagent run's ID, a Codex thread's session ID, or a turn's ID.
func (s *Session) scopeIdentity(fl failure) (kind, id string) {
	switch {
	case fl.scope.thread != "" && fl.call.Run != nil:
		return "thread", fl.call.Run.ID
	case fl.scope.thread != "":
		return "thread", s.ID
	case fl.scope.run != nil:
		return "subagent_run", fl.scope.run.ID
	default:
		return "turn", fl.scope.turn.ID
	}
}

// target names a denial group's input for the summary: a shell command
// prefix or a file operation, with the pronoun that refers to it.
func (g *signatureGroup) target() (target, pronoun string) {
	if g.key.tool == "Bash" {
		return fmt.Sprintf("Bash commands starting with %q", g.input), "them"
	}
	return fmt.Sprintf("%s on %q", g.key.tool, g.input), "it"
}

// failureSignature pairs the input and first error line of an ordinary
// failure. It reports false for failures outside any turn, thread or run,
// denials, expected exits, known empty output, missing diagnostics and calls
// without a signature input.
func failureSignature(fl failure) (signatureKey, bool) {
	d := fl.diagnostics
	if fl.scope == (failureScope{}) || fl.outcome.DenialSource != "" || fl.expectedExit() ||
		d == nil || d.OutputEmpty || d.Error == "" {
		return signatureKey{}, false
	}
	input, ok := signatureInput(fl.call)
	if !ok {
		return signatureKey{}, false
	}
	return signatureKey{tool: fl.call.Name, input: input, error: d.Error, scope: fl.scope}, true
}

// denialSignature pairs the input and recorded denial source of a permission
// denial. It reports false for ordinary failures, failures outside any turn,
// thread or run, and calls without a signature input.
func denialSignature(fl failure) (signatureKey, bool) {
	if fl.scope == (failureScope{}) || fl.outcome.DenialSource == "" {
		return signatureKey{}, false
	}
	input, ok := signatureInput(fl.call)
	if !ok {
		return signatureKey{}, false
	}
	return signatureKey{tool: fl.call.Name, input: input, denialSource: fl.outcome.DenialSource, scope: fl.scope}, true
}

// signatureInput is the input a signature groups by. A Claude Code Bash or
// Codex shell input is its first two words after any leading directory changes
// and environment assignments; a file tool's is its full path. It reports false
// for calls whose input is missing or only the tool name, and for tools without
// a shell command or file path.
func signatureInput(call ToolCall) (string, bool) {
	input := call.Input
	if input == "" || input == call.Name {
		return "", false
	}
	switch call.Name {
	case "Bash", "exec_command", "shell_command":
		words := commandWords(strings.Fields(input))
		return strings.Join(words[:min(len(words), 2)], " "), true
	case "Read", "Edit", "Write", "MultiEdit", "NotebookEdit":
		return input, true
	default:
		return "", false
	}
}

// commandWords drops, repeatedly, a leading `cd <dir>` followed by `;` or `&&`
// and leading NAME=value assignments, so a signature describes the command
// that ran. Words that are only such prefixes are returned unchanged.
func commandWords(words []string) []string {
	rest := words
	for len(rest) > 0 {
		switch {
		case rest[0] == "cd" && len(rest) >= 3 && (rest[2] == ";" || rest[2] == "&&"):
			rest = rest[3:]
		case rest[0] == "cd" && len(rest) >= 2 && attachedSeparator(rest[1]):
			rest = rest[2:]
		case isAssignment(rest[0]):
			rest = rest[1:]
		default:
			return rest
		}
	}
	return words
}

// attachedSeparator reports whether word is a directory ending in `;` or `&&`.
func attachedSeparator(word string) bool {
	dir, ok := strings.CutSuffix(word, ";")
	if !ok {
		dir, ok = strings.CutSuffix(word, "&&")
	}
	return ok && dir != ""
}

// isAssignment reports whether word is a shell variable assignment NAME=value.
func isAssignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	if !ok || name == "" || name[0] >= '0' && name[0] <= '9' {
		return false
	}
	for _, r := range name {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// largestSignatureGroup groups failures by signature and returns the group of
// at least two failures with the most failures, across tools; ties go to the
// earliest first failure. Nil when no group qualifies.
func largestSignatureGroup(failures []failure, signature func(failure) (signatureKey, bool)) *signatureGroup {
	groups := map[signatureKey]*signatureGroup{}
	var order []*signatureGroup
	for i, fl := range failures {
		key, ok := signature(fl)
		if !ok {
			continue
		}
		g := groups[key]
		if g == nil {
			home, _ := os.UserHomeDir()
			home = strings.TrimRight(home, string(os.PathSeparator))
			g = &signatureGroup{key: key, input: failureText(key.input, home), error: failureText(key.error, home), firstIndex: i}
			groups[key] = g
			order = append(order, g)
		}
		g.failures = append(g.failures, fl)
	}
	var best *signatureGroup
	for _, g := range order {
		if len(g.failures) < 2 {
			continue
		}
		if best == nil || len(g.failures) > len(best.failures) ||
			(len(g.failures) == len(best.failures) && g.firstIndex < best.firstIndex) {
			best = g
		}
	}
	return best
}
