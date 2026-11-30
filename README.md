# Rundown

## Usage

```sh
go install github.com/BraveHeart-tex/Rundown/cmd/rundown@latest

rundown overview [--json] <session>
rundown evidence [--json] <session> <finding-id>
```

`<session>` is a Codex session id or a path to a Codex rollout log. An id is
looked up by rollout file name under `$CODEX_HOME/sessions`, or under
`~/.codex/sessions` when `CODEX_HOME` is unset. If an id matches more than one
log, Rundown lists the matching logs and exits `1`; pass one log path instead.
With `--json`, stdout carries that outcome:

```json
{"outcome": "ambiguous_session", "session": "<id>", "matches": [{"log": "<path>"}]}
```

Text output and `--json` render the same findings. Use the `evidence_command`
on a finding to see the source records that support it.

### Overview JSON

| Field | Meaning |
| --- | --- |
| `session.id`, `session.agent`, `session.agent_version`, `session.cwd` | Session identity as recorded by the coding agent. |
| `session.logs` | Log files the report covers. |
| `coverage.first_event_at`, `coverage.last_event_at` | Earliest and latest recorded timestamps (RFC 3339, UTC). |
| `coverage.turns_started`, `turns_completed`, `turns_interrupted`, `turns_without_outcome` | Turn counts by recorded outcome. |
| `coverage.records_read`, `coverage.records_skipped` | Log records analyzed, and records that could not be parsed. |
| `findings[]` | One entry per finding, in a fixed order. |
| `findings[].id`, `title`, `summary` | Stable id, display title, one-line readable summary. |
| `findings[].measurements[]` | Labeled values: `name`, `value`, `unit`, `basis`, and `reason` when unavailable. |
| `findings[].evidence_command` | Shell-quoted command that returns the finding's supporting records as text. Add `--json` for JSON. |

`basis` is one of:

- `recorded`: supplied directly by the session log.
- `derived`: calculated from recorded values.
- `unavailable`: the log lacks the evidence. `value` is `null` and `reason` says why.

### Findings

| Id | Measurements |
| --- | --- |
| `elapsed-span` | `elapsed_ms`: first to last recorded event, including gaps between turns. |
| `turn-timing` | `timed_turns`, `total_turn_duration_ms`, `longest_turn_duration_ms`, `longest_turn_id`, from durations recorded on completed turns. |
| `token-usage` | `input_tokens`, `cached_input_tokens`, `output_tokens`, `reasoning_output_tokens`, `total_tokens`, `responses`, `per_response_total_tokens`. |
| `cost-estimate` | `source_reported_cost_usd`: an approximate dollar amount from the source log. Codex logs record none, so it is unavailable. |
| `tool-activity` | `tool_calls`, `calls:<tool>` per tool, `failed_tool_items` (tool items whose recorded status is `failed`). |

Token totals come from the highest cumulative count in the log, which is
`recorded`. Codex can repeat cumulative events, so Rundown never sums them.
Without a cumulative count, totals are `derived` by summing distinct
per-response records. `per_response_total_tokens` lets you check the two
against each other.

### Evidence JSON

`rundown evidence --json <session> <finding-id>` returns `session_id`, the full
`finding`, and `evidence[]`. Each evidence item has a `log`, `line` (1-based),
`timestamp`, `record` (record type such as `event_msg:task_complete`), and a
short `detail`.

### Streams and exit codes

stdout carries the result. Diagnostics and usage errors go to stderr. On
failure stdout stays empty, except for the JSON ambiguous-session outcome.

| Exit code | Meaning |
| --- | --- |
| `0` | Completed. A report can include unavailable measurements. |
| `1` | The request could not be completed, such as an unknown session, an unknown finding id, or an unreadable log. |
| `2` | Invalid invocation, such as an unknown flag or a missing argument. |
