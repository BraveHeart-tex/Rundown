// Package codex reads Codex rollout logs (JSON Lines) into an analysis.Session.
package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
)

const costUnavailable = "Codex logs record no cost estimate"

type envelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type payload struct {
	Type string `json:"type"`

	// session_meta
	ID         string `json:"id"`
	CWD        string `json:"cwd"`
	CLIVersion string `json:"cli_version"`

	// task_started, task_complete, turn_aborted
	TurnID     string `json:"turn_id"`
	DurationMS *int64 `json:"duration_ms"`

	// token_usage_record
	ResponseID       string      `json:"response_id"`
	Usage            *tokenUsage `json:"usage"`
	ThreadTokenUsage *tokenUsage `json:"thread_token_usage"`
	Info             *tokenInfo  `json:"info"`

	// response_item tool calls and item_completed
	Name string `json:"name"`
	Item *item  `json:"item"`
}

type tokenInfo struct {
	TotalTokenUsage *tokenUsage `json:"total_token_usage"`
}

type tokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

func (u tokenUsage) toAnalysis() analysis.TokenUsage {
	return analysis.TokenUsage{
		Input:           u.InputTokens,
		CachedInput:     u.CachedInputTokens,
		Output:          u.OutputTokens,
		ReasoningOutput: u.ReasoningOutputTokens,
		Total:           u.TotalTokens,
	}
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

// Read parses one Codex rollout log. Records that cannot be parsed are
// counted as skipped rather than failing the read.
func Read(path string) (*analysis.Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	s := &analysis.Session{
		Agent:                 "codex",
		Logs:                  []string{path},
		CostUnavailableReason: costUnavailable,
	}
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
	seenResponses := map[string]bool{}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<30)
	line := 0
	for sc.Scan() {
		line++
		if len(sc.Bytes()) == 0 {
			continue
		}
		var env envelope
		var p payload
		if json.Unmarshal(sc.Bytes(), &env) != nil || json.Unmarshal(env.Payload, &p) != nil {
			s.RecordsSkipped++
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, env.Timestamp)
		if err != nil {
			s.RecordsSkipped++
			continue
		}
		s.RecordsRead++
		record := env.Type
		if p.Type != "" {
			record += ":" + p.Type
		}
		ref := analysis.Ref{Log: path, Line: line, Timestamp: ts, Record: record}
		if s.First == nil || ts.Before(s.First.Timestamp) {
			s.First = refPtr(ref)
		}
		if s.Last == nil || !ts.Before(s.Last.Timestamp) {
			s.Last = refPtr(ref)
		}

		switch env.Type {
		case "session_meta":
			if s.ID == "" {
				s.ID, s.CWD, s.AgentVersion = p.ID, p.CWD, p.CLIVersion
			}
		case "token_usage_record":
			// One record per model response: usage is that response's
			// counts, thread_token_usage the session's running total.
			if p.Usage != nil && !seenResponses[p.ResponseID] {
				if p.ResponseID != "" {
					seenResponses[p.ResponseID] = true
				}
				s.Responses = append(s.Responses, analysis.UsageRecord{Ref: ref, ResponseID: p.ResponseID, Usage: p.Usage.toAnalysis()})
			}
			if p.ThreadTokenUsage != nil {
				recordCumulative(s, ref, *p.ThreadTokenUsage)
			}
		case "event_msg":
			switch p.Type {
			case "task_started":
				turn(p.TurnID).Started = refPtr(ref)
			case "task_complete":
				t := turn(p.TurnID)
				t.Completed = refPtr(ref)
				t.DurationMS = p.DurationMS
			case "turn_aborted":
				turn(p.TurnID).Aborted = refPtr(ref)
			case "token_count":
				if p.Info != nil && p.Info.TotalTokenUsage != nil {
					recordCumulative(s, ref, *p.Info.TotalTokenUsage)
				}
			case "item_completed":
				if p.Item != nil && p.Item.Status != "" {
					s.ToolOutcomes = append(s.ToolOutcomes, analysis.ToolOutcome{Ref: ref, Kind: p.Item.Type, Failed: p.Item.Status == "failed"})
				}
			}
		case "response_item":
			if toolCallTypes[p.Type] {
				name := p.Name
				if name == "" {
					name = p.Type
				}
				s.ToolCalls = append(s.ToolCalls, analysis.ToolCall{Ref: ref, Name: name})
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if s.RecordsRead == 0 {
		return nil, fmt.Errorf("%s contains no Codex log records", path)
	}
	return s, nil
}

func refPtr(r analysis.Ref) *analysis.Ref { return &r }

// recordCumulative keeps the highest running total. Cumulative counts only
// grow, and token_count events can repeat, so they are never summed.
func recordCumulative(s *analysis.Session, ref analysis.Ref, u tokenUsage) {
	if s.Cumulative != nil && u.TotalTokens < s.Cumulative.Usage.Total {
		return
	}
	s.Cumulative = &analysis.UsageRecord{Ref: ref, Usage: u.toAnalysis()}
}
