# Rundown

## Usage

```sh
go install github.com/BraveHeart-tex/Rundown/cmd/rundown@latest

rundown overview [--json] <session>
rundown turns [--json] [--sort order|tokens|activity] [--limit <n>] <session>
rundown evidence [--json] [--limit <n>] <session> <finding-id>
rundown sessions [--json] [--agent codex|claude-code] [--project <dir>]
rundown compare [--json] <session> <session> [<session>...]
```

`<session>` is a session id, a unique id prefix, `last`, `current`, or a path
to a session log. Rundown reads Codex rollout logs and Claude Code session logs. For a path,
the first record either agent recognizes decides how the log is read; a log
neither recognizes fails with exit `1`.

An id is looked up in both places:

- Codex: by rollout file name under `$CODEX_HOME/sessions`, or under
  `~/.codex/sessions` when `CODEX_HOME` is unset. A rollout is
  `rollout-<timestamp>-<id>.jsonl`, or the same name with `.zst` when Codex
  has compressed it. A compressed rollout with a plain copy beside it is
  skipped, so each rollout is read once. Evidence names the file read, and
  its line numbers count lines of the decompressed content. A compressed log
  that fails to decompress fails with exit `1`, naming the file.
- Claude Code: as `<id>.jsonl` in a project directory under
  `$CLAUDE_CONFIG_DIR/projects`, or under `~/.claude/projects` when
  `CLAUDE_CONFIG_DIR` is unset.

A full id wins over prefix matches. Otherwise an id prefix that matches exactly
one session resolves to it.

`last` is the most recent session, by last recorded event, whose recorded cwd
equals the current working directory, from the requesting agent, excluding the
requester's own live session:

- Claude Code requests when `CLAUDECODE` and `CLAUDE_CODE_SESSION_ID` are set;
  that session id is excluded.
- Otherwise Codex requests when `CODEX_THREAD_ID` is set; that thread id is
  excluded.
- With neither, `last` considers both agents and excludes nothing.

Unreadable logs are skipped. No eligible session fails with exit `1`.

`current` is the requester's own live conversation, found from the same
variables as `last`. The report covers every earlier turn and its available
outcome. `coverage.cutoff` names the start record of the last developer turn,
which is the request turn. Claude Code can establish earlier completion from
a final response within the covered history.

The cutoff is unavailable, and Rundown exits `1` instead of guessing, when:

- no requesting agent is set
- the live session's log is not found
- the log records no start for its last turn
- the last developer turn has an established completion or interruption
- (Claude Code) a `queue-operation` record follows the last prompt

With `--json`, stdout carries that outcome:

```json
{"schema_version": 1, "outcome": "cutoff_unavailable", "session": "current", "reason": "<why>"}
```

`evidence_command` for `current` names `current`. Running it recomputes the
cutoff from the live log, so after a later request it covers more turns.

When an id or prefix resolves, `evidence_command` names the full id, so it
keeps pointing at the same session.

If an id or prefix matches more than one log, Rundown lists the matches and
exits `1`; pass one match's id or log path instead.
With `--json`, stdout carries that outcome, with at most 10 matches, newest
last recorded event first:

```json
{"schema_version": 1, "outcome": "ambiguous_session", "session": "<ref>", "matches": [{"id": "<id>", "agent": "codex", "cwd": "<dir>", "last_event_at": "<time>", "log": "<path>"}], "total": 17, "truncated": true}
```

[Outcome JSON](#outcome-json) describes each field. A match whose log cannot be
read carries only `log`.

Text output and `--json` render the same findings. Use the `evidence_command`
on a finding to see the source records that support it.

Every `--json` result and outcome is one compact JSON object, without
indentation, on a single line ended by a newline. Its `schema_version` is `1`.
It is raised only on an incompatible change, such as a removed or renamed field
or a changed meaning; new fields keep the version. Objects nested in a result,
such as compare's `sessions[]`, do not repeat it. Text output does not show it.

### Agent setup

The repository ships an agent skill at `skills/rundown/SKILL.md`. Once it is
installed, a request such as "rundown my last session" makes Claude Code or
Codex run `rundown` instead of searching for and reading raw logs. Install
`rundown` on `PATH` first, then link the skill directory from a clone (or copy
it) into each agent's skill directory:

| Agent | Target directory |
| --- | --- |
| Claude Code | `~/.claude/skills/rundown`, or `.claude/skills/rundown` in one project |
| Codex | `~/.codex/skills/rundown`, or `.agents/skills/rundown` in one project |

```sh
ln -s "$PWD/skills/rundown" ~/.claude/skills/rundown
ln -s "$PWD/skills/rundown" ~/.codex/skills/rundown
```

Start a new agent session to pick up the skill.

For repository issue work, `scripts/read-issue.sh <issue-number-or-url>` reads the
shared triage and implementation context without changing issues or project status. Its
JSON includes the issue and comments, parent, sub-issues, blockers with closed-issue
evidence/history links, and numbered open dependents. Its advisory `review` reports changed
cited tracked paths against freshly fetched remote main and comments at or after review
started. Legacy stamps or unavailable/diverged history report an unknown comparison;
clean cited paths do not establish that requirements or uncited code are unchanged.
Its `remoteCommits` holds a status (`available` or `unavailable`) and a `commits` array
of `{sha, subject}` for exact `type(#n): subject` scopes on freshly fetched remote main,
newest first. Incidental mentions and local-only commits are excluded. These are recovery
clues; they do not prove completion. An unavailable remote yields an empty array with
`unavailable` status, not a claim that nothing shipped.
`scripts/start-issue.sh` checks readiness against this same context, sets the project status
and prints only the issue's number, title and URL, the `review` drift and the review baseline. See [issue tracker](docs/agents/issue-tracker.md) for fields and handoff commands.

### Listing sessions

`rundown sessions` lists prior sessions without an id, newest last recorded
event first. By default it lists sessions whose recorded cwd equals the current
working directory; `--project <dir>` lists another directory instead. The match
is exact: the directory is made absolute and cleaned, and subdirectories do not
match. `--all-projects` lists sessions from every directory instead; combined
with `--project` it is an invalid invocation (exit `2`). `--agent codex` or
`--agent claude-code` narrows the listing to one agent; any other agent is an
invalid invocation (exit `2`). `--limit <n>` lists only the newest `n` rows;
`n` must be a positive integer, or the invocation is invalid (exit `2`).
Without `--all-projects` and `--limit` the rows and their order are unchanged. Threads started
for another session are not listed: Claude Code subagent logs, and Codex
subagent and review threads. `last` skips them too; a thread still resolves by
its id, a unique id prefix, or its log path.

A log that cannot be read is skipped with a warning on stderr. No matching
sessions is still a result: exit `0` with an empty `sessions` array, or
`No sessions.` in text output.

`rundown sessions --json` returns one object:

| Field | Meaning |
| --- | --- |
| `schema_version` | JSON schema version, `1`. |
| `sessions[]` | One row per listed session, in listing order. |
| `sessions[].id` | Session id as recorded by the coding agent. Pass it to `overview` or `evidence`. |
| `sessions[].agent` | `codex` or `claude-code`. |
| `sessions[].cwd` | Working directory the session recorded. |
| `sessions[].last_event_at` | Timestamp of the latest record in the log (RFC 3339, UTC). |
| `sessions[].log` | Path to the session log. |
| `sessions[].is_live` | True only for the live session of the coding agent running Rundown; false on every row when no requesting agent is detected. Drop it for "my last N sessions". |
| `total` | Number of rows before `--limit`. |
| `truncated` | True when `--limit` left rows out. |

Text output prints one session per line: id, agent, last event time, cwd, log.
When `--limit` left rows out, a final `Showing N of M sessions.` line follows.
`is_live` is JSON-only.

### Overview JSON

| Field | Meaning |
| --- | --- |
| `schema_version` | JSON schema version, `1`. |
| `session` | Session identity as recorded by the coding agent, a [Session](#session). |
| `coverage` | What the report covers, a [Coverage](#coverage). |
| `findings[]` | One [Finding](#finding) per finding, in the fixed order of the Findings table below. |

Shared shapes such as a finding or a measurement are described once under
[JSON shapes](#json-shapes).

### Findings

The table lists each finding's measurements. The section named after the finding
defines them.

| Id | Measurements |
| --- | --- |
| `elapsed-span` | `elapsed_ms` |
| `turn-timing` | `timed_turns`, `total_turn_duration_ms`, `longest_turn_duration_ms`, `longest_turn_id`, `observed_activity_turns`, `total_observed_activity_ms`, `longest_observed_activity_ms`, `longest_observed_activity_turn_id`, `injected_observed_activity_ms`, `model_time_ms`, `tool_time_ms`, `model_retry_time_ms` |
| `token-usage` | `input_tokens`, `uncached_input_tokens`, `cached_input_tokens`, `cache_write_input_tokens`, `output_tokens`, `reasoning_output_tokens`, `total_tokens`, `responses`, `model_calls`, `per_response_total_tokens`, `subagent_runs`, `subagent_total_tokens`, `main_thread_total_tokens` |
| `cost-estimate` | `source_reported_cost_usd` |
| `tool-activity` | `tool_calls`, `calls:<tool>`, `failed_tool_items`, `subagent_tool_calls` |
| `tool-hotspots` | `timed_calls`, `untimed_calls`, `slowest_call_ms`, `slowest_call_id`, `slowest_call_tool`, `result_chars_total`, `largest_result_chars`, `largest_result_call_id`, `image_results`, `image_result_bytes`, `largest_context_growth_tokens`, `largest_context_growth_call_id`, `largest_carried_tokens`, `largest_carried_call_id`, `carried_tokens_total`, `context_resets` |
| `failed-attempts` | `failed_calls`, `failed_calls:<tool>`, `repeated_failure_tools`, `subsequent_attempts`, `total_failure_to_subsequent_attempt_ms`, `longest_failure_to_subsequent_attempt_ms`, `expected_nonzero_exits`, `permission_denials`, `permission_retries`, `retry_overhead_tokens` |
| `next-step` | `suggestion_kind`, `suggestion_share`, `suggestion_signature`, `suggestion_scope_kind`, `suggestion_scope_id`, `suggestion_failures`, `potential_savings_tokens` |
| `turn-concentration` | `top_token_turn_id`, `top_token_turn_share`, `top_activity_turn_id`, `top_activity_turn_share`, `subagent_token_share` |

#### elapsed-span

`elapsed_ms`: first to last recorded event, including gaps between turns. The
summary names injected turns that start before the first developer turn or after
the last one starts, since they extend the span. When a `current` cutoff leaves
no earlier developer or injected turn, the summary is "No earlier turns to
analyze." and `elapsed_ms` still covers any records before the first prompt.

#### turn-timing

`timed_turns`, `total_turn_duration_ms`, `longest_turn_duration_ms`,
`longest_turn_id`, from completed turns with available durations. The count and
total are `derived`. The longest duration carries the winning turn’s `recorded`
or `derived` basis.

Observed activity adds `observed_activity_turns`, `total_observed_activity_ms`,
`longest_observed_activity_ms`, `longest_observed_activity_turn_id`, and
`injected_observed_activity_ms`.

Claude Code session totals add `model_time_ms` and `tool_time_ms`
(source-reported API and tool time, both `recorded`) and `model_retry_time_ms`
(API retry duration, `derived`). These counters can overlap and need not sum to
elapsed span. Subagent inclusion is unverified.

Observed activity measures from a turn's start to its last eligible timestamped
record before the next turn starts or the covered log ends. It includes interrupted
turns, turns without an outcome, and gaps between logged records within a turn.
`observed_activity_turns` counts measurable developer turns. The total and longest
include measurable developer and injected turns. These counts and durations are
`derived`, and the longest turn's log id is `recorded`.

A missing start, a missing later eligible record, or a negative interval makes
the total, longest duration, and longest turn id unavailable, with a reason.
The injected subtotal is unavailable if any injected interval is missing and is
zero for supported logs with no injected turns. All five fields are unavailable
if own-work coverage is unknown or the source does not track endpoints. Codex
and Claude Code track endpoints.

#### token-usage

`model_calls` counts every distinct model call and `responses` those whose log
records their usage, so `responses` is lower when a call records none;
`per_response_total_tokens` sums the calls and ignores running totals; the split
between subagent runs and the main thread: `subagent_runs`,
`subagent_total_tokens`, `main_thread_total_tokens`. The counts are `derived`. A
total is `recorded` when it is one log's running total, else `derived`, and is
never a sum over only some of the calls. A session whose logs show no model call
reports zero.

`token-usage` totals three scopes: the session, the main thread and all
subagent runs. A log's own running total supplies its part when it is proven
to count all of that log's work. Codex can repeat running totals, so Rundown
takes the highest and never sums them. Any other log contributes the sum of
its distinct model calls. One running total alone keeps its `recorded` basis;
any sum is `derived`. `per_response_total_tokens` ignores running totals, so
it lets you check the two against each other.

Missing data makes a measurement unavailable, with a reason, only when the
measurement depends on it:

- A model call without usage makes every per-call token sum that includes it
  unavailable. The call still counts in `model_calls`, not in `responses`.
- A call that omits one usage field makes only the fields that depend on it
  unavailable.
- A record Rundown cannot read could hold a call, so it makes the per-call
  sums and both counts unavailable. A running total recorded after it stays
  `recorded`.
- A gap confined to subagent work leaves `main_thread_total_tokens`
  available. `subagent_runs` is unavailable only when a subagent log or thread
  cannot be read, listed, verified or placed.

For Codex, `uncached_input_tokens` is always derived, by subtracting cached
input and cache writes from input. When a running total omits
`cache_write_input_tokens`, it and `uncached_input_tokens` come from the calls
instead, and both are unavailable if a call omits it too. An explicit zero
counts. Whether Codex includes
cache writes in `input_tokens` remains unverified because all surveyed
cache-write values were zero.

#### cost-estimate

`source_reported_cost_usd`: an approximate dollar amount from the source log.
For Claude Code, use the latest covered `cost-state` total (`recorded`), or sum
legacy `costUSD` per distinct response (`derived`) when no snapshot is covered.
Codex logs have no cost estimate.

#### tool-activity

`tool_calls`, `calls:<tool>` per tool, `failed_tool_items` (tool items recorded
as failed), and `subagent_tool_calls` (derived count of calls in included Codex
threads or Claude Code subagent runs, zero when none are included).

#### tool-hotspots

`timed_calls` and `untimed_calls` count calls with and without a timed linked
result; a call with no linked result is untimed and unranked. A call's duration
is the wall time its result records, else the result record timestamp minus the
call record timestamp, which includes any permission-prompt wait. Claude Code
results record none. A Codex output records it as an opening `Script completed`
or `Script failed` / `Wall time N seconds` / `Output:` item, or a legacy `Wall
time: N seconds` header line; Codex `item_completed` records are neither timed
nor sized.

`slowest_call_ms` is `recorded` when the slowest call's duration is recorded,
else `derived`; `slowest_call_id` and `slowest_call_tool` (`recorded`) name that
call. The summary adds the permission-prompt caveat when a ranked duration comes
from timestamps.

`result_chars_total` counts the characters of text content across distinct tool
results (for Codex, the whole decoded output, header included: a string, or
every `input_text` item), `largest_result_chars` (`derived`) and
`largest_result_call_id` (`recorded`) name the linked result with the most.
`image_results` counts tool results with image blocks and `image_result_bytes`
those blocks' encoded bytes, apart from text.

Main-thread and subagent-run calls both rank, including Codex subagent and
review threads, and the summary names a subagent call's run. The summary names
at most three calls per ranking, with their input, in order; ties keep log
order.

A step runs from a response to the next distinct response in the same turn or
subagent run; a response whose input totals zero, such as a `<synthetic>`
record, is not a step endpoint. A tool result belongs to the step after the
response that issued its call.

A step's context growth (`derived`) is the later response's input (uncached
input, cache reads and cache writes) minus the earlier one's; text results split
it by their characters, and a step holding an image result is attributed jointly
to its first result. `largest_context_growth_tokens` and
`largest_context_growth_call_id` name the result with the most;
`largest_carried_tokens` (`hypothesis`) and `largest_carried_call_id` name the
result whose growth times the later responses in its turn or run is largest, and
`carried_tokens_total` (`hypothesis`) sums that product over all results.

`context_resets` counts steps whose input dropped, such as compaction; they
attribute nothing. A result whose call has no issuing response, or whose issuing
response is the last in its turn or run, attributes nothing.

Steps are read from token accounting: the main log's pre-turn work, each turn
and each subagent run's log is one sequence. A gap in any sequence makes these
six unavailable with its reason rather than reading the sequence as complete:
an unreadable record, which names its log, or a main-log model call whose turn
is unknown, such as an inline sidechain call or a response crossing a turn
start, since either may lie in any turn. A response without usage, or one that
omits cache writes, does the same; a subagent run's reason names the run. A
run's response stays a step endpoint in its run even when session totals count
its message in another log.

The summary names the result with the largest growth, every result in a joint
step, and the most carried result when it differs.

A Codex call's issuing response is the first `token_usage_record` after it in
its log, if that record precedes the call's output; a Codex subagent or review
thread is one run. A Codex log with no `token_usage_record`, including an
included thread, makes these six unavailable with a reason: its model calls are
unknown.

#### failed-attempts

`failed_calls`, `failed_calls:<tool>` per tool, `repeated_failure_tools` (tools
that failed at least twice in one main-session turn, Codex thread or Claude Code
subagent run), `subsequent_attempts`, `total_failure_to_subsequent_attempt_ms`,
`longest_failure_to_subsequent_attempt_ms`, all `derived`;
`expected_nonzero_exits` (`hypothesis`, linked shell failures matching the rule
below), `permission_denials` (`recorded`), `permission_retries` (subsequent
attempts after a denial, `derived`), `retry_overhead_tokens` (total tokens of
the responses that issued subsequent attempts, each counted once in its own log,
`hypothesis`; `derived` 0 when no failure has a subsequent attempt). An issuing
response without usage, or one its log does not resolve to a model call, such
as a `<synthetic>` record, makes it unavailable with a reason rather than
understated.

A failed call is a call whose source records an error or a non-zero exit,
including routine non-zero exits such as a search with no match;
`expected_nonzero_exits` flags the likely routine ones without removing them.
`permission_denials` is `recorded` because it counts linked source refusal
signals as the log states them. `failed_calls` is `derived` because it applies
provider-specific failure and deduplication rules to several signals.

#### next-step

At most one suggestion.

Among failures, a group of at least two permission denials sharing a *denial
signature* in one main-session turn, Codex thread or Claude Code subagent run
takes precedence: the tool, the same signature input as a failure signature
below, the recorded `denial_source`, and the scope. Denial groups rank by count,
then by earliest first denial.

For a user denial group the summary suggests pre-approving the Bash command
prefix or the file operation, with the count and scope; for an `auto_mode`,
`safety_check` or `auto_mode_no_verdict` group it names the input, refusal
source, count and scope and advises reviewing the recorded refusals, without
pre-approval wording. A missing or tool-name input, a single denial or denials
split across inputs or sources form no denial group.

Otherwise, it recommends the largest group of at least two ordinary failures
sharing a *failure signature* in one such scope, after excluding expected exits
and permission denials: the tool, the first two whitespace-separated words of a
captured Claude Code Bash or Codex shell (`exec_command`, `shell_command`)
command (one if only one exists), after repeatedly dropping a leading `cd <dir>`
followed by `;` or `&&` and leading `NAME=value` assignments (a command that is
only such prefixes keeps its own first two words), or a Claude Code file tool's
full captured path, and the first error line of the linked diagnostic output.

Groups rank across tools; equal groups go to the earliest first failure. A
tool-name input fallback, custom non-shell input such as `apply_patch`, known
empty output and missing diagnostics do not qualify.

Codex failures match within each main-session turn or thread, including a thread
analyzed directly, and a thread's group can span its turns; Claude Code subagent
failures match within one run. The summary names the input, first error line,
count and scope, with the existing home-directory substitution and 160-rune cap
per component; grouping uses the full text.

Derived measurements for the selected group: `suggestion_signature` (an object
with `input` and `error` strings, or `input` and `denial_source` strings for a
denial group), `suggestion_scope_kind` (`turn`, `thread` or `subagent_run`),
`suggestion_scope_id` (the turn ID, the Codex thread's session ID, or the
subagent run's recorded ID) and `suggestion_failures` (calls). They are omitted
when no group is selected.

`potential_savings_tokens`: `retry_overhead_tokens` scoped to the selected
group's subsequent attempts (`hypothesis`). Its evidence and potential savings
use only the selected group's eligible failures and their subsequent attempts.

Claude Code sessions rank the group against two rivals by share: the slowest
timed call that does not wait on the user, by its duration over `turn-timing`
`total_observed_activity_ms` (`AskUserQuestion` is skipped, because its duration
is the user's think time; permission-prompt waits inside other calls cannot be
separated and stay in), and the result with the most carried tokens, as
`tool-hotspots` `largest_carried_tokens` defines them, over the session
`total_tokens` that `token-usage` reports. A group's share is its `potential_savings_tokens` over
`total_tokens`; shares compare directly across time and tokens.

A denial group always wins. A failure group qualifies at any share; a rival
qualifies at 5% or more and wins only with a larger share than the group, or
when the group's share is unavailable. Equal rival shares go to the carried
result. A rival whose measurement or denominator is unavailable does not
compete.

A slow call's summary names the tool, input, duration and share; a carried
result's names the tool, input, carried tokens, the number of later responses
that carried them and the share. Their evidence cites the call and result
records.

Whenever a suggestion is made, derived `suggestion_kind` (`failures`, `denials`,
`slow_call` or `carried_result`) and `suggestion_share` (fraction; unavailable
with a reason when a selected group's savings or the denominator is) are added;
the four failure `suggestion_*` measurements are omitted for `slow_call` and
`carried_result`.

For `carried_result`, `potential_savings_tokens` is the result's carried tokens
(`hypothesis`); for `slow_call` it is unavailable, because a slow call costs
time, not tokens.

With no group and no rival at 5%, the summary makes no suggestion and says, per
rival, that none reached 5% or why its share is unavailable;
`potential_savings_tokens` is unavailable with that reason. With
`failed-attempts` unavailable, the finding is unavailable.

#### turn-concentration

`top_token_turn_id` and `top_activity_turn_id` name the covered turns with the
most reported tokens and the longest observed activity. Injected turns qualify,
and ties go to the earlier covered start. `top_token_turn_share` and
`subagent_token_share` divide the leader's tokens and all covered subagent
tokens by session `total_tokens`, including covered pre-turn and unassigned
work. `top_activity_turn_share` divides the leader's observed activity by
`total_observed_activity_ms`. Shares are derived fractions.

Unavailable concentration measurements include a reason. A session without
turns has all five measurements marked unavailable. Incomplete ranking coverage prevents
the corresponding leader and its share. Missing or zero session totals prevent
their shares.

A token leader needs the [turn rows](#turn-resource-use) to explain every session
token, so both of these must be known and zero:

- The tokens of unassigned runs. Otherwise the reason says why a run is
  unassigned, or why its tokens are unknown.
- The remainder: session `total_tokens` less the rows and unassigned runs. It
  is positive when a Codex running total exceeds the rows, and unavailable when
  a row's tokens are, or when the rows exceed the running total.

Neither prevents `subagent_token_share`, which needs only the session and
subagent totals.

### Claude Code records

- A main-thread developer prompt starts a turn. The turn's ID, as
  `coverage.cutoff.turn_id`, `longest_turn_id` and every other turn ID
  reports it, is the start record's `promptId` when present and its `uuid`
  otherwise. A valid `system:turn_duration`
  marker completes the turn and supplies a recorded duration. Otherwise, the
  final block of an identifiable main-thread response with
  `message.stop_reason: end_turn` can establish completion when there is no
  later tool use in the turn. The duration is derived from the turn start
  and final response timestamps. A `[Request interrupted by user` message
  defeats the response fallback and marks an open turn interrupted. A turn
  with neither established completion nor interruption counts as
  `turns_without_outcome`.
- A main-thread user record Claude Code wrote itself starts an injected turn,
  not a developer turn: its `origin.kind` is present and not `human` (such as
  `task-notification`), or, with no `origin`, its text starts
  `<task-notification>`. `current` takes the last developer turn as the
  request turn, and a queued `<task-notification>` is not queued input.
- Claude Code writes one record per content block and repeats the message's
  usage on each, so usage is counted once per message id, from its last
  record. Token totals are always `derived` from those messages, including
  the messages of each subagent run: a subagent log Claude Code writes to
  `<id>/subagents/agent-<agentId>.jsonl` beside the session log, listed in
  `session.logs`. A message id seen in more than one log counts once. When a
  subagent log cannot be read, the session and subagent totals are unavailable
  rather than understated, with a reason naming it, and
  `main_thread_total_tokens` stays available. Each run links to the Agent call
  named by the `toolUseId` in its `agent-<agentId>.meta.json`, and its
  evidence cites that call and its turn; a run without a readable meta file,
  or whose `toolUseId` matches no Agent call, still counts, and its evidence
  says its spawning call is unknown. `current` counts only runs whose Agent
  call precedes the cutoff; an unlinked run makes the session and subagent
  totals of `current` unavailable, with a reason naming the run. Cost is not read from subagent
  logs.
- `input_tokens` includes uncached input, cache reads, and cache writes.
  `uncached_input_tokens` sums each distinct message's `usage.input_tokens`,
  `cached_input_tokens` sums `usage.cache_read_input_tokens`, and
  `cache_write_input_tokens` sums `usage.cache_creation_input_tokens`. If any
  counted message omits `cache_creation_input_tokens`, cache writes,
  `input_tokens` and every total that includes the message are unavailable
  with a reason, while uncached and cached input stay available. A reported
  zero is valid.
- `reasoning_output_tokens` is `output_tokens_details.thinking_tokens`, and
  `total_tokens` is input plus output. When some messages lack a thinking
  token count, `reasoning_output_tokens` is unavailable.
- The last covered `cost-state` snapshot in the main log supplies the recorded
  `totalCostUSD`, which already includes subagent usage. For `current`, only
  snapshots strictly before the cutoff line count. Untimestamped snapshots
  leave the elapsed span unchanged. The estimate is unavailable if the latest
  snapshot lacks `totalCostUSD` or `hasUnknownModelCost`, if it reports unknown
  model pricing, or if any covered snapshot lacks `startTime` or the covered
  snapshots disagree on it.
- Session timing uses that same snapshot. Every covered snapshot must share
  one valid integer `startTime`. `model_time_ms` uses `totalAPIDuration`,
  `tool_time_ms` uses `totalToolDuration`, and `model_retry_time_ms` subtracts
  `totalAPIDurationWithoutRetries` from `totalAPIDuration`. A missing or invalid
  input makes its dependent measurements unavailable with a reason. Zero is
  valid. Negative inputs and negative retry differences are invalid. Pricing
  flags affect the cost estimate independently. Codex and Claude Code sessions
  without a covered snapshot report these timing measurements as unavailable.
- With no covered snapshot, the estimate sums legacy assistant `costUSD`
  once per distinct response. Every counted response must record a cost for
  the estimate to be available.
- `tool_calls` counts assistant `tool_use` blocks in the main log and
  included subagent logs. `subagent_tool_calls` counts just the calls from
  those runs. `failed_tool_items` counts user `tool_result` blocks with
  `is_error: true`, including those alongside text. API request telemetry
  contributes no tool activity. Run activity adds no developer or injected
  turns. The same spawn cutoff applies to tool activity and usage in
  `current`. Run logs that cannot be listed, read or placed against a
  required cutoff make `tool-activity`, `tool-hotspots`, `failed-attempts`
  and `next-step` unavailable, with a reason.
- A failed call is a `tool_result` with `is_error: true`, linked to its
  `tool_use` by `tool_use_id` in the same log. Its subsequent attempt is the
  next call of the same tool after the failed result in the same main-thread
  turn or subagent run. Main-thread calls before the first prompt have none.
  Each failure is timed from its result to that attempt. `subsequent_attempts`
  counts distinct calls. Whether an attempt retries the failure is a
  hypothesis. Retry overhead counts the distinct responses that issued the
  attempts and is unavailable if an issuing response lacks usage.
  `rundown evidence <session> failed-attempts` lists each failure and its
  subsequent attempt with their log paths and lines. If any failed result
  links to no recorded `tool_use` in its log, the finding is unavailable.
- A permission denial is a failed `tool_result` whose decoded, trimmed text
  starts with a [Claude Code refusal prefix](docs/log-formats.md#claude-code).
  `permission_denials` counts linked denials. A subsequent attempt after a
  denial is a permission-related retry. `permission_retries` counts distinct
  attempts.
- `retry_overhead_tokens` sums `total_tokens` once per distinct message that
  issued a subsequent attempt, even when it issued several. It assumes those
  messages were spent on retries, so it is a `hypothesis`. When any of those
  messages records no usage or is no model call of its log, it is unavailable
  rather than understated.

### Codex records

- A timestamped `task_started` opens an observed activity window in the selected
  log. The last timestamped record before the next accepted start or the end of
  coverage is its endpoint. Records after completion or interruption can extend
  the window. Inherited fork history and records at or after the `current`
  cutoff are outside coverage. A root report measures activity from its main
  log.
- A thread whose first `session_meta` records
  `subagent_history_start_ordinal`, such as a forked subagent thread, replays
  inherited history before its own work. Rundown reads only the records from
  the one whose `ordinal` equals that value: earlier records add no turns,
  tool calls, failures, tokens, timing or elapsed span, and count toward
  neither `records_read` nor `records_skipped`. The thread keeps its own
  identity. A fork point is unknown when the marker matches no record or a
  thread records `forked_from_id` without the marker.
  A thread that records the marker without `forked_from_id` can carry
  inherited usage in its running total, so its totals sum its own calls.
  With an unknown fork point, `turn-timing`, `token-usage` (`model_calls`
  included), `tool-activity`, `failed-attempts` and
  `next-step` are unavailable with a reason explaining the fork point, and
  the coverage turn counts are `null` with a `turns_reason`. Identity and
  `elapsed-span` cover every record.
- A Codex root session includes its subagent and review threads from the
  configured Codex sessions directory. Threads at any depth join the root
  named by their first `session_meta.session_id`. Each log contributes its
  own running total when it is proven, or the sum of its own calls. A log with
  a running total but no `token_usage_record` does not show its calls, so
  `responses`, `model_calls` and `per_response_total_tokens` are unavailable.
  A total combining several logs is derived. `session.logs` lists the thread
  logs after the main log. Token evidence names each run's `thread_source`,
  spawning call and turn in its immediate parent. When a call or turn is
  unknown, the evidence says which link is missing and whole-session
  totals still include the run.
  A thread with no recorded `thread_spawn.agent_path`, such as a review,
  belongs to the turn its own `task_started` records name: every one must
  name one turn ID in `root_turn_id`, and that ID must be a covered turn of
  the root session. Each record's `turn_attribution.parent_turn_id` must be
  that same ID, or, for a review of a subagent thread's turn, a turn whose
  own `task_started` in another thread of the session records that same
  `root_turn_id`. Its token evidence names that turn and both fields.
  Conflicting, missing or uncovered turn IDs leave the run unassigned with a
  reason that names the problem.
  Each included thread also contributes its own tool calls and outcomes.
  `subagent_tool_calls` counts the calls from the attached logs. Coverage
  and turns describe the selected log. An overview of a thread by id or path
  covers only that thread and reports zero attached calls.
- The session and subagent totals and `subagent_runs` are unavailable when an
  attached thread cannot be read or its fork point is unknown;
  `main_thread_total_tokens` stays available. Unreadable rollout
  metadata also makes them unavailable when thread membership cannot be
  established. For `current`, a run contributes its full usage when its
  root-session spawn call precedes the cutoff. Logs for runs placed after
  the cutoff are excluded from `session.logs`. A nested run follows the
  verified spawn links back to that root call. A spawn output can establish
  the link after the cutoff. The same three measurements are unavailable with
  a reason if any run cannot be placed, including a thread with neither a
  spawn link nor an attributable turn. A thread attributed to the request
  turn is placed after the cutoff. The same cutoff applies to thread tool
  activity.
  Unverified thread discovery, identity, records, fork points or required
  spawn links make `tool-activity`, `failed-attempts` and `next-step`
  unavailable with a reason. A readable thread can contribute tool
  activity even when its token usage is unavailable.
- A failed call is a tool item with `item.status: "failed"`, or a
  `function_call_output` or `custom_tool_call_output` whose header begins
  with the line `Script failed` or reports a nonzero
  `Process exited with code N`. Rundown checks string and text-list outputs
  ahead of `Output:`. An output links to its call by `call_id`. A failed item
  links to the single call in its turn still awaiting output. Both links
  stay within one log. If a failure cannot be linked to a call,
  `failed-attempts` and `next-step` are unavailable with a reason. When a
  call records both signals, it counts once and timing starts at the first
  failure.
- Output failures feed `failed-attempts`. `failed_tool_items` counts items
  recorded as failed.
- The subsequent attempt is the first later same-tool call in the same
  main-session turn or Codex thread. Repeated failures use the same scope.
  Main-session turns are bounded by `task_started` and `task_complete` or
  `turn_aborted`. Thread evidence cites the thread log and line.
- `task_complete.duration_ms` is Codex's own recorded turn duration.
  `elapsed_ms` is measured from Rundown's first to last recorded timestamp.
  The recorded duration can exceed that span; Rundown reports both as
  measured and does not reconcile them.
- Codex records no permission denial signal, so `permission_denials` and
  `permission_retries` are unavailable.
- Codex records no response id on a call. A call's issuing response is the
  first `token_usage_record` after it in the same log, if that record
  precedes the call's output; otherwise the call has none. A subsequent
  attempt with no issuing response makes `retry_overhead_tokens` unavailable
  with a reason, and a log with calls but no `token_usage_record` links no
  call.

### Evidence

Text evidence shows the available failure fields on one indented line below
the record, in this order: `exit N`, the input, and the error (or `no output`
for an empty result). It joins the fields with ` · ` and escapes line breaks
within fields. Items without any failure fields have no extra line.

```text
build.jsonl:3  2026-11-03T09:00:05Z  user  Bash call toolu_1 failed
  exit 2 · go vet ./... · undefined: Foo
```

#### Evidence JSON

`rundown evidence --json <session> <finding-id>` returns one object:

| Field | Meaning |
| --- | --- |
| `schema_version` | JSON schema version, `1`. |
| `session_id` | Resolved session id. |
| `finding` | The full finding as overview reports it, a [Finding](#finding). |
| `evidence[]` | Supporting records in log order, each an [Evidence item](#evidence-item). |
| `total` | Number of supporting items before `--limit`. |
| `truncated` | True when `evidence[]` holds fewer than `total`. |

For `cost-estimate`, snapshot evidence cites the latest covered main-log
`cost-state` line. A legacy estimate cites the records used in the sum.

For `turn-timing`, recorded duration evidence cites the completion marker.
Derived duration evidence cites both the turn start and the final response
record and identifies the `end_turn` signal. Observed activity evidence cites
the turn start and the last eligible timestamped record. Session timing evidence
cites the latest covered main-log `cost-state` line once, with an empty timestamp
when the snapshot has none.

For `tool-hotspots`, evidence cites each ranked call's record and its linked
result record (`tool_use` and `tool_result` for Claude Code, the call and output
`response_item` for Codex, in its thread's log), with the call's rank in each
ranking. At most six
calls are ranked, so the default limit keeps both rankings. For the steps behind
`largest_context_growth_call_id` and `largest_carried_call_id`, evidence cites
every result record in the step with its share of the growth and the responses
that carry it, and the step's later response with its input and growth. A
result record that also ranks appears once, with both notes.

For `turn-concentration`, evidence cites the established leaders' starts and
each leader's largest attributable response by reported tokens, when proved.
It also cites the observed-activity leader's last eligible record. A record
that supports multiple measurements appears once.

Failure items in `failed-attempts` and `next-step` can include the
optional fields below.

For either source, `expected_exit: true` marks a failure counted by
`expected_nonzero_exits`. A uniquely linked Claude Code Bash or Codex shell
failure qualifies when the recorded exit code is 1 and the reader establishes
that the output is empty, including whitespace-only output. The first command
word on the captured line, after an optional simple `cd … &&` prefix, must
be `grep`, `rg`, `diff`, `cmp`, `test`, or `[`. Visible shell control
operators, command substitutions, and redirects disqualify the line. Permission denials remain eligible for `next-step`.
The flag is omitted from other failures and subsequent attempt items.
Classified failures still count in failed-attempts totals and subsequent attempt
reporting. When `failed-attempts` is unavailable, so is `expected_nonzero_exits`.

**Claude Code**

- `denial_source` appears on denied result items and is one of `user`,
  `auto_mode`, `safety_check`, or `auto_mode_no_verdict`. Ordinary failures
  and subsequent attempts omit it.
- `error` is the first non-empty line of the result text after any leading
  `Exit code N` line.
- `exit_code` is the number from a leading `Exit code N` line.
- `output_empty` is true when the exit-code line is followed only by whitespace
  or the end of the result.
- `input` is the first line of a Bash command, the path passed to a file tool,
  or the tool name if neither is available.

**Codex**

- `error` is the first non-blank line after `Output:` in linked output
  with a recognized failure header.
- `exit_code` is the number from a recorded `Process exited with code N` line.
- `output_empty` is true when `Output:` is present and only whitespace or the
  end of the result follows.
- `input` is the first non-blank line of the decoded command or custom input,
  with the tool name as fallback.

The evidence item cites the output record when it supplies any of the output
fields. Timing and subsequent attempts still use the first failure record.

In `error` and `input`, the current home directory appears as `~`. Each field
is limited to 160 runes, including the final `…` when truncated.

Evidence returns at most 20 items by default. `--limit <n>` returns at most `n`;
`--limit 0` returns every item. A negative or non-numeric limit exits `2`.
`total` counts every supporting item and `truncated` is true when `evidence[]`
holds fewer than `total`. Items stay in log order. `token-usage`
lists one item per distinct call with usage, then each running total Rundown
used; a call without a total says why instead of giving a count. When
truncated, it keeps the running totals first, which count toward the limit,
then the calls with the largest totals. Other findings keep their first items. Text output
ends with a `Showing N of M records.` line.

### Turn resource use

`rundown turns` reports completion duration, observed activity, tokens, model
calls, tool calls, failed calls, and subagent usage for each covered turn.
Session refs resolve as for `overview`. With `current`, the report covers the
records before the request turn and includes the cutoff.

```sh
rundown turns last
rundown turns --json --sort tokens --limit 5 last
rundown turns --sort activity --limit 0 current
```

The default is `--sort order --limit 20`. Token order ranks by `total_tokens`
and activity order by `observed_activity_ms`, both descending. Unavailable
values follow known values, and ties preserve session order. The limit
applies after sorting. Use `--limit 0` for all rows. An unknown sort value or
a negative or nonnumeric limit exits `2` with empty stdout.

| JSON field | Meaning |
| --- | --- |
| `schema_version` | JSON schema version, `1`. |
| `session` | Resolved session ID. |
| `rows[]` | Returned rows in the requested order, or an empty array. |
| `rows[].id`, `rows[].kind`, `rows[].outcome` | Turn ID, kind (`developer` or `injected`), and outcome (`completed`, `interrupted`, or `without-outcome`). An `unattributed` row contains work recorded before the first turn and has no ID or outcome. |
| `rows[].start` | Start record, or `null` when there is no start record. |
| `rows[].start.log`, `rows[].start.line` | Log file and 1-based line of the start record. |
| `rows[].start.record` | Record type, as in an evidence item. |
| `rows[].start.timestamp` | Start time; omitted when the record has none. |
| `rows[].measurements[]` | Each a [Measurement](#measurement). An unavailable value is `null` with a field-specific `reason`. |
| `total`, `truncated` | Number of rows before the limit, and whether any rows were omitted. |
| `cutoff` | For `current`, the request turn's start, a [Cutoff](#cutoff). |
| `unassigned` | Present when runs lack a proven spawning turn or run coverage is incomplete. It is excluded from the rows and `total`. |
| `unassigned.runs`, `unassigned.tokens` | The unassigned runs and their total tokens, each a [Measurement](#measurement). |
| `unassigned.reason` | Why the runs are unassigned. |
| `reason` | Present when the report cannot establish turn coverage. |

`completion_duration_ms` measures completed turns. `observed_activity_ms`
measures from the turn start to the last eligible timestamped record and
can include gaps. Token measurements are `input_tokens`, `uncached_input_tokens`,
`cached_input_tokens`, `cache_write_input_tokens`, `output_tokens`,
`reasoning_output_tokens`, and `total_tokens`. The totals include subagent
usage attributed to the row. Work counts are `model_calls`, `tool_calls`,
`failed_calls`, `subagent_runs`, and `subagent_total_tokens`. Model calls, tool
calls and failures count main-log calls only, so a row's `model_calls` excludes
the subagent-run calls that the session's `token-usage` `model_calls` counts.

Row and `unassigned` tokens follow the [token-usage](#token-usage) rules, for
Codex and Claude Code alike. A run's calls, gaps and running total count in the
turn that spawned it, or in `unassigned` when that turn is not proven, so
`subagent_total_tokens` is `recorded` when it is one thread's running total.
The main log's running total covers all turns together and fills no row.
Missing data makes a measurement unavailable only where the work could lie:

- A model call without usage, or without one usage field, affects its own row.
  A subagent-run call or a run that cannot be read affects the row of the
  spawning turn, or `unassigned` when that turn is not proven. The reason names
  the run.
- A main-log record Rundown cannot read could itself start a turn, so it makes
  the tokens and `model_calls` of every row unavailable. So does a Codex log
  with no `token_usage_record`. `subagent_total_tokens` stays available.
- An inline sidechain call in a Claude Code main log belongs to no known turn,
  so it makes every row's tokens unavailable. `model_calls` leaves it out and
  stays available, as does `subagent_total_tokens`.
- A subagent log or thread that cannot be listed, identified or placed against
  the request turn could belong to any turn, so it makes the tokens of every
  row and of `unassigned` unavailable.

Text shows the same measurements, their bases and any coverage reasons.
Ambiguous refs and unavailable current cutoffs use the same exit `1`
outcomes as `overview`.

### Comparing sessions

`rundown compare [--json] <session> <session> [...]` sets 2 to 5 finished
sessions side by side, in the order given. Each ref resolves as for
`overview`; `current` is not accepted. Fewer than 2 refs, more than 5, or
`current` is an invalid invocation (exit `2`).

The comparison shows each session's own report values. It computes no deltas,
percentages or ranking.

| Field | Meaning |
| --- | --- |
| `schema_version` | JSON schema version, `1`. |
| `sessions[]` | One entry per ref, in ref order. |
| `sessions[].session` | That session's identity, a [Session](#session). |
| `sessions[].coverage` | That session's coverage, a [Coverage](#coverage). |
| `findings[]` | One entry per finding, in overview order. |
| `findings[].id`, `findings[].title` | As in overview. |
| `findings[].evidence_commands[]` | One per session, in ref order: that session's overview `evidence_command`. |
| `findings[].rows[]` | One row per measurement name reported by any session. |
| `findings[].rows[].name`, `findings[].rows[].unit` | Measurement name and unit. |
| `findings[].rows[].cells[]` | One per session, in ref order, each a [Compare cell](#compare-cell). |
| `findings[].rows[].differs` | `true` only when every cell holds an available value and the values are not all equal. |
| `findings[].rows[].comparable` | `true` only when every cell holds an available value. `differs: false` means the values are equal only when `comparable` is `true`; with an absent or unavailable cell the row is not comparable and never differs. |
| `recurring` | Tools with repeated failures in several sessions, and the sessions that cannot be counted. |
| `recurring.tools[]` | Each tool that failed at least twice in one main-session turn, Codex thread or Claude Code subagent run in 2 or more covered sessions, sorted by name. Tool names match as recorded; Codex and Claude Code names are not mapped to each other. |
| `recurring.tools[].tool` | The recorded tool name. |
| `recurring.tools[].sessions[]` | Each session where that tool failed at least twice in one main-session turn, Codex thread or Claude Code subagent run, in ref order. |
| `recurring.tools[].sessions[].id` | That session's id. |
| `recurring.tools[].sessions[].repeated_failures` | That tool's failed calls in the turns or runs where it failed at least twice, `derived`. |
| `recurring.tools[].sessions[].evidence_command` | That session's `failed-attempts` evidence command. |
| `recurring.not_covered[]` | Each session whose `failed-attempts` finding is unavailable, in ref order. It counts toward no tool. |
| `recurring.not_covered[].id`, `recurring.not_covered[].reason` | That session's id, and why its `failed-attempts` finding is unavailable. |

Text output renders the same rows: `- <name> (<unit>): <cell> | <cell>`, each
cell its value, `unavailable` or `absent`, followed by `differs` when the row
differs. A final `Recurring repeated failures` section lists each recurring
tool as `- <tool>: [<n>] <repeated_failures> | ...`, `[<n>]` being the
session's position, or states that no tool recurs, then each session that is
not covered as `not covered [<n>] <id>: <reason>`.

If two refs resolve to the same session, Rundown exits `1`. With `--json`,
stdout carries:

```json
{"schema_version": 1, "outcome": "duplicate_session", "session": "<id>", "refs": ["<ref>", "<ref>"]}
```

An ambiguous ref gives the `ambiguous_session` outcome for that ref.

### Streams and exit codes

stdout carries the result. Diagnostics and usage errors go to stderr. On
failure stdout stays empty, except for the JSON ambiguous-session,
cutoff-unavailable and duplicate-session [outcomes](#outcome-json).

| Exit code | Meaning |
| --- | --- |
| `0` | Completed. A report can include unavailable measurements. |
| `1` | The request could not be completed, such as an unknown session, an unknown finding id, or an unreadable log. |
| `2` | Invalid invocation, such as an unknown flag or a missing argument. |

### Outcome JSON

The ambiguous-session, cutoff-unavailable and duplicate-session outcomes exit
`1` and, with `--json`, write one object to stdout:

| Field | Meaning |
| --- | --- |
| `schema_version` | JSON schema version, `1`. |
| `outcome` | `ambiguous_session`, `cutoff_unavailable` or `duplicate_session`. |
| `session` | The ambiguous ref, `current` for an unavailable cutoff, or the session id two compare refs resolve to. |
| `matches[]` | `ambiguous_session` only: at most 10 matching logs, newest last recorded event first. |
| `matches[].id`, `matches[].agent`, `matches[].cwd`, `matches[].last_event_at`, `matches[].log` | As in [listing sessions](#listing-sessions). A match whose log cannot be read carries only `log`. |
| `total` | `ambiguous_session` only: every matching log. |
| `truncated` | `ambiguous_session` only: true when `matches[]` lists fewer than `total`. |
| `reason` | `cutoff_unavailable` only: why the cutoff is unavailable. |
| `refs[]` | `duplicate_session` only: the refs that resolve to the same session, in the order given. |

### JSON shapes

Objects that appear in several JSON results. A field table row that links to a
shape documents every field of that shape below its path, so
`findings[].measurements[].basis` in overview and `finding.measurements[].basis`
in evidence are both the Measurement `basis` field.

#### Session

| Field | Meaning |
| --- | --- |
| `id`, `agent`, `agent_version`, `cwd` | Session identity as recorded by the coding agent. `agent` is `codex` or `claude-code`. |
| `logs[]` | Log files the report covers. |

#### Coverage

| Field | Meaning |
| --- | --- |
| `first_event_at`, `last_event_at` | Earliest and latest recorded timestamps (RFC 3339, UTC). |
| `turns_started`, `turns_completed`, `turns_interrupted`, `turns_without_outcome` | Developer turn counts by established outcome. With `injected_turns`, `null` when unavailable. |
| `turns_reason` | Why the turn counts are `null`; omitted when they are available. |
| `injected_turns` | Injected turns: turns started by input the coding agent wrote, such as a Claude Code background-task notification. Their responses and tool calls still count in every total. |
| `records_read`, `records_skipped` | Log records analyzed, and records that could not be parsed. |
| `cutoff` | Only for `current`: the request turn's start, a [Cutoff](#cutoff). The report covers only records before it. |

#### Cutoff

| Field | Meaning |
| --- | --- |
| `turn_id` | The request turn's id. |
| `at` | Its start time (RFC 3339, UTC). |
| `log`, `line` | Log file and 1-based line of its start record. |

#### Finding

| Field | Meaning |
| --- | --- |
| `id`, `title`, `summary` | Stable id from the [Findings](#findings) table, display title, one-line readable summary. |
| `measurements[]` | Labeled values, each a [Measurement](#measurement). |
| `evidence_command` | Shell-quoted command that returns the finding's supporting records as text. Add `--json` for JSON. |

#### Measurement

| Field | Meaning |
| --- | --- |
| `name` | Measurement name, as listed in the [Findings](#findings) table. |
| `value` | The value, or `null` when unavailable. Fields inside an object value, such as `suggestion_signature`, are described with its finding. |
| `unit` | Unit of the value. |
| `basis` | How the value was established, one of the bases below. |
| `reason` | Why the value is unavailable; omitted when it is available. |

`basis` is one of:

- `recorded`: supplied directly by the session log.
- `derived`: calculated from recorded values.
- `hypothesis`: calculated from recorded values under an assumption the log
  does not record, such as that a subsequent attempt retries its failure.
- `unavailable`: the log lacks the evidence. `value` is `null` and `reason` says why.

#### Evidence item

| Field | Meaning |
| --- | --- |
| `log`, `line` | Log file and 1-based line of the record. |
| `timestamp` | Record timestamp; an empty string when the record has none. |
| `record` | Record type, such as `event_msg:task_complete` or `system:turn_duration`. |
| `detail` | Short detail of at most 300 characters. Longer details are cut to end in `…`. |
| `expected_exit`, `denial_source`, `error`, `exit_code`, `input`, `output_empty` | Optional failure fields of `failed-attempts` and `next-step` items, described under [Evidence JSON](#evidence-json). |

#### Compare cell

| Field | Meaning |
| --- | --- |
| `value` | That session's measurement value, `null` when unavailable or absent. |
| `basis` | That session's measurement basis; omitted when absent. |
| `reason` | Why the value is unavailable; omitted otherwise. |
| `absent` | `true` when that session reports no measurement of that name, such as `failed_calls:<tool>` for a tool it never called. Absent is not zero. |

### Surveying log shapes

`scripts/log-survey.sh <codex|claude>` reports counts and JSON types using a
reviewed schema vocabulary. Repeat `--grep <ERE>` to count raw-line matches
by rendered kind in numbered groups from one read of the selected logs.
A single pattern prints counts without a group heading. Use `--field <path>`
to count field presence or repeated `--where <jq filter>` to count predicate
outcomes in one pass. Use `--kind <ERE>` in any mode to
filter by the rendered kind label. In the default, grep, and field modes,
use `--recent <n>` to survey up to the newest `n` logs. These modes end with
a shared read-count line covering the selected logs before filters.
An invalid grep pattern exits 2 with empty stdout.

Repeat `--by <path>` to count value buckets by rendered kind in one read.
Groups are numbered in argument order and rows sort by kind, then bucket.
Use dot-separated keys and optionally one `--where` to count only records
or blocks for which the predicate yields exactly one `true`. Histogram mode
rejects `--grep`, `--field` and `--recent` with exit 2 and empty stdout.

Add `--block <type>` to evaluate individual content blocks of that exact type.
In block mode, `.` is the block, `text` returns its normalized text, and counts
are grouped by the containing record's rendered kind. Using `--block` without
`--where` exits 2 with empty stdout.

Repeat `--log <jq filter>` to count whole-log predicate outcomes. Add
`--link <parent|root|fork>` (Codex) or `--link main` (Claude Code) to give each
predicate the related logs as `$parent`, `$children` and `$meta`, plus a group
counting links with no target and links with several.

Predicate mode accepts `--jobs <n>` to run up to that many workers (default
one). Python 3 supervises the workers and publishes
counts after validated completion. A limit breach or incomplete worker exits 4
with empty stdout.
[Survey options, limits and output](docs/log-formats.md#surveying-real-logs)
