// Package codex reads Codex rollout logs (JSON Lines) into an analysis.Session.
package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logfile"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

const costUnavailable = "Codex logs record no cost estimate"

type envelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Ordinal   *int64          `json:"ordinal"`
	Payload   json.RawMessage `json:"payload"`
}

type payload struct {
	Type string `json:"type"`

	// session_meta
	ID             string          `json:"id"`
	CWD            string          `json:"cwd"`
	CLIVersion     string          `json:"cli_version"`
	Source         json.RawMessage `json:"source"`
	SessionID      string          `json:"session_id"`
	ParentThreadID string          `json:"parent_thread_id"`
	ForkedFromID   string          `json:"forked_from_id"`
	ThreadSource   string          `json:"thread_source"`
	// HistoryStart is the ordinal of the first record of the thread's own
	// work; the records before it replay inherited history.
	HistoryStart *int64 `json:"subagent_history_start_ordinal"`

	// task_started, task_complete, turn_aborted
	TurnID     string `json:"turn_id"`
	DurationMS *int64 `json:"duration_ms"`
	// RootTurnID and TurnAttribution name the turn a review thread reviewed.
	RootTurnID      string           `json:"root_turn_id"`
	TurnAttribution *turnAttribution `json:"turn_attribution"`

	// token_usage_record
	ResponseID       string      `json:"response_id"`
	Usage            *tokenUsage `json:"usage"`
	ThreadTokenUsage *tokenUsage `json:"thread_token_usage"`
	Info             *tokenInfo  `json:"info"`

	// response_item tool calls and their outputs, and item_completed
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	Output    json.RawMessage `json:"output"`
	Item      *item           `json:"item"`
}

type turnAttribution struct {
	ParentTurnID string `json:"parent_turn_id"`
}

type tokenInfo struct {
	TotalTokenUsage *tokenUsage `json:"total_token_usage"`
}

type tokenUsage struct {
	InputTokens           int64  `json:"input_tokens"`
	CachedInputTokens     int64  `json:"cached_input_tokens"`
	CacheWriteInputTokens *int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64  `json:"output_tokens"`
	ReasoningOutputTokens int64  `json:"reasoning_output_tokens"`
	TotalTokens           int64  `json:"total_tokens"`
}

func (u tokenUsage) toAnalysis() analysis.TokenUsage {
	usage := analysis.TokenUsage{
		Input:             u.InputTokens,
		CachedInput:       u.CachedInputTokens,
		CacheWriteMissing: u.CacheWriteInputTokens == nil,
		Output:            u.OutputTokens,
		ReasoningOutput:   u.ReasoningOutputTokens,
		Total:             u.TotalTokens,
	}
	if u.CacheWriteInputTokens != nil {
		usage.CacheWriteInput = *u.CacheWriteInputTokens
		usage.UncachedInput = usage.Input - usage.CachedInput - usage.CacheWriteInput
	}
	return usage
}

type item struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

// Recognizes reports whether line is a Codex rollout record: a JSON object
// with a type and a payload.
func Recognizes(line []byte) bool {
	var env envelope
	return json.Unmarshal(line, &env) == nil && env.Type != "" && env.Payload != nil
}

// toolCallTypes are response items that record a tool invocation.
var toolCallTypes = map[string]bool{
	"function_call":    true,
	"custom_tool_call": true,
	"local_shell_call": true,
	"web_search_call":  true,
}

// toolOutputTypes are response items that record a tool call's output.
var toolOutputTypes = map[string]bool{
	"function_call_output":    true,
	"custom_tool_call_output": true,
}

var exitCodePattern = regexp.MustCompile(`(?m)^Process exited with code (-?\d+)\s*$`)

func (p payload) inputSummary(name string) string {
	var input string
	switch p.Type {
	case "function_call":
		var arguments string
		var command struct {
			Cmd string `json:"cmd"`
		}
		if json.Unmarshal(p.Arguments, &arguments) == nil && json.Unmarshal([]byte(arguments), &command) == nil {
			input = command.Cmd
		}
	case "custom_tool_call":
		if json.Unmarshal(p.Input, &input) != nil {
			input = ""
		}
	}
	if line := firstNonblankLine(input); line != "" {
		return line
	}
	return name
}

func firstNonblankLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

var (
	// wallTimeHeader is the first output item of an exec call.
	wallTimeHeader = regexp.MustCompile(`\AScript (?:completed|failed)\r?\nWall time (\d+(?:\.\d+)?) seconds\r?\nOutput:`)
	// legacyWallTime is a header line of older outputs.
	legacyWallTime = regexp.MustCompile(`(?m)^Wall time: (\d+(?:\.\d+)?) seconds\r?$`)
)

// outputOutcome reads a call's output, a string or a list of text items: its
// size, its recorded wall time, and any failure signal with its diagnostics.
// An output in neither form yields no outcome.
func (p payload) outputOutcome(ref logref.Ref) (analysis.ToolOutcome, bool) {
	// text joins every item's text for failure signals; sized joins the
	// input_text items the size counts.
	var text, sized, first string
	if json.Unmarshal(p.Output, &text) == nil {
		sized, first = text, text
	} else {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(p.Output, &parts) != nil {
			return analysis.ToolOutcome{}, false
		}
		var all, inputText strings.Builder
		for i, part := range parts {
			if i == 0 {
				first = part.Text
			}
			all.WriteString(part.Text)
			if part.Type == "input_text" {
				inputText.WriteString(part.Text)
			}
		}
		text, sized = all.String(), inputText.String()
	}

	o := analysis.ToolOutcome{
		Ref: ref, Kind: p.Type, CallID: p.CallID, FromOutput: true,
		ResultChars: int64(utf8.RuneCountInString(sized)),
		DurationMS:  wallTimeMS(first, text),
	}
	header, body, hasBody := strings.Cut(text, "\nOutput:")
	if m := exitCodePattern.FindStringSubmatch(header); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			o.ExitCode = &n
		}
	}
	firstLine, _, _ := strings.Cut(header, "\n")
	signal := "Script failed"
	if strings.TrimSuffix(firstLine, "\r") != signal {
		if o.ExitCode == nil || *o.ExitCode == 0 {
			o.ExitCode = nil
			return o, true
		}
		signal = fmt.Sprintf("Process exited with code %d", *o.ExitCode)
	}
	o.Failed = true
	o.Detail = fmt.Sprintf("%s %s reported %s", p.Type, p.CallID, signal)
	o.Error = firstNonblankLine(body)
	o.OutputEmpty = hasBody && o.Error == ""
	return o, true
}

// wallTimeMS reads the wall time an output records: the exec header that
// opens its first item, else a legacy header line before Output:.
func wallTimeMS(first, text string) *int64 {
	m := wallTimeHeader.FindStringSubmatch(first)
	if m == nil {
		header, _, _ := strings.Cut(text, "\nOutput:")
		m = legacyWallTime.FindStringSubmatch(header)
	}
	if m == nil {
		return nil
	}
	seconds, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	ms := int64(math.Round(seconds * 1000))
	return &ms
}

// Read parses one Codex rollout log. Records that cannot be parsed are
// counted as skipped rather than failing the read.
func Read(path string) (*analysis.Session, error) {
	return ReadBefore(path, 0)
}

// ReadBefore parses the records before line before, or every record when
// before is 0. A log with no records before that line reads as an empty
// session. Records before the fork point are inherited history: they are
// neither read nor skipped, and only the first session_meta among them
// supplies identity.
func ReadBefore(path string, before int) (*analysis.Session, error) {
	return read(path, before, nil)
}

// Non-nil records also collect attribution for thread attachment.
func read(path string, before int, records *threadRecords) (*analysis.Session, error) {
	start, unmatched, err := forkPoint(path)
	if err != nil {
		return nil, err
	}
	f, err := logfile.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	s := &analysis.Session{
		Agent:                    "codex",
		Logs:                     []string{path},
		CostUnavailableReason:    costUnavailable,
		ToolResultsLinked:        true,
		TracksObservedActivity:   true,
		DenialsUnavailableReason: "Codex logs record no permission denial signal",
	}
	if unmatched != nil {
		s.OwnWorkUnavailableReason = fmt.Sprintf(
			"subagent_history_start_ordinal %d matches no record's ordinal, so inherited history cannot be separated from this thread's own work",
			*unmatched)
	}
	// current is the turn in progress; open holds its calls that have no
	// output yet.
	var current *analysis.Turn
	// Activity stays open after the turn's outcome until the next start.
	var activity *analysis.Turn
	open := map[string]bool{}
	turns := map[string]*analysis.Turn{}
	turn := func(id string) *analysis.Turn {
		t, ok := turns[id]
		if !ok {
			t = &analysis.Turn{ID: id}
			turns[id] = t
			s.Turns = append(s.Turns, t)
		}
		return t
	}
	startCounts := map[string]int{}
	responses := responseUsageReader{byID: map[string]*responseUsage{}}
	// unissued holds the calls with no output yet that await the next
	// token_usage_record, which names the response that issued them.
	var unissued []int
	usageRecords := 0
	// Only the first session_meta describes this log; a fork repeats its
	// parent's after it.
	seenMeta := false
	// marked and forked say whether the first session_meta records a history
	// marker and a forked_from_id.
	var marked, forked bool
	line := 0
	// skipped holds the log's skipped records as coverage gaps.
	var skipped []analysis.AccountedGap
	skip := func(why string) {
		s.RecordsSkipped++
		skipped = append(skipped, skippedGap(path, line, why))
	}
	identify := func(p payload) {
		if !seenMeta {
			seenMeta = true
			marked, forked = p.HistoryStart != nil, p.ForkedFromID != ""
			s.ID, s.CWD, s.AgentVersion = p.ID, p.CWD, p.CLIVersion
			s.Thread = isThread(p.Source)
			if s.Thread && p.ForkedFromID != "" && p.HistoryStart == nil {
				s.OwnWorkUnavailableReason = "forked thread has no subagent_history_start_ordinal"
			}
		}
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<30)
	for sc.Scan() {
		line++
		if before > 0 && line >= before {
			break
		}
		if len(sc.Bytes()) == 0 {
			continue
		}
		var env envelope
		var p payload
		parsed := json.Unmarshal(sc.Bytes(), &env) == nil && json.Unmarshal(env.Payload, &p) == nil
		if line < start {
			if parsed && env.Type == "session_meta" {
				identify(p)
			}
			continue
		}
		if !parsed {
			skip("is not a readable record")
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, env.Timestamp)
		if err != nil {
			skip("has no readable timestamp")
			continue
		}
		s.RecordsRead++
		record := env.Type
		if p.Type != "" {
			record += ":" + p.Type
		}
		ref := logref.Ref{Log: path, Line: line, Timestamp: ts, Record: record}
		if s.First == nil || ts.Before(s.First.Timestamp) {
			s.First = refPtr(ref)
		}
		if s.Last == nil || !ts.Before(s.Last.Timestamp) {
			s.Last = refPtr(ref)
		}

		if env.Type == "event_msg" && p.Type == "task_started" {
			startCounts[p.TurnID]++
			current = turn(p.TurnID)
			current.Started = refPtr(ref)
			current.ActivityEnd = nil
			activity = current
			clear(open)
			if records != nil {
				records.starts = append(records.starts, startRecord{ref, p})
			}
			continue
		}
		if activity != nil {
			activity.ActivityEnd = refPtr(ref)
		}

		switch env.Type {
		case "session_meta":
			identify(p)
		case "token_usage_record":
			usageRecords++
			for _, i := range unissued {
				s.ToolCalls[i].ResponseID = p.ResponseID
			}
			unissued = unissued[:0]
			responses.record(p, ref, activity)
			if p.ThreadTokenUsage != nil {
				recordCumulative(s, ref, *p.ThreadTokenUsage)
			}
		case "event_msg":
			switch p.Type {
			case "task_complete":
				t := turn(p.TurnID)
				t.Completed = refPtr(ref)
				t.DurationMS = p.DurationMS
				t.DurationBasis = analysis.Recorded
				current = nil
				clear(open)
			case "turn_aborted":
				turn(p.TurnID).Aborted = refPtr(ref)
				current = nil
				clear(open)
			case "token_count":
				if p.Info != nil && p.Info.TotalTokenUsage != nil {
					recordCumulative(s, ref, *p.Info.TotalTokenUsage)
				}
			case "item_completed":
				if p.Item != nil && p.Item.Status != "" {
					o := analysis.ToolOutcome{Ref: ref, Kind: p.Item.Type, Failed: p.Item.Status == "failed", StatusOnly: true}
					// Items carry no call_id. A failed item links to the
					// call awaiting its output in the item's turn.
					inTurn := p.TurnID == "" || (current != nil && p.TurnID == current.ID)
					if o.Failed && inTurn && len(open) == 1 {
						for id := range open {
							o.CallID = id
						}
					}
					s.ToolOutcomes = append(s.ToolOutcomes, o)
				}
			}
		case "response_item":
			if records != nil {
				records.spawns.record(p, ref, current)
			}
			if toolCallTypes[p.Type] {
				name := p.Name
				if name == "" {
					name = p.Type
				}
				s.ToolCalls = append(s.ToolCalls, analysis.ToolCall{Ref: ref, Name: name, ID: p.CallID, Turn: current, Input: p.inputSummary(name)})
				if p.CallID != "" {
					open[p.CallID] = true
					unissued = append(unissued, len(s.ToolCalls)-1)
				}
			}
			if toolOutputTypes[p.Type] {
				delete(open, p.CallID)
				// An output before the next usage record leaves its call
				// without an issuing response.
				unissued = slices.DeleteFunc(unissued, func(i int) bool { return s.ToolCalls[i].ID == p.CallID })
				if outcome, ok := p.outputOutcome(ref); ok {
					s.ToolOutcomes = append(s.ToolOutcomes, outcome)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if s.RecordsRead == 0 && before == 0 {
		return nil, fmt.Errorf("%s contains no Codex log records", path)
	}
	if len(s.ToolCalls) > 0 && usageRecords == 0 {
		s.CallResponsesUnavailableReason = fmt.Sprintf("%s records tool calls but no token_usage_record, so no call has an issuing response", path)
	}
	if s.Thread && s.RecordsSkipped > 0 {
		s.ToolActivityUnavailableReason = fmt.Sprintf("%d records could not be read", s.RecordsSkipped)
	}
	for _, response := range responses.ordered {
		s.Responses = append(s.Responses, response.resolve(turns, startCounts, s.OwnWorkUnavailableReason))
	}
	for _, response := range responses.models {
		s.MainThreadResponses = append(s.MainThreadResponses, response.modelResponse(turns, startCounts, s.OwnWorkUnavailableReason))
	}
	s.Accounting = accountingInput(s, responses.models, skipped, logHistory{marked: marked, forked: forked})
	return s, nil
}

// forkPoint returns the line of the record whose ordinal equals the
// subagent_history_start_ordinal the first session_meta records, or 0 when
// that session_meta records none. When no record carries that ordinal it
// returns 0 and the unmatched marker.
func forkPoint(path string) (line int, unmatched *int64, err error) {
	f, err := logfile.Open(path)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()

	var marker *int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<30)
	for line := 1; sc.Scan(); line++ {
		var env envelope
		if json.Unmarshal(sc.Bytes(), &env) != nil {
			continue
		}
		if marker == nil {
			if env.Type != "session_meta" {
				continue
			}
			var p payload
			if json.Unmarshal(env.Payload, &p) != nil || p.HistoryStart == nil {
				return 0, nil, nil
			}
			marker = p.HistoryStart
		}
		if env.Ordinal != nil && *env.Ordinal == *marker {
			return line, nil, nil
		}
	}
	if err := sc.Err(); err != nil {
		return 0, nil, fmt.Errorf("read %s: %w", path, err)
	}
	return 0, marker, nil
}

// isThread reports a session_meta source naming a thread Codex started on
// another session's behalf: an object with a subagent key. A string or absent
// source is a main session.
func isThread(source json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(source, &obj) != nil {
		return false
	}
	_, ok := obj["subagent"]
	return ok
}

func refPtr(r logref.Ref) *logref.Ref { return &r }

// recordCumulative keeps the highest running total. Cumulative counts only
// grow, and token_count events can repeat, so they are never summed.
func recordCumulative(s *analysis.Session, ref logref.Ref, u tokenUsage) {
	if s.Cumulative != nil && u.TotalTokens < s.Cumulative.Usage.Total {
		return
	}
	s.Cumulative = &analysis.UsageRecord{Ref: ref, Usage: u.toAnalysis()}
}
