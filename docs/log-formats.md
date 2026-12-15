# Session log formats

How Codex and Claude Code write session logs, and which records and fields each reader uses. The [README](../README.md) owns what the measurements mean. This doc owns where each measurement comes from. Update it in the same change as a reader.

Check a format claim against real logs before relying on it. Use the [log survey](#surveying-real-logs) to inspect shapes and record what the logs show here, including absent fields such as a link field.

Both formats are JSON Lines: one record per line, appended as the session runs. Readers count a line that is not a JSON object, or has an unparsable timestamp, as skipped rather than failing.

## Codex

- **Location**: `$CODEX_HOME/sessions/YYYY/MM/DD/rollout-<timestamp>-<id>.jsonl`. When `CODEX_HOME` is unset, the root is `~/.codex/sessions`. Codex compresses older rollouts with zstd to the same name plus `.zst`.
- **Shape**: every record is `{"timestamp", "type", "payload"}`. Rundown recognizes a Codex log by the `payload`. Event records carry their own type in `payload.type`. Evidence names a record as `type:payload.type`, such as `event_msg:task_complete`.
- **Reader**: [internal/codex/reader.go](../internal/codex/reader.go)

| Record | Fields used | Feeds |
| --- | --- | --- |
| `session_meta` | `payload.id`, `cwd`, `cli_version`, `source`, `session_id`, `parent_thread_id`, `thread_source` | Session identity, root membership, immediate parent, run type |
| first `session_meta` | `subagent_history_start_ordinal`, `forked_from_id` | Fork point: the record whose top-level `ordinal` equals it |
| `event_msg:task_started` | `turn_id` | Turn start |
| `event_msg:task_complete` | `turn_id`, `duration_ms` | Turn completion and recorded duration, which can exceed the timestamp span |
| `event_msg:turn_aborted` | `turn_id` | Interrupted turn |
| `token_usage_record` | `response_id`, `turn_id`, `usage`, `thread_token_usage` | Response usage and turn attribution, plus the running total |
| `event_msg:token_count` | `info.total_token_usage` | Running total |
| `response_item` (`function_call`, `custom_tool_call`, `local_shell_call`, `web_search_call`) | `name`, `call_id`, `arguments` (decoded string `cmd`), `input` (custom call) | Tool call in the current turn and failure input summary |
| `response_item` (`function_call_output`, `custom_tool_call_output`) | `call_id`, `output` | Every call's output, linked by `call_id`: its size and recorded wall time for `tool-hotspots`. A failed call when the first header line is `Script failed` or the header reports a nonzero `Process exited with code N`; supplies the diagnostic output fields and their citation. |
| `event_msg:item_completed` | `turn_id`, `item.type`, `item.status` | Tool outcome (`failed`), linked to the one call awaiting output; never timed or sized |

Observed activity uses accepted timestamped records in rollout order, within
the selected log's own-work segment and before the `current` cutoff. A
timestamped `event_msg:task_started` opens a window. The last eligible record
before the next accepted start or covered end of input is the endpoint.
Completion and interruption markers can be endpoints, and later records in
the same window can supersede them. A window needs a start and a later
eligible record.

For failure diagnostics, the reader decodes string output or concatenates the
text from a list of output items. A numeric `Process exited with code N` line
before `Output:` supplies the exit code. The first non-blank line after
`Output:` supplies the error, and a whitespace-only body marks the output
empty. An absent boundary leaves both body fields absent. The input summary
uses the first non-blank line of the decoded `cmd` or custom `input`, with the
tool name as fallback. If an item records failure before the linked output,
the item determines the failure's timing and the output supplies its
diagnostic citation when it records those fields.

Gotchas:

- For `current`, the request turn is the last `task_started`; it must have no `task_complete` or `turn_aborted` yet.
- `task_complete.duration_ms` is the agent's recorded turn duration. The elapsed span comes from the first and last record `timestamp`. The recorded duration can exceed that span; Rundown keeps both measurements as they are.
- Codex repeats `token_count` events. Running totals only grow, so the reader keeps the highest total and never sums them.
- `token_usage_record` can repeat a `response_id`. Count each response once. An explicit `turn_id` identifies the response's turn only when it matches one covered start, even if the response is logged during a later turn. Without an explicit ID, attribute usage only when its records fall in one unambiguous log-order span, from a covered start to the next covered start or the end of coverage. Usage with no explicit turn ID that is entirely before the first covered start retains its log position as pre-turn work. Conflicting IDs and unresolved spans retain a reason. A distinct response ID supplies model-call evidence even when the record omits usage. Running totals alone provide neither per-response usage nor model-call counts.
- `input_tokens` includes cached tokens. `total_tokens` is input plus output.
- Each cumulative total and each response has its own `cache_write_input_tokens` count. Rundown derives uncached input as `input_tokens - cached_input_tokens - cache_write_input_tokens`. When a running total omits its cache-write count, both fields come from the log's responses, and a response that omits it makes both unavailable. An explicit zero counts.
- Whether `input_tokens` includes cache writes remains unverified because every `cache_write_input_tokens` value in the 2026-12-01 survey was zero.
- Codex records no cost estimate.
- The reader also fills the log's accounting input from the same parsed values, one pass for the usage fields above and for it:
  - **Calls.** Each `response_id` in `token_usage_record` is one call per log, with the usage of its first record that reports usage, and an identity scoped to its log: `response_id` stays log-scoped until a log survey shows it is unique across rollouts. A usage record without `response_id` is a call of its own with no identity. A response recorded without usage is a call whose fields are all absent with a reason. A call links the turn that main-thread tracking resolved, or says why none is linked. Placement is left unset.
  - **Fields.** `input_tokens`, `cached_input_tokens`, `output_tokens`, `reasoning_output_tokens` and `total_tokens` are recorded, and uncached input is derived. A missing `cache_write_input_tokens` makes cache writes and uncached input absent, and input and total stay present. An explicit zero stays present.
  - **Running total.** The log's highest running total is its cumulative value. It carries a coverage proof only when it counts the log's own work from zero and no skipped record follows it, since a skipped record could have held a higher total. A main log's total and a fork's (`forked_from_id` with a matched marker) count their own work from zero. A thread whose history marker has no `forked_from_id` can include inherited history in its total, so the total has no proof. The reader merges repeated records itself, and accounting rejects a log's cumulative when any of its calls is a duplicate.
  - **Gaps.** Each skipped record is a gap at its line on the log's own work. An unknown fork point, from a marker that matches no record or a forked thread with no marker, is a gap on the log's own work with the reason the session carries. A log with no `token_usage_record` is also a gap on its own work, placed before any running total: it cannot show that it made no model call, and its running total still covers the fields it states.
  - **Threads.** A thread under a selected session becomes a run keyed by its thread id, nested threads included, and carries its log's calls, gaps and running total scoped to that run. A thread that cannot be verified, or has a skipped record, is a gap on that run only. That gap links a run with the thread's spawning turn, or the reason it is unresolved, and the run is not one of the session's runs. A rollout whose thread metadata cannot be read, a rollout repeating another's thread id, a thread that cannot be placed against the cutoff, and a failed session listing are gaps of unknown placement on the session's rollouts: the main thread's totals stay available. A thread whose root spawn is at or after the cutoff adds nothing.
- Resuming a conversation appends to its existing log without a new `session_meta`, so turns before and after the gap share one session.
- Every record carries a top-level `ordinal`, its 0-based line. A thread whose first `session_meta` records `subagent_history_start_ordinal` embeds inherited history before the record with that `ordinal`; the reader drops those records and keeps identity from the first `session_meta`. When no record's `ordinal` equals the marker, the fork point is unknown and the session carries a reason that makes turn, tool, failure and token findings unavailable. Forks record it, and so can non-fork threads, such as a `guardian_review` thread after a compacted prefix. A repeated `session_meta` is not a reliable fork signal: some forks have only one.
- If the marker points past the last record, the fork point is unknown and the thread's own work is unavailable. A thread with `forked_from_id` and no marker also has an unknown fork point.
- The 2026-12-01 survey found that main rollouts' running totals cover their own responses and exclude thread usage. Forks' running totals restart at zero for their own work. Use the highest running total within each log, or sum its distinct response usage when no running total is recorded. Add only the separate logs' own usage.
- A thread is a log Codex started on another session's behalf. Its first `session_meta` has an object `source` with a `subagent` key: `{"subagent":{"other":"guardian"}}` with `thread_source` `guardian_review`, or `{"subagent":{"thread_spawn":{...}}}` with `thread_source` `subagent`; both record `parent_thread_id` (the immediate parent) and `session_id` (the root session). The root includes both kinds of threads at any depth and uses `thread_source` in token evidence. Main sessions record a string `source` (`vscode`, `exec`) and `thread_source` `user`, or neither field. Only the first `session_meta`'s `source` classifies, never a fork's embedded parent `session_meta`; `sessions` and `last` skip threads.
- For run attribution, match the first `session_meta.source.subagent.thread_spawn.agent_path` to the decoded `task_name` in a `function_call_output` string. The output and a `function_call` named `spawn_agent` must share a `call_id` in the immediate parent named by `parent_thread_id`. Ignore replayed history. Only a unique match establishes a spawning call. The call's line places a direct run against the `current` cutoff, even if its output is later. A nested run uses the root call reached through its immediate-parent links. The reader retains both the immediate-parent link and the root call's location and turn in the selected session, or a reason when the root chain or covered turn is unresolved.
- A root report includes each verified thread's own tool calls and outcomes, including reviews and nested threads. Whole-session reports use recorded root membership. For `current`, thread tool activity follows the same root-ancestor spawn cutoff as token usage. Unreadable discovery or thread records, unverified identity, an unknown own-work boundary, or unverified placement for `current` makes all three tool findings unavailable with a reason. Missing token usage alone has no effect on tool coverage. The selected log supplies coverage and turn counts.
- Outputs link by `call_id` within their log. A failed `item_completed` has an item id and links to the single call awaiting output in its turn in that log. A failed item contributes to `failed_tool_items` even when its call is unknown. An unresolved failure link makes `failed-attempts` and `next-step` unavailable with a reason. The first later same-tool call in the same thread is the subsequent attempt. Repeated failures also group by thread. Evidence uses the thread log path and line.
- Calls record no response id. A call's issuing response is the `response_id` of the first `token_usage_record` after it in the same log, provided that record precedes the call's output; otherwise the call has no issuing response. The 2026-12-13 survey found this order in all 85 December logs with calls and per-response usage. A log with calls but no `token_usage_record` (7 of 1333 logs) links no call, so context growth and retry overhead are unavailable with a reason, also when that log is an included thread. A thread's per-response usage forms one context-growth sequence for its run.
- `output` is a string or a list of `{"type":"input_text","text"}` items. The header ends at the `Output:` line. Newer `exec` outputs report `exit_code` in JSON instead of the `Process exited with code` header; the reader does not parse that yet.
- Wall time: an `exec` output's first item opens with `Script completed` or `Script failed`, `Wall time N seconds`, then `Output:` (11720 of 11989 `exec` outputs in the 2026-12-13 survey of 1333 logs). Older outputs carry a `Wall time: N seconds` header line before `Output:` (440 `function_call_output` records). Either is the call's recorded duration, preferred to the gap from call record to output record. A JSON `wall_time_seconds` inside a later item can differ from the header and is not used.
- `event_msg:item_completed` items (`CommandExecution`, `McpToolCall`) record durations, but in the 2026-12-13 survey no item id matched a `call_id` in its log, so the reader uses neither their durations nor their timestamps for timing.
- Output size counts the characters (Unicode code points) of the whole decoded output text, header included: the string, or every `input_text` item joined. Other items, such as images, add none. An output whose `call_id` matches no call in its log is neither timed nor ranked, though its characters count in `result_chars_total`.

## Claude Code

- **Location**: `$CLAUDE_CONFIG_DIR/projects/<encoded-cwd>/<id>.jsonl`. When `CLAUDE_CONFIG_DIR` is unset, the root is `~/.claude/projects`. `<encoded-cwd>` is the working directory with `/` replaced by `-`, so it starts with `-`.
- **Subagent logs**: newer versions write each subagent's records to `<encoded-cwd>/<id>/subagents/agent-<agentId>.jsonl`. The adjacent `agent-<agentId>.meta.json` has a `toolUseId` that names the spawning Agent (or legacy Task) call in the main log. Run records carry `isSidechain: true`, the parent's `sessionId` and `agentId`. Main logs carry no inline sidechain records in surveyed versions. Older versions wrote records with `isSidechain: true` into the main log.
- Each run's assistant `tool_use` blocks and user `tool_result` blocks contribute to session tool activity, including results beside text in a content array. A result's `tool_use_id` links to a call in the same run log. One run is one scope for repeated failures and subsequent attempts. Evidence uses the run's log path and line. Run work contributes no turns. The main log supplies the cost estimate. Usage counts each response once across the session, while retry overhead uses usage from the run that issued the attempt.
- For a finished report, a readable run counts even if its spawning call is unknown. For `current`, the spawning call's line places the run before or after the request turn. Only runs spawned before the cutoff count. Tool and token findings are unavailable if relevant run logs cannot be listed or read, or if a run cannot be placed against the cutoff. `sessions` lists main logs.
- **Shape**: flat records with `type`, `sessionId`, `timestamp`, `uuid`, `parentUuid`, `cwd` and `version`. Rundown recognizes a Claude Code log by a `type` plus a `sessionId`, with no `payload`. Evidence names a record as `type`, or `type:subtype` for `system` records.
- **Metadata records**: some records carry no `timestamp`, such as `file-history-snapshot`, `last-prompt`, `ai-title` and `session-owner`. The reader counts them as read, but they do not move the coverage span.
- **Reader**: [internal/claude/reader.go](../internal/claude/reader.go)

| Record | Fields used | Feeds |
| --- | --- | --- |
| any | `sessionId`, `cwd`, `version` (first seen) | Session identity |
| `user`, main thread, text content | `promptId`, or `uuid` when `promptId` is absent | Turn start and its turn ID |
| `user`, turn start with `origin.kind` present and not `human`, or with no `origin` and text starting `<task-notification>` | `origin.kind` | Injected turn start |
| `user`, text starting `[Request interrupted by user` | none | Interrupted turn |
| `user`, `tool_result` block | `is_error`, `tool_use_id` | Tool outcome, linked to its call |
| `user`, `tool_result` block | `timestamp`, `content` text (a string or `text` blocks), `image` blocks' `source.data` length | Tool call duration from the call's `tool_use` record, result characters, image results and encoded bytes |
| `user`, `tool_result` block with `is_error: true` | `content` text starting with a refusal prefix below | Permission denial and its source |
| `user`, `tool_result` block with `is_error: true` | `content` text, optionally starting with a line `Exit code N` | Failure error line, exit code, empty-output indicator |
| `assistant` | `message.id` or `requestId`, `message.model`, `message.usage` | Per-response usage and main-thread model-response evidence |
| `cost-state`, main log | `totalCostUSD`, `hasUnknownModelCost`, `startTime` | Recorded source-reported cost estimate |
| `cost-state`, main log | `totalAPIDuration`, `totalAPIDurationWithoutRetries`, `totalToolDuration`, `startTime` | Source-reported API and tool time and derived API retry duration |
| `assistant` | `costUSD` (older versions) | Derived source-reported cost estimate when no snapshot is covered |
| `assistant`, `tool_use` block | `id`, `name`, plus the record's response id | Tool call, in the current turn or subagent run, issued by that response |
| `assistant`, `tool_use` block | `input.command` (Bash), `input.file_path` (Read, Edit, Write, MultiEdit), `input.notebook_path` (NotebookEdit) | Failure input summary |
| `assistant`, final main-thread response record | `message.id` or `requestId`, `message.stop_reason`, `timestamp` | Turn completion and derived duration when the final stop reason is `end_turn` |
| `system:turn_duration`, main thread | Nonnegative `durationMs` | Turn completion and recorded duration |
| `queue-operation` | `content`; `operation` (`enqueue`, `dequeue`, `remove`) is not read | Queued input, unless `content` starts `<task-notification>`. One after the last developer prompt makes the `current` cutoff unavailable |

A failed Bash result often records a string such as
`"Exit code 2\n\nundefined: Foo"`. The first non-empty line after the exit code
is the error summary. A result can end on the exit-code line itself. Failure text
can also appear in text blocks inside a content array.

For a failed result (`is_error: true`), trim the decoded content string or
the text blocks joined with newlines. The following prefixes identify
permission denials and supply `denial_source` on denied result evidence.

| Prefix | Denial source |
| --- | --- |
| `The user doesn't want to proceed with this tool use.` | `user` |
| `Permission for this action was denied by the Claude Code auto mode classifier` | `auto_mode` |
| `Permission for this command was denied by a built-in Claude Code safety check` | `safety_check` |
| `The server-side auto mode classifier gave no verdict` | `auto_mode_no_verdict` |

A `user` record is not a turn start when any of these hold:

- `isMeta` is true
- `isSidechain` is true
- `isCompactSummary` is true
- it carries a `tool_result`
- its text starts with `<local-command-`

A turn start is an injected turn, not a developer turn, when `origin.kind` is present and not `human`, or, with no `origin`, its text starts `<task-notification>`. Real prompts carry `origin.kind: "human"` and older versions no `origin`. Notifications carry `origin.kind: "task-notification"` and `promptSource: "system"`; `origin.kind: "peer"` appears only on `isMeta` records, so it starts no turn.

At the next developer or injected turn start, the `current` cutoff, or the end of
the log, the reader can complete the turn from a final `end_turn` response. It uses
the last block of the last identifiable main-thread response, grouping by
`message.id` or falling back to `requestId`. It needs a timestamped turn start and
final response, with the response at or after the start. A missing identity,
interleaved response blocks that obscure the final response, a missing final stop
reason, or later tool use leaves this fallback unavailable. An interruption defeats
the fallback. An applicable `turn_duration` supplies the recorded duration.

Observed activity uses accepted timestamped records in main-log order, excluding
sidechains. A developer or injected start opens a new activity window. The final
eligible record before that start, the `current` cutoff, or end of input is the
preceding turn's activity endpoint. Completion and interruption records can be
endpoints, and later eligible records in the same window can supersede them.
The start itself cannot be its own endpoint.

For per-turn analysis the reader retains one response per `message.id`, falling
back to `requestId` and then the log line. A covered, timestamped main-thread
assistant record supplies model-response evidence through an identity, a model
name, or reported usage. Records with `message.model: "<synthetic>"` are excluded.
The first qualifying block locates the response. The last qualifying block with
`message.usage` supplies usage, which is unavailable when no block reports it.

Each response follows the latest covered developer or injected start in file
order. Before any start, it retains its location with no turn link. When blocks
of the same response have different owners, including pre-turn and turn
ownership, the response carries an unresolved attribution reason.

The reader also fills the session's accounting input from the same parsed
values, one pass for the usage fields above and for it:

- **Calls.** Each log holds one model call per response, with the usage of its
  last record that reports usage, or none. A `message.id` or `requestId` is
  unique across the session, so a response a subagent log repeats counts once, in
  the main log first. A response with neither is identified by its line and
  unique only within its log. A subagent log's calls, sidechain records
  included, belong to that run. Records with `message.model: "<synthetic>"`,
  which Claude Code writes itself, such as API error notices, are left out in
  every log, even when they report usage or share a real response's id.
- **Fields.** `input_tokens`, `cache_read_input_tokens`,
  `cache_creation_input_tokens`, `output_tokens` and `thinking_tokens` are
  recorded when present. Shared input and total are derived from them. A missing
  `cache_creation_input_tokens` makes cache writes, input and total absent for
  that call, and an explicit zero stays present. Missing `output_tokens_details`
  makes reasoning absent for that call alone.
- **Links.** A main-log call links the turn its blocks fall in, or says why none
  is linked. A call before any turn has neither. Placement is left unset, with
  one exception: an inline sidechain call, which an older version wrote into the
  main log with or without usage, stays a main-log call with unknown placement
  and a reason.
- **Gaps.** A skipped record is a gap on its own log, at its line. A subagent log
  that cannot be read is a gap on its run. A subagent directory that cannot be
  listed is a gap on a run log of its own with unknown placement, so the main
  thread's totals stay available. Under a `current` cutoff, a run spawned at or
  after it is left out as known-excluded work, and a run with no spawning call
  cannot be placed against the cutoff: it adds a gap of unknown placement and
  none of its calls.

Gotchas:

- **One record per content block.** An assistant response with thinking, text and two tool calls is written as four records with the same `message.id`, and each repeats the full `usage` and `costUSD`. Count each response once, keeping its last record.
- **Usage fields differ from Codex.**
  - Uncached input (`uncached_input_tokens`) is `usage.input_tokens`. Shared input is `input_tokens + cache_creation_input_tokens + cache_read_input_tokens`.
  - Cached input (`cached_input_tokens`) is `usage.cache_read_input_tokens`.
  - Cache writes (`cache_write_input_tokens`) come from `usage.cache_creation_input_tokens`. A missing field in any counted message makes the cache-write measurement unavailable. An explicit zero counts.
  - Thinking tokens are `usage.output_tokens_details.thinking_tokens`. Older versions omit `output_tokens_details`.
- **Cost and timing snapshots.** The last covered main-log `cost-state` in file
  order supplies the totals. For `current`, coverage stops strictly before the
  cutoff line. Snapshots without timestamps leave the elapsed span unchanged and
  have an empty evidence `timestamp`. Covered snapshots must share one valid
  integer `startTime` for the totals to be available.
  - `totalCostUSD` includes subagent usage. Cost is unavailable if the last
    snapshot lacks a total or pricing flag or reports unknown model pricing.
  - `totalAPIDuration` and `totalToolDuration` are source-reported milliseconds.
    Subtract `totalAPIDurationWithoutRetries` from `totalAPIDuration` for derived
    API retry time. Each duration depends on its own inputs, independently of
    pricing. Zero is valid. A missing or invalid input or a negative retry
    difference makes the dependent measurement unavailable. These counters can
    overlap and need not sum to elapsed span. Subagent inclusion is unverified.
- **Legacy cost.** With no covered snapshot, sum older assistant `costUSD`
  values once per distinct response. A missing response cost makes the
  estimate unavailable.
- **`system:turn_duration`** has not been seen in local 2.1.332 logs. The reader recognizes the marker shape above and can also derive durations from terminal responses.
- **Other `system` subtypes** seen in logs: `stop_hook_summary`, `api_error`, `local_command`. They do not mark turn boundaries. `stop_hook_summary` appears only when a Stop hook is configured.
- **Resume** appends to the existing log under the same `sessionId`, so turns before and after the gap share one session.
- **`api-request` and `api-request-blob`** records are request telemetry. The reader ignores their usage and tool blocks.

## Surveying real logs

Use the survey to inspect log structure. Build fixtures by hand from the shapes above,
with sanitized ids, paths and text ([engineering](engineering.md#behavioral-tests)).

Answer each question about real logs with the survey mode for its class:

- Record shapes: the default mode, narrowed with `--kind`. "Which scalar paths
  does a Codex `response_item:function_call` record carry?"
- Recent logs: `--recent <n>` with the default, `--grep` or `--field` mode.
  "Do the last 20 Claude Code logs still write `message.stop_reason`?"
- Record predicates: `--where`. "How many Codex
  `response_item:function_call_output` records start with `Script failed`?"
- Block predicates: `--block` with `--where`. "How many Claude Code
  `tool_result` blocks have `is_error == true`?"
- Raw-line patterns: repeated `--grep`, one pattern per signal, in one read.
  "Which record kinds mention `rate_limit` or `permission`?"
- Field presence: `--field`. "How many Claude Code `assistant` records carry
  `message.usage`?"
- Field values: repeated `--by`. "Which `message.stop_reason` values do
  Claude Code `assistant` records report?"
- Per-log questions: `--log`. "How many logs contain a failed tool call?"
- Joins between logs: `--link` with `--log`. "How many Codex subagent logs
  have a parent log whose final record is an error?"

Combine predicates that share selection criteria (source, paths, `--kind`, `--block`,
`--link`) and resource limits (`--jobs` and `LOG_SURVEY_*` settings) into one
invocation: repeat `--where` or `--log` rather than running one survey per
predicate. The survey then reads and frames the logs once for every predicate. In
one benchmark, three predicates took 2.153 s in one invocation and 6.226 s in three.
Combined predicates share the pass's CPU, memory and wall-clock limits, and a limit
breach fails the whole pass. A predicate that raises a runtime error still counts as
`error` without affecting the others.

Write an ad hoc `jq` or shell loop over real logs only when no mode answers
the question, and print only counts or booleans from it, never values.

Keep `--jobs` at 1 or 2 while other agents share the machine.

Only predicate modes have a built-in wall-clock limit. macOS has no `timeout`,
so bound an unsupervised default, `--grep`, `--field` or `--by` pass without
`--where` with `perl -e 'alarm 300; exec @ARGV' <command>`. The alarm stops the
pass with exit 142.

```sh
scripts/log-survey.sh <codex|claude> [--kind <ERE>] [[--recent <n>] [--grep <ERE> ... | --field <path>] | [--by <path> ...] [--where <jq filter> ... [--block <type>] [--jobs <n>]]] [dir|file ...]
scripts/log-survey.sh <codex|claude> [--link <name>] --log <jq filter> ... [--jobs <n>] [dir|file ...]
```

- Every mode discovers `*.jsonl` logs and zstd-compressed `*.jsonl.zst` logs
  under the given paths, and reads a compressed log as its decompressed
  content. A compressed log whose plain copy is also discovered is skipped.
  Reading a compressed log needs the `zstd` command: without it, a pass that
  selects one exits 2 with `log-survey: .zst logs require zstd` before reading.
  A compressed log that fails to decompress fails the pass like an unreadable
  log.
- The default mode counts records by rendered kind and counts each rendered
  scalar path and JSON type once per record. Array steps use `[]`. A path stops
  at its first unlisted step, marked `{?}`.
- A kind label joins parts with `:`. Codex uses `type`, `payload.type` and
  `payload.item.type`. Claude Code uses `type`, `subtype` and
  `message.content[].type`. Claude Code's rendered block types are sorted,
  deduplicated and joined with `+`. Missing optional parts are omitted.
  A missing top-level type, an unlisted value or a non-string value renders
  as `<unlisted>`.
- `--kind <ERE>` matches the rendered label in every mode.
- `--grep <ERE>` counts each record once per POSIX extended regular expression
  that matches its raw JSON line. Repeat the flag to count each pattern by
  rendered kind from one read of the selected logs. Groups start with
  `--grep <number>` in argument order, including groups with no matching
  records. A single pattern omits the heading. The survey validates all grep
  patterns before reading logs. An invalid pattern exits 2 with
  `log-survey: invalid grep pattern` on stderr and empty stdout.
- `--field <path>` reports `<with> of <records> <kind>` among records with
  the field's parent object. Use dot-separated keys for this mode.
- Repeat `--by <path>` to count value buckets per rendered kind in one read.
  Use the same dot-separated keys as `--field`. Each group starts with
  `--by <number>` in argument order. Rows have the form `<count> <kind> <bucket>`
  and sort lexically by kind and then bucket. Only nonzero buckets get rows.
  A pass with zero selected units leaves stdout empty.
  - A string uses its reviewed vocabulary label at the exact source path,
    or `<unlisted>`. Numbers use `<number>`, arrays use `<array>`, and booleans
    use `true` or `false`. Null, missing and unreachable values share `null`.
    Use `--by payload.item.status` in Codex logs or `--by message.stop_reason`
    in Claude Code logs to count documented outcomes.
  - An object contributes once per reviewed immediate key it contains and
    once to `{?}` if any key is unlisted. Empty objects contribute no bucket.
  - With one `--where`, count only units that yield exactly one `true`.
    With `--block`, resolve paths relative to each selected block and look up
    vocabulary under that block's source array path. For example, use
    `--block tool_result --where '.is_error == true' --by content` in Claude Code
    logs to count the content shapes of failed tool results.
  - `--by` cannot be combined with `--grep`, `--field` or `--recent`.
    `--block` and `--jobs` require a predicate. Invalid paths or combinations
    exit 2 before opening logs and leave stdout empty.
- In the default, `--grep` and `--field` modes, `--recent <n>` selects
  up to `n` discovered logs by descending modification time, with ties
  ordered by path in the C locale. It requires Python 3 and a positive decimal
  integer. An invalid value exits 2 with empty stdout. Omit the flag to survey
  all discovered logs. No discovered logs exits 1.
- A successful default, grep, or field pass ends with
  `Read <logs> logs, <records> records, <skipped> skipped lines`, even when
  there are no matches. These counts cover the selected logs before filters.
  Each JSON object counts as a record. Invalid JSON and non-object JSON count
  as skipped lines.
- Repeat `--where <jq filter>` to classify records with several predicates in
  one pass. Predicates run on each record selected by `--kind`. Each group
  starts with `--where <number>` in argument order and reports
  `<true> of <records> <kind> (false <n>, null <n>, other <n>, error <n>)`
  for each rendered kind. With zero selected records or blocks, stdout is empty.
  One boolean or null result counts as itself. Zero results, multiple results,
  or one result of another type count as other. A runtime error counts as error
  even after partial results.
- Add `--block <type>` to evaluate each object with that exact type in
  Claude Code `message.content[]` or Codex `payload.content[]` and
  array-valued `payload.output[]`. Each selected block contributes one
  outcome per predicate and contributes to the count denominator. The
  containing record's rendered kind determines
  `--kind` selection and the count label. In a predicate, `.` is the selected
  block and `text` returns its normalized text. Claude Code uses a string
  `content` or joins the array's text parts with newlines, falling back to
  direct `text` when there is no supported content. Codex uses direct
  `text`. When no supported text is present, `text` returns an empty string.
  Using `--block` without `--where` exits 2 with empty stdout.
- Repeat `--log <jq filter>` to classify whole logs. One read of each selected
  log supplies every predicate the same array of its JSON object records in file
  order. Malformed and non-object lines are skipped, and an empty log supplies an
  empty array. Select records with jq inside the predicate. Each predicate also
  receives a private `$file_id` from the basename alone. Codex uses the id suffix
  of `rollout-<timestamp>-<id>.jsonl` or `.jsonl.zst`, or null for any other filename. Claude Code
  uses the filename stem, keeping the `agent-` prefix on subagent logs. Each
  group starts with `--log <number>` in argument order and has one row,
  `<true> of <logs> logs (false <n>, null <n>, other <n>, error <n>)`. Outcomes
  count as for `--where`, once per log. `--log` accepts `--jobs` and paths and
  shares the predicate isolation, supervision and failure diagnostics below.
  Combining it with `--kind`, `--where`, `--block`, `--by`, `--grep`, `--field` or
  `--recent` exits 2 with empty stdout before opening logs.
- Add one `--link <name>` to `--log` to join each log to the logs related to it.
  Codex links read each log's first `session_meta`: `parent` follows
  `payload.parent_thread_id`, `root` follows `payload.session_id` and `fork`
  follows `payload.forked_from_id`, to logs whose first `session_meta`
  `payload.id` equals it. Claude Code `main` links
  `<dir>/<id>/subagents/agent-<agentId>.jsonl` to the discovered `<dir>/<id>.jsonl`.
  Each predicate receives three more private parameters, each log a record array
  as for `--log`:
  - `$parent` holds every log the link names: empty when the link field is
    missing, has no target or equals the log's own id, and longer than one when
    the id repeats.
  - `$children` holds the other logs whose link names this log.
  - `$meta` is the subagent's adjacent `agent-<agentId>.meta.json` under `main`,
    and null for a log without a meta file, a meta file that is not JSON, and
    every Codex link.

  Ids are join keys only. Before classifying, a Codex link reads each log up to
  its first `session_meta`. Each log is then read once for itself and once per
  linked set it belongs to. Linked logs reach workers on stdin, never as
  arguments. A log whose linked set (`$parent`, `$children` and `$meta`) exceeds
  `LOG_SURVEY_LINK_MB` (default 64, a positive decimal integer) of decompressed
  content counts as error
  for every predicate without reading the set. After the `--log` groups, a
  `--link <name>` group reports `<links> links (unresolved <n>, ambiguous <n>)`:
  logs whose link names another log, those with no target and those with
  several. Self-links count in none of them. `--link` without `--log`, a repeated
  `--link`, or a name the source does not offer exits 2 before opening logs.
  Using `$parent`, `$children` or `$meta` without `--link` is an invalid filter.
- Use `--jobs <n>` in predicate mode to run up to `n` workers. The default
  is one and `n` must be a positive decimal integer. An invalid invocation
  exits 2 before opening logs. The survey reads each log once and keeps the
  same filter order and rendered-kind counts when predicates return the same
  results, regardless of worker completion order.
- With no path arguments, the survey uses `$CODEX_HOME/sessions`
  (default `~/.codex/sessions`) or `~/.claude/projects`. Prefix project
  directories starting with `-` with `./`. Non-object and malformed lines
  are skipped.

The survey prints counts, JSON types, fixed text, caller arguments and names
reviewed in [the per-source vocabulary](../scripts/log-survey/vocabulary).
`LOG_SURVEY_VOCAB` selects a replacement for tests. The survey validates the
whole vocabulary before opening logs. Invalid vocabulary returns exit 2 and
`log-survey: invalid vocabulary` on stderr. A log read failure returns exit 1
and `log-survey: could not read logs` on stderr. Both leave stdout empty.
Review each later vocabulary change in its own commit.

The predicate worker uses an empty home and module search directory. It rejects
`import`, `include` and `module` directives and reserves jq internal names.
Input, diagnostic, exit and invocation-metadata builtins raise a runtime error.
`$ENV` and `$ARGS` evaluate to null. The count renderer receives validated classification tokens and
trusted metadata. Histogram metadata contains rendered kinds and reviewed or
fixed bucket labels. Counts still reveal whether records match a predicate.

Before opening logs, the survey compares jq's builtins with the
[reviewed jq 1.7.1 inventory](../scripts/log-survey/builtins.jq-1.7.1).
The inventory is a compatibility check. A mismatch exits 2 with `log-survey: unsupported jq builtin inventory` on stderr.
An invalid predicate exits 2 with `log-survey: invalid jq filter`. These
failures leave stdout empty.

Predicate mode requires Python 3 for supervision. Each worker runs with
`nice -n 10` and has a CPU allowance of 300 seconds and a
watched resident-memory limit of 1024 MB. After preflight, the pass has 600
seconds for file discovery, classification, validation and buffered
rendering. Set `LOG_SURVEY_CPU_SECONDS`, `LOG_SURVEY_MEMORY_MB` or
`LOG_SURVEY_WALL_SECONDS` to a positive decimal integer to override the
corresponding limit. An invalid setting exits 2 with
`log-survey: invalid <setting name>` before opening logs.

Each worker must exit successfully and write exactly one completion marker
on its dedicated channel. The marker contains a fresh nonce that caller
predicates cannot access. The survey validates each worker's tokens against
its assigned records or blocks. On failure it stops and reaps supervised
processes, suppresses raw worker diagnostics and leaves stdout empty. Fixed
stderr diagnostics for these failures are listed below.

| Exit | Diagnostic |
| --- | --- |
| 3 | `log-survey: invalid worker stream` for invalid classification tokens in a completed stream |
| 4 | `log-survey: incomplete worker` for early termination or an absent, wrong or duplicate marker |
| 4 | `log-survey: CPU limit exceeded` |
| 4 | `log-survey: resident-memory limit exceeded` |
| 4 | `log-survey: wall-clock limit exceeded` |
