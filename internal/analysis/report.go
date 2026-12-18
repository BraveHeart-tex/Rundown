package analysis

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// Basis says how a measurement relates to the source log.
type Basis string

const (
	Recorded    Basis = "recorded"
	Derived     Basis = "derived"
	Hypothesis  Basis = "hypothesis"
	Unavailable Basis = "unavailable"
)

// Measurement is one labeled value in a finding.
type Measurement struct {
	Name   string `json:"name"`
	Value  any    `json:"value"`
	Unit   string `json:"unit"`
	Basis  Basis  `json:"basis"`
	Reason string `json:"reason,omitempty"`
}

// Finding is one part of the overview with its supporting evidence.
type Finding struct {
	ID              string        `json:"id"`
	Title           string        `json:"title"`
	Summary         string        `json:"summary"`
	Measurements    []Measurement `json:"measurements"`
	EvidenceCommand string        `json:"evidence_command"`

	evidence []EvidenceItem
	// ranked keeps the heaviest items, rather than the first, when the
	// evidence is limited.
	ranked bool
	// repeated maps each tool that failed at least twice in one turn to its
	// repeated failure count; set by failed-attempts when available.
	repeated map[string]int
}

// EvidenceItem points to one source record that supports a finding.
type EvidenceItem struct {
	Log       string `json:"log"`
	Line      int    `json:"line"`
	Timestamp string `json:"timestamp"`
	Record    string `json:"record"`
	Detail    string `json:"detail"`

	Error        string `json:"error,omitempty"`
	ExitCode     *int   `json:"exit_code,omitempty"`
	OutputEmpty  bool   `json:"output_empty,omitempty"`
	ExpectedExit bool   `json:"expected_exit,omitempty"`
	Input        string `json:"input,omitempty"`
	DenialSource string `json:"denial_source,omitempty"`

	// weight orders items of a ranked finding for limiting; higher is kept.
	weight int64
}

// maxDetail caps the runes in an evidence item's detail.
const maxDetail = 300

// SessionInfo identifies the analyzed session.
type SessionInfo struct {
	ID           string   `json:"id"`
	Agent        string   `json:"agent"`
	Logs         []string `json:"logs"`
	CWD          string   `json:"cwd"`
	AgentVersion string   `json:"agent_version"`
}

// Coverage says what portion of the session the report covers.
type Coverage struct {
	FirstEventAt string `json:"first_event_at"`
	LastEventAt  string `json:"last_event_at"`
	// The turn counts are nil when TurnsReason says why they are
	// unavailable.
	TurnsStarted        *int `json:"turns_started"`
	TurnsCompleted      *int `json:"turns_completed"`
	TurnsInterrupted    *int `json:"turns_interrupted"`
	TurnsWithoutOutcome *int `json:"turns_without_outcome"`
	// InjectedTurns counts turns started by injected input; the turns_*
	// counts cover developer turns only.
	InjectedTurns  *int   `json:"injected_turns"`
	TurnsReason    string `json:"turns_reason,omitempty"`
	RecordsRead    int    `json:"records_read"`
	RecordsSkipped int    `json:"records_skipped"`
	// Cutoff is set for a current-conversation analysis.
	Cutoff *CoverageCutoff `json:"cutoff,omitempty"`
}

// CoverageCutoff is the start record of the request turn; the report covers
// only records before it.
type CoverageCutoff struct {
	TurnID string `json:"turn_id"`
	At     string `json:"at"`
	Log    string `json:"log"`
	Line   int    `json:"line"`
}

// Report is the overview of one session.
type Report struct {
	Session  SessionInfo `json:"session"`
	Coverage Coverage    `json:"coverage"`
	Findings []Finding   `json:"findings"`
}

// Finding returns the finding with the given id.
func (r *Report) Finding(id string) (*Finding, bool) {
	for i := range r.Findings {
		if r.Findings[i].ID == id {
			return &r.Findings[i], true
		}
	}
	return nil, false
}

// FindingIDs lists the report's finding ids in order.
func (r *Report) FindingIDs() []string {
	ids := make([]string, len(r.Findings))
	for i, f := range r.Findings {
		ids[i] = f.ID
	}
	return ids
}

// Evidence returns at most limit of the source records that support the
// finding, in log order, and how many there are in all. A limit of 0 returns
// every record. A ranked finding keeps its heaviest records; others keep their
// first. The result is never nil.
func (f *Finding) Evidence(limit int) (items []EvidenceItem, total int) {
	total = len(f.evidence)
	if limit == 0 || total <= limit {
		return append([]EvidenceItem{}, f.evidence...), total
	}
	if !f.ranked {
		return append([]EvidenceItem{}, f.evidence[:limit]...), total
	}
	order := make([]int, total)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return f.evidence[order[a]].weight > f.evidence[order[b]].weight })
	kept := order[:limit]
	sort.Ints(kept)
	items = make([]EvidenceItem, limit)
	for i, k := range kept {
		items[i] = f.evidence[k]
	}
	return items, total
}

// Build analyzes a session. ref is the session reference the caller used; it
// is embedded in each finding's evidence command.
func Build(s *Session, ref string) *Report {
	r := &Report{
		Session: SessionInfo{
			ID: s.ID, Agent: s.Agent, Logs: s.Logs, CWD: s.CWD, AgentVersion: s.AgentVersion,
		},
		Coverage: coverage(s),
	}
	timing := withSnapshotTiming(s, withObservedActivity(s, turnTiming(s)))
	// Retry overhead, context growth and next-step share the session's
	// accounting with its work placed in turns.
	placed := newTurnPlacer(s).place(s).build()
	r.Findings = []Finding{
		elapsedSpan(s),
		timing,
		tokenUsage(s),
		costEstimate(s),
		toolActivity(s),
		toolHotspots(s, placed),
		failedAttempts(s, placed),
		nextStep(s, placed, &timing),
		turnConcentration(s, &timing),
	}
	for i := range r.Findings {
		r.Findings[i].EvidenceCommand = "rundown evidence " + shellQuote(ref) + " " + r.Findings[i].ID
	}
	return r
}

// shellQuote quotes s for a POSIX shell unless every character is safe
// unquoted.
func shellQuote(s string) string {
	safe := s != ""
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_./:@%+=,", c)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// unavailable is a measurement whose evidence is missing from the log.
func unavailable(name, unit, reason string) Measurement {
	return Measurement{Name: name, Unit: unit, Basis: Unavailable, Reason: reason}
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func evidence(ref logref.Ref, detail string) EvidenceItem {
	item := EvidenceItem{Log: ref.Log, Line: ref.Line, Record: ref.Record, Detail: capRunes(detail, maxDetail)}
	if !ref.Timestamp.IsZero() {
		item.Timestamp = formatTime(ref.Timestamp)
	}
	return item
}

// capRunes cuts text to limit runes and ends a cut value in "…".
func capRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit-1]) + "…"
}

func coverage(s *Session) Coverage {
	c := Coverage{RecordsRead: s.RecordsRead, RecordsSkipped: s.RecordsSkipped}
	if s.First != nil {
		c.FirstEventAt = formatTime(s.First.Timestamp)
		c.LastEventAt = formatTime(s.Last.Timestamp)
	}
	if k := s.Cutoff; k != nil {
		c.Cutoff = &CoverageCutoff{TurnID: k.TurnID, At: formatTime(k.Timestamp), Log: k.Log, Line: k.Line}
	}
	if s.OwnWorkUnavailableReason != "" {
		c.TurnsReason = s.OwnWorkUnavailableReason
		return c
	}
	var started, completed, interrupted, without, injected int
	for _, t := range s.Turns {
		if t.Injected {
			injected++
			continue
		}
		switch {
		case t.Completed != nil:
			completed++
		case t.Aborted != nil:
			interrupted++
		default:
			without++
		}
		if t.Started != nil {
			started++
		}
	}
	c.TurnsStarted, c.TurnsCompleted, c.TurnsInterrupted = &started, &completed, &interrupted
	c.TurnsWithoutOutcome, c.InjectedTurns = &without, &injected
	return c
}

func elapsedSpan(s *Session) Finding {
	f := Finding{ID: "elapsed-span", Title: "Elapsed span"}
	if s.First == nil {
		f.Summary = "No timestamped records."
		if noEarlierTurns(s) {
			f.Summary = noEarlierTurnsSummary
		}
		f.Measurements = []Measurement{unavailable("elapsed_ms", "ms", "no timestamped records")}
		return f
	}
	d := s.Last.Timestamp.Sub(s.First.Timestamp)
	f.Summary = "First to last recorded event, including gaps between turns: " + d.String() + "."
	f.Measurements = []Measurement{{Name: "elapsed_ms", Value: d.Milliseconds(), Unit: "ms", Basis: Derived}}
	f.evidence = []EvidenceItem{
		evidence(*s.First, "first recorded event"),
		evidence(*s.Last, "last recorded event"),
	}
	if ext := extendingInjected(s.Turns); len(ext) > 0 {
		names := make([]string, len(ext))
		for i, t := range ext {
			names[i] = fmt.Sprintf("%s (line %d)", t.ID, t.Started.Line)
			f.evidence = append(f.evidence, evidence(*t.Started, "injected turn "+t.ID+" started; it extends the span"))
		}
		f.Summary += " Injected turns extend it: " + strings.Join(names, ", ") + "."
		sort.SliceStable(f.evidence, func(i, j int) bool { return f.evidence[i].Line < f.evidence[j].Line })
	}
	if noEarlierTurns(s) {
		f.Summary = noEarlierTurnsSummary
	}
	return f
}

const noEarlierTurnsSummary = "No earlier turns to analyze."

// noEarlierTurns reports whether a current-conversation analysis establishes
// that no developer or injected turn started before its cutoff. Records
// before the first prompt can still give the span a measurement.
func noEarlierTurns(s *Session) bool {
	return s.Cutoff != nil && s.OwnWorkUnavailableReason == "" && len(s.Turns) == 0
}

// extendingInjected returns the injected turns that start before the first
// developer turn or after the last one starts, so their records lie outside
// developer work and stretch the elapsed span.
func extendingInjected(turns []*Turn) []*Turn {
	first, last := -1, -1
	for i, t := range turns {
		if !t.Injected {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	var out []*Turn
	for i, t := range turns {
		if t.Injected && t.Started != nil && (first < 0 || i < first || i > last) {
			out = append(out, t)
		}
	}
	return out
}

func turnTiming(s *Session) Finding {
	f := Finding{ID: "turn-timing", Title: "Turn timing"}
	turnsUnavailable := func(reason string, timed Measurement) Finding {
		f.Summary = "Turn durations are unavailable."
		f.Measurements = []Measurement{
			timed,
			unavailable("total_turn_duration_ms", "ms", reason),
			unavailable("longest_turn_duration_ms", "ms", reason),
			unavailable("longest_turn_id", "", reason),
		}
		return f
	}
	if r := s.OwnWorkUnavailableReason; r != "" {
		return turnsUnavailable(r, unavailable("timed_turns", "turns", r))
	}
	var total int64
	var timed int
	var longest *Turn
	for _, t := range s.Turns {
		if t.Completed == nil || t.DurationMS == nil {
			continue
		}
		timed++
		total += *t.DurationMS
		if longest == nil || *t.DurationMS > *longest.DurationMS {
			longest = t
		}
		duration := formatMS(*t.DurationMS)
		if t.DurationBasis == Derived {
			f.evidence = append(f.evidence,
				evidence(*t.Started, fmt.Sprintf("turn %s started; start of derived duration", t.ID)),
				evidence(*t.Completed, fmt.Sprintf("turn %s completed at the final end_turn response record; derived duration %s since turn start", t.ID, duration)),
			)
		} else {
			f.evidence = append(f.evidence, evidence(*t.Completed,
				fmt.Sprintf("turn %s completed; recorded duration %s", t.ID, duration)))
		}
	}
	if timed == 0 {
		return turnsUnavailable("no completed turn has an available duration",
			Measurement{Name: "timed_turns", Value: 0, Unit: "turns", Basis: Derived})
	}
	f.Summary = fmt.Sprintf("%d completed turns took %s in total; the longest, %s, took %s.",
		timed, formatMS(total), longest.ID, formatMS(*longest.DurationMS))
	f.Measurements = []Measurement{
		{Name: "timed_turns", Value: timed, Unit: "turns", Basis: Derived},
		{Name: "total_turn_duration_ms", Value: total, Unit: "ms", Basis: Derived},
		{Name: "longest_turn_duration_ms", Value: *longest.DurationMS, Unit: "ms", Basis: longest.DurationBasis},
		{Name: "longest_turn_id", Value: longest.ID, Unit: "", Basis: Recorded},
	}
	return f
}

func withSnapshotTiming(s *Session, f Finding) Finding {
	snapshot := s.CostSnapshot
	var reason string
	switch {
	case s.Agent == "codex":
		reason = "Codex logs record no session API or tool timing totals"
	case snapshot == nil:
		reason = "no covered Claude Code main-log cost-state snapshot"
	default:
		reason = snapshot.ProcessStartReason
	}
	if reason != "" {
		for _, name := range []string{"model_time_ms", "tool_time_ms", "model_retry_time_ms"} {
			f.Measurements = append(f.Measurements, unavailable(name, "ms", reason))
		}
		return f
	}

	retry := snapshot.API
	switch {
	case retry.Reason != "":
	case snapshot.APIWithoutRetries.Reason != "":
		retry.Reason = snapshot.APIWithoutRetries.Reason
	case snapshot.APIWithoutRetries.MS > retry.MS:
		retry.Reason = "latest cost-state reports API time without retries greater than total API time"
	default:
		retry.MS -= snapshot.APIWithoutRetries.MS
	}

	var supported []string
	for _, timing := range []struct {
		name     string
		duration SnapshotDuration
		basis    Basis
	}{
		{"model_time_ms", snapshot.API, Recorded},
		{"tool_time_ms", snapshot.Tool, Recorded},
		{"model_retry_time_ms", retry, Derived},
	} {
		if timing.duration.Reason != "" {
			f.Measurements = append(f.Measurements, unavailable(timing.name, "ms", timing.duration.Reason))
			continue
		}
		f.Measurements = append(f.Measurements, Measurement{
			Name: timing.name, Value: timing.duration.MS, Unit: "ms", Basis: timing.basis,
		})
		supported = append(supported, timing.name)
	}
	if len(supported) > 0 {
		f.evidence = append(f.evidence, evidence(snapshot.Ref, "snapshot timing supports "+strings.Join(supported, ", ")))
	}
	return f
}

func formatMS(v int64) string { return (time.Duration(v) * time.Millisecond).String() }

// accounted states an accounting value as a measurement.
func accounted(name, unit string, v accounting.Value) Measurement {
	if v.Basis == accounting.Unavailable {
		return unavailable(name, unit, v.Reason)
	}
	return Measurement{Name: name, Value: v.N, Unit: unit, Basis: Basis(v.Basis)}
}

func tokenUsage(s *Session) Finding {
	// Limited evidence keeps the largest responses and the running totals used.
	f := Finding{ID: "token-usage", Title: "Token usage", ranked: true}
	acct := s.Accounting.build()
	session, main, runs := acct.Totals(accounting.Session()), acct.Totals(accounting.MainThread()), acct.Totals(accounting.AllRuns())
	perCall := acct.PerCallTotals(accounting.Session())
	runCount := accounting.Value{N: int64(len(s.SubagentRuns)), Basis: accounting.Derived}
	if reason := s.Accounting.runsUnavailableReason(); reason != "" {
		runCount = accounting.Value{Basis: accounting.Unavailable, Reason: reason}
	}
	f.Measurements = []Measurement{
		accounted("input_tokens", "tokens", session.Input),
		accounted("uncached_input_tokens", "tokens", session.UncachedInput),
		accounted("cached_input_tokens", "tokens", session.CachedInput),
		accounted("cache_write_input_tokens", "tokens", session.CacheWriteInput),
		accounted("output_tokens", "tokens", session.Output),
		accounted("reasoning_output_tokens", "tokens", session.ReasoningOutput),
		accounted("total_tokens", "tokens", session.Total),
		accounted("responses", "responses", session.Responses),
		accounted("model_calls", "calls", session.ModelCalls),
		accounted("per_response_total_tokens", "tokens", perCall.Total),
		accounted("subagent_runs", "runs", runCount),
		accounted("subagent_total_tokens", "tokens", runs.Total),
		accounted("main_thread_total_tokens", "tokens", main.Total),
	}
	if r := s.OwnWorkUnavailableReason; r != "" {
		f.Summary = "Token usage is unavailable: " + r + "."
		for i, m := range f.Measurements {
			f.Measurements[i] = unavailable(m.Name, m.Unit, r)
		}
		return f
	}

	var usedRunningTotal bool
	f.evidence, usedRunningTotal = tokenEvidence(s, acct, session.Sources)

	total := session.Total
	switch {
	case total.Basis == accounting.Unavailable:
		f.Summary = "The session token total is unavailable: " + total.Reason + "."
		if main.Total.Basis != accounting.Unavailable {
			f.Summary += fmt.Sprintf(" The main thread used %d tokens.", main.Total.N)
		}
		return f
	case total.Basis == accounting.Recorded:
		f.Summary = fmt.Sprintf("%d tokens reported (%d input, %d cached input, %d output).",
			total.N, session.Input.N, session.CachedInput.N, session.Output.N)
		if perCall.Total.Basis != accounting.Unavailable && perCall.Total.N != total.N {
			f.Summary += fmt.Sprintf(" Per-response records sum to %d tokens, which differs from the cumulative total.", perCall.Total.N)
		}
	case usedRunningTotal:
		f.Summary = fmt.Sprintf("%d tokens across the session.", total.N)
	case session.ModelCalls.N == 0:
		f.Summary = "The session logs show no model call."
	default:
		f.Summary = fmt.Sprintf("%d tokens summed from %d per-response records; no cumulative total was used.",
			total.N, session.Responses.N)
	}
	if len(s.SubagentRuns) > 0 {
		f.Summary += fmt.Sprintf(" %d of them came from %d subagent runs.", runs.Total.N, len(s.SubagentRuns))
	}
	return f
}

// tokenEvidence lists each distinct call with usage, then each running total
// accounting used, which limiting always keeps, and reports whether it used
// any. distinct holds the refs of the calls the session totals count.
func tokenEvidence(s *Session, acct *accounting.Accounting, distinct []logref.Ref) (items []EvidenceItem, usedRunningTotal bool) {
	counted := make(map[logref.Ref]bool, len(distinct))
	for _, ref := range distinct {
		counted[ref] = true
	}
	for _, c := range s.Accounting.Calls {
		if !counted[c.Ref] || !reportsUsage(c.Usage) {
			continue
		}
		name := "response without an id"
		if c.ID != "" {
			name = "response " + c.ID
		}
		total := c.Usage.Total.Value()
		detail := fmt.Sprintf("%s reported %d tokens", name, total.N)
		if total.Basis == accounting.Unavailable {
			detail = fmt.Sprintf("%s has no token total: %s", name, total.Reason)
		}
		if c.Run != nil {
			detail = runLabel(c.Run) + ": " + detail
		}
		item := evidence(c.Ref, detail)
		item.weight = total.N
		items = append(items, item)
	}

	sortByLog(s, items)

	// Only a running total accounting accepted makes a log's total recorded.
	pin := func(c accounting.Cumulative, log accounting.Scope, label string) {
		total := acct.Totals(log).Total
		if total.Basis != accounting.Recorded {
			return
		}
		item := evidence(c.Ref, fmt.Sprintf("%slatest cumulative total: %d tokens", label, total.N))
		item.weight = math.MaxInt64
		items, usedRunningTotal = append(items, item), true
	}
	if c := s.Accounting.Cumulative; c != nil {
		pin(*c, accounting.MainThread(), "")
	}
	for _, run := range s.SubagentRuns {
		key := accounting.RunKey(run.ID)
		for _, c := range s.Accounting.RunCumulatives {
			if c.Scope == accounting.RunLog(key) {
				pin(c, accounting.Run(key), runLabel(run)+": ")
			}
		}
	}
	return items, usedRunningTotal
}

// reportsUsage reports whether a call's log states any of its usage fields.
func reportsUsage(u accounting.Usage) bool {
	for _, a := range []accounting.Amount{u.Input, u.UncachedInput, u.CachedInput, u.CacheWriteInput, u.Output, u.ReasoningOutput, u.Total} {
		if a.Value().Basis != accounting.Unavailable {
			return true
		}
	}
	return false
}

// sortByLog orders items by the session's logs, then by line.
func sortByLog(s *Session, items []EvidenceItem) {
	slices.SortStableFunc(items, func(a, b EvidenceItem) int {
		if a.Log == b.Log {
			return cmp.Compare(a.Line, b.Line)
		}
		return cmp.Compare(slices.Index(s.Logs, a.Log), slices.Index(s.Logs, b.Log))
	})
}

// runLabel identifies a run, its recorded source, and its spawn attribution.
func runLabel(r *SubagentRun) string {
	label := "subagent run " + r.ID
	if r.Source != "" {
		label += " (" + r.Source + ")"
	}
	if r.CallID == "" && r.ReviewedTurnID != "" {
		return fmt.Sprintf("%s, no spawning call, attributed to turn %s by its task_started root_turn_id and turn_attribution.parent_turn_id",
			label, r.ReviewedTurnID)
	}
	if r.CallID == "" {
		return fmt.Sprintf("%s, spawning call unknown (%s)", label, r.UnlinkedReason)
	}
	tool := r.SpawnTool
	if tool == "" {
		tool = "Agent"
	}
	spawn := fmt.Sprintf("%s, spawned by %s call %s", label, tool, r.CallID)
	switch {
	case r.Turn != nil:
		return spawn + " in turn " + r.Turn.ID
	case r.SpawnTool == "":
		return spawn + " before any turn"
	default:
		return spawn + ", spawning turn unknown"
	}
}

func toolActivity(s *Session) Finding {
	f := Finding{ID: "tool-activity", Title: "Tool activity"}
	if r := s.toolActivityUnavailableReason(); r != "" {
		f.Summary = "Tool activity is unavailable: " + r + "."
		f.Measurements = []Measurement{
			unavailable("tool_calls", "calls", r),
			unavailable("failed_tool_items", "items", r),
			unavailable("subagent_tool_calls", "calls", r),
		}
		return f
	}
	subagentCalls := 0
	counts := map[string]int{}
	for _, c := range s.ToolCalls {
		counts[c.Name]++
		if c.Run != nil {
			subagentCalls++
		}
		f.evidence = append(f.evidence, evidence(c.Ref, "call to "+c.Name))
	}
	failed := 0
	for _, o := range s.ToolOutcomes {
		if o.Failed && !o.FromOutput {
			failed++
			detail := o.Detail
			if detail == "" {
				detail = o.Kind + " recorded status failed"
			}
			f.evidence = append(f.evidence, evidence(o.Ref, detail))
		}
	}
	sort.SliceStable(f.evidence, func(i, j int) bool { return f.evidence[i].Line < f.evidence[j].Line })

	names := byCount(counts)

	f.Measurements = []Measurement{{Name: "tool_calls", Value: len(s.ToolCalls), Unit: "calls", Basis: Derived}}
	for _, n := range names {
		f.Measurements = append(f.Measurements, Measurement{Name: "calls:" + n, Value: counts[n], Unit: "calls", Basis: Derived})
	}
	f.Measurements = append(f.Measurements, Measurement{Name: "failed_tool_items", Value: failed, Unit: "items", Basis: Derived})

	f.Measurements = append(f.Measurements, Measurement{Name: "subagent_tool_calls", Value: subagentCalls, Unit: "calls", Basis: Derived})

	if len(s.ToolCalls) == 0 {
		f.Summary = "No tool calls recorded."
	} else {
		f.Summary = fmt.Sprintf("%d tool calls across %d tools; %d tool items recorded a failed status.",
			len(s.ToolCalls), len(names), failed)
	}
	return f
}

func costEstimate(s *Session) Finding {
	f := Finding{ID: "cost-estimate", Title: "Source-reported cost estimate"}
	reason := s.CostUnavailableReason
	if c := s.CostSnapshot; c != nil {
		if c.UnavailableReason == "" {
			f.Summary = fmt.Sprintf("About $%.4f, recorded in the latest cost snapshot.", c.USD)
			f.Measurements = []Measurement{{Name: "source_reported_cost_usd", Value: c.USD, Unit: "usd", Basis: Recorded}}
			f.evidence = []EvidenceItem{evidence(c.Ref, fmt.Sprintf("source-reported cost estimate $%g", c.USD))}
			return f
		}
		reason = c.UnavailableReason
		f.evidence = []EvidenceItem{evidence(c.Ref, reason)}
	}
	if reason != "" || len(s.Costs) == 0 {
		if reason == "" {
			reason = "no cost estimate recorded"
		}
		f.Summary = "Unavailable: " + reason + "."
		f.Measurements = []Measurement{unavailable("source_reported_cost_usd", "usd", reason)}
		return f
	}
	var total float64
	for _, c := range s.Costs {
		total += c.USD
		f.evidence = append(f.evidence, evidence(c.Ref, fmt.Sprintf("source-reported cost estimate $%g", c.USD)))
	}
	// Round away float noise from summing; sources report far coarser values.
	total = math.Round(total*1e9) / 1e9
	f.Summary = fmt.Sprintf("About $%.4f, summed from %d source-reported cost estimates.", total, len(s.Costs))
	f.Measurements = []Measurement{{Name: "source_reported_cost_usd", Value: total, Unit: "usd", Basis: Derived}}
	return f
}
