---
name: rundown
description: Rundown a prior Codex or Claude Code session - time, turns, tokens, cost, tool activity - with the rundown CLI. Use when the user names Rundown ("rundown my last session"), asks how an earlier agent session went, or asks where a session number came from.
---

# Rundown

Rundown locates and reads session logs itself, so every answer comes from `rundown`
output alone: its JSON is the whole source of truth. The
[README](https://github.com/BraveHeart-tex/Rundown#readme) is the contract for fields,
findings and exit codes; `rundown` with no arguments prints usage. Every JSON result
and outcome carries `schema_version`; this skill reads version `1`. Any other version
changed fields incompatibly: say so, answer only from fields the README still defines,
and suggest updating the skill.

## Commands

1. Pick the **session reference** (see [lookup](#session-lookup)).
2. Run `rundown overview --json <ref>` from the user's project directory.
   _Done when_ it exits `0`, or the outcome is handled under [ambiguity](#ambiguity) or
   exit codes below.
3. Report per [result meanings](#result-meanings).
4. On a follow-up asking why or for proof, run an [evidence request](#evidence-requests).
   When the user asks why a session was slow or token-heavy, follow
   [diagnosis](#diagnosis).

`rundown sessions --json [--agent codex|claude-code] [--project <dir> | --all-projects]
[--limit <n>]` lists sessions, newest first, when the user wants to choose one.
`--limit` caps rows; `truncated` true means more exist (`total` counts them).

`rundown compare --json <ref> <ref> [...]` sets 2 to 5 finished sessions side by side
when the user asks how sessions differ; see [comparisons](#comparisons).

Exit `1` without an ambiguous outcome: relay the stderr message. Exit `2`: correct the
invocation against the usage and rerun.

## Session lookup

The session reference is:

- `current` when the user asks about this conversation; see [`current`](#current).
- `last` when the user names no session ("my session", "how did that go").
- The id or id prefix the user gave, or a log path they gave.
- For another directory: the chosen `id` from `rundown sessions --json --project <dir>`.
- For another agent's or project's last session, in any directory: the `id` from
  `rundown sessions --json --agent <agent> --all-projects --limit 1`.
- For "my last N sessions": the first N rows of `rundown sessions --json` after
  dropping rows with `is_live` true (your own live session).

## `last`

`last` is the most recent session in the current directory from the agent you run in,
skipping your own live session. It covers "my last session", "the previous session",
"the session before this one". Codex subagent and review threads, and Claude Code
subagent logs, are not listed and never resolve as `last`; they resolve only by id,
id prefix or log path. For the other agent's last session, pass the first `id`
from `rundown sessions --json --agent <agent>`. Exit `1` on `last` means no prior session
here: say so and offer the `sessions` listing.

## `current`

`current` is your own live conversation, up to the turn that asked for it. Use it only
when the user asks about this conversation ("how is this session going", "what have we
spent so far"). It covers earlier turns; `coverage.cutoff` names where it stops. Say so
when reporting. `"outcome": "cutoff_unavailable"` (exit `1`) means the logs cannot show
where your request turn starts: report its `reason` and do not fall back to another
session.

For Codex, `current` includes a thread's full token usage when its root-session
spawn call precedes the cutoff. Nested runs follow their spawn links to the root.
If any thread cannot be placed, report the reason given for the unavailable session
and subagent totals. `main_thread_total_tokens` stays available.

For Claude Code, `current` includes a subagent run's usage and tool activity when
its spawning call precedes the cutoff. If any run cannot be placed, report the
reason given for the unavailable session and subagent totals and tool findings.

## Result meanings

- Codex root overviews count each included subagent and review thread's own
  tool calls and outcomes. `subagent_tool_calls` counts the attached calls.
  For `current`, inclusion follows the root spawn cutoff. A directly selected
  thread covers its own work. Check the reason when thread coverage makes the
  tool findings unavailable.
- Lead with each finding's `summary`, then the measurements the user asked about.
- `basis` grades each measurement: `recorded` is from the log, `derived` is calculated
  from recorded values, `hypothesis` rests on an assumption the log does not record,
  `unavailable` is absent from the log. Report an unavailable
  measurement as unavailable, with its `reason`.
- `token-usage` never sums only some of the model calls. `model_calls` counts
  every call and `responses` those with recorded usage. When they differ, the
  per-call totals are unavailable: give the `reason`, not a partial figure.
  `main_thread_total_tokens` can stay available when only subagent work has a
  gap; say it covers the main thread alone. A total is `recorded` when it is
  one log's running total and `derived` when summed. A turn row's `model_calls`
  in `rundown turns` counts main-thread calls only.
- `turn-timing` totals the available durations of completed turns. Claude Code can
  derive a duration from the turn start and the final main-thread `end_turn` response
  when the log establishes completion without a duration marker. The longest
  duration carries its own basis. Cite both endpoints for a derived duration.
- `turn-timing` also reports observed activity from each turn start to its last
  eligible timestamped record. It can include gaps between records and covers
  interrupted turns and turns without an outcome. Cite both endpoint records.
  `observed_activity_turns` counts measurable developer turns.
  `total_observed_activity_ms`, `longest_observed_activity_ms`, and
  `longest_observed_activity_turn_id` include injected turns.
  `injected_observed_activity_ms` gives their subtotal. Report unavailable
  aggregates with their reasons.
- `tool-hotspots` names the slowest tool calls and the largest tool results.
  A Claude Code call's duration runs from its `tool_use` record to its
  `tool_result` record, so it includes any permission-prompt wait: a slow
  call can be one the developer took time to approve. A Codex call uses the
  wall time its output records (`slowest_call_ms` is then `recorded`), else
  the same record gap. A Codex call's issuing response is the next usage
  record before its output, so context growth is unavailable for a Codex
  log with calls but no usage records. Image blocks count in
  `image_results` and `image_result_bytes`, not in the character counts.
  `largest_context_growth_call_id` names the result whose step grew the
  next response's input the most, and `largest_carried_tokens` estimates
  how many tokens later responses re-read because of it (a hypothesis). A
  step holding an image is attributed jointly: name every result the
  summary lists, not just the measured one. `context_resets` counts
  compactions or cache resets, which attribute nothing.
- `turn-concentration` names the covered token and observed-activity leaders
  in `top_token_turn_id` and `top_activity_turn_id`. Injected turns qualify,
  and ties use covered start order. `top_token_turn_share` and
  `subagent_token_share` divide by the session's `total_tokens`, including
  covered pre-turn and unassigned usage. `top_activity_turn_share` divides by
  `total_observed_activity_ms`. Shares are derived fractions. Report reasons
  for unavailable measurements. Evidence cites each established leader's
  start and largest proved response by reported tokens, plus the activity
  leader's last eligible record.
- Claude Code session-level `turn-timing` uses the latest covered main-log
  `cost-state`. `model_time_ms` and `tool_time_ms` are recorded source-reported
  API and tool totals. `model_retry_time_ms` is the derived API retry duration
  from the same snapshot. Cite the snapshot line. In `current`, only snapshots
  strictly before the cutoff count. The counters can overlap and need not sum to
  elapsed span. Subagent inclusion is unverified. Report unavailable
  measurements with their reasons.
- For Claude Code, `cost-estimate` uses the latest covered main-log
  `cost-state` total (`recorded`), including subagent usage. In `current`,
  only snapshots before the cutoff count. Evidence cites the snapshot line
  with an empty timestamp when the record has none. If no snapshot is
  covered, older logs can supply a sum of assistant `costUSD` values
  (`derived`). Use the reported reason when the estimate is unavailable.
- Claude Code turn IDs, such as `coverage.cutoff.turn_id` and `longest_turn_id`,
  are the turn-start record's `promptId` when present and its `uuid` otherwise.
  Codex turn IDs are the recorded `turn_id`.
- A failed call is a call whose log records an error or a non-zero exit,
  including routine non-zero exits. `failed_calls` is `derived`: each agent
  has its own failure and deduplication rules. `permission_denials` is
  `recorded`: it counts linked refusal signals.
- `failed-attempts` pairs each failed call with the next call of the same tool in its
  main-session turn, Codex thread or Claude Code subagent run. Call it a
  subsequent attempt. Whether it retries the failure is a hypothesis.
- Treat `expected_nonzero_exits` and `expected_exit: true` as a hypothesis
  based on the captured first shell command line, recorded exit code 1, and
  confirmed empty output. The log cannot establish intent or explain an
  unclassified exit. Rundown keeps classified exits in `failed-attempts`
  and excludes them as triggers for `next-step` and its savings estimate.
- In Claude Code JSON evidence for `failed-attempts` and `next-step`, cite the
  denied result's `denial_source`. The values are `user`, `auto_mode`,
  `safety_check`, and `auto_mode_no_verdict`.
- `retry_overhead_tokens` has basis `hypothesis`: it counts the responses that issued
  subsequent attempts, assuming they were spent on retries. Report it as an estimate.

## Diagnosis

For "why was this slow", "where did the tokens go" or "how do I make it cheaper":

1. Run `rundown overview --json <ref>`. From `turn-concentration`, report
   `top_token_turn_id` with `top_token_turn_share`, `top_activity_turn_id` with
   `top_activity_turn_share`, and `subagent_token_share`. Open each session's
   diagnosis with both leaders, by turn ID and share, even when one turn
   holds both or the session has one turn.
2. Run `rundown turns --json --sort tokens --limit 5 <ref>`, and
   `--sort activity` when the activity leader differs. Per leading row, report
   `total_tokens`, `observed_activity_ms`, `completion_duration_ms`,
   `model_calls`, `tool_calls`, `failed_calls` and `subagent_total_tokens`.
   A leader can be an injected turn: one started by agent-written input, such as
   a background-task notification, not by a developer prompt. Say so.
3. Run the `turn-concentration` `evidence_command` with `--json` and cite the
   leader's start, largest response and last record.
4. Explain contributing factors from the report:
   - Cache writes: `token-usage` `cache_write_input_tokens` over
     `input_tokens`, a derived share; give both values and their basis. A
     zero with a basis other than `unavailable` is a measured zero: report a
     0% share, not a missing one.
   - Cost: `cost-estimate` `source_reported_cost_usd` with its basis.
   - Model versus tool time (Claude Code): `model_time_ms` and `tool_time_ms`.
   - Failures: run the `failed-attempts` `evidence_command` with `--json --limit 1`
     and quote the item's `error` and `input`. `error` is the first line of the
     call's captured output, which can be ordinary output: quote it, and do not
     claim a cause the line does not show.
5. Give the `next-step` `summary` and its evidence as the improvement. Before
   relaying a `suggestion_kind` of `slow_call` or `carried_result`, run the
   `tool-hotspots` `evidence_command` with `--json` and read the call's ranking
   and context-growth notes: a slow call's duration includes any
   permission-prompt wait, and carried tokens are a hypothesis. With no
   suggestion, say the report supports none and skip its evidence; do not
   invent one.

Name the basis for each number. Observed activity spans start to last record
and can include gaps; completion duration covers completed turns only. Report
an unavailable leader, share or measurement with its `reason`. Never read
session logs to fill a gap.

These steps are the whole diagnosis. Each measurement carries its basis, so
cite it without further evidence requests, and never add `--limit 0`. The one
optional request: to cite where the recorded cost or `model_time_ms` and
`tool_time_ms` came from, run `rundown evidence --json <ref> cost-estimate`:
its one item is the snapshot behind all three. Do not search `turn-timing`
evidence for it.

## Comparisons

- Report each row's cells per session; `differs` only says the values are unequal.
  `differs: false` means equal only when `comparable` is `true`; a row with an absent or
  unavailable cell is not comparable, so do not call it equal.
- An `absent` cell means that session reports no such measurement, not zero.
- `recurring.tools` lists tools that failed at least twice in one turn or Claude Code subagent
  run in 2+ sessions. Name any `recurring.not_covered` session, which could not count
  toward recurrence.
- Name coverage gaps (interrupted turns, unavailable cells) before stating a difference.
- Leave judgments about which session was more efficient to the user.
- `"outcome": "duplicate_session"` (exit `1`): two refs name one session; ask for another.

## Ambiguity

`"outcome": "ambiguous_session"` (exit `1`) means the reference matched several
sessions. Show each match's `id`, `agent`, `cwd` and `last_event_at`, ask the user which
one, then rerun with that `id`. When `truncated` is true, say `total` sessions matched and
offer a longer prefix.

## Evidence requests

Run the finding's `evidence_command` with `--json` inserted after `evidence`
(`rundown evidence --json <session> <finding-id>`). Answer from its `evidence[]`
items, citing each `log`, `line` and `detail`. It returns at most 20 items; when
`truncated` is true, say it shows that many of `total`, and add `--limit 0` only if the
answer needs every item.
