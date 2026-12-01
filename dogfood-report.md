# Rundown dogfood report

Date: 2026-11-30. Binary built from `main` at `780be3f` (`go build -o $S/rundown ./cmd/rundown`; `rundown` is not on PATH).
`$S` = session scratchpad. Corpus: 530 Claude Code logs (CC 2.1.3xx), 41 Codex rollouts (0.169.0-alpha).
Independent auditors: `$S/audit_cc.py`, `$S/audit_codex.py` (pure JSON parsing, no rundown code).

## 1. Verdict

Partially. The plumbing is solid: lookup, `last`/`current`, ambiguity, compare, exit codes and streams
all behave as the README says, and on every main-thread session I audited the token, tool, failure
and retry numbers matched my independent counts exactly. But the MVP promise is "where elapsed time
and tokens concentrated", and for Claude Code (93% of sessions here) Rundown cannot say where time
went: zero of 526 logs contain `system:turn_duration`, so every CC turn is "without outcome" and
turn timing is always unavailable. It also reports CC cost as unavailable while 525/526 logs record
a session-scoped `cost-state.totalCostUSD`. Codex forked subagent logs are miscounted (parent history
replayed as the subagent's own turns, turn time 7x the elapsed span), and Codex `last` can resolve to
a subagent thread. CC subagent tokens (separate files) are silently dropped. The blind-agent path
works for "my last session" in one call, but fails for "my last Codex session" when no Codex session
exists in the cwd: there is no way to discover another project without reading raw logs.

## 2. Promise table

Sources: S = `docs/spec.md`, R = `README.md`, K = `skills/rundown/SKILL.md`.

| #   | Promise                                                                            | Src | Result                   | Evidence                                                                                                                |
| --- | ---------------------------------------------------------------------------------- | --- | ------------------------ | ----------------------------------------------------------------------------------------------------------------------- | -------- | ------------------------ |
| A   | Agent acceptance: clear ref to overview without listing, raw logs, trial and error | S   | partial                  | P1 tasks 1-3, 6: 1 call each. Task 5 failed blind (see section 5)                                                       |
| 1   | Developer finds and analyzes a finished session directly                           | S1  | pass                     | `rundown overview bed998fd` text, 3 KB                                                                                  |
| 2   | Ask agent in ordinary language                                                     | S2  | partial                  | Skill works when installed; not installed here, binary not on PATH                                                      |
| 3   | Short instructions explain API and meanings                                        | S3  | partial                  | SKILL.md 100 lines; gaps D3, D5, D6                                                                                     |
| 4   | Clear ref gives overview directly                                                  | S4  | pass                     | `overview --json last` exit 0, 6.5 KB                                                                                   |
| 5   | "My last session" resolves in project + requesting agent                           | S5  | partial                  | CC pass (skips live `67efa4ed`). Codex fail: resolves to subagent (B2)                                                  |
| 6   | Explicitly select project, agent, session                                          | S6  | partial                  | `sessions --project/--agent` work; `overview` has no `--project`; no cross-project discovery                            |
| 7   | Short list of plausible matches when ambiguous                                     | S7  | pass                     | `overview --json 01a228` exit 1, 10 matches newest first                                                                |
| 8   | Resumed work grouped into one session                                              | S8  | untested                 | No resumed session on this machine (no multi-version logs, no repeated ids, Codex multi-`session_meta` files are forks) |
| 9   | Elapsed span vs turn timing distinguished                                          | S9  | fail (CC) / pass (Codex) | CC: 0 `turn_duration` in 526 logs; Codex `01a228c2`: 33 timed turns                                                     |
| 10  | Request completed work in current conversation                                     | S10 | pass                     | `overview --json current` cutoff = line 4, my prompt (`promptId 1c4af6bf`)                                              |
| 11  | Report coverage or cutoff unavailable                                              | S11 | pass                     | `env -u CLAUDECODE ... overview --json current` exit 1, `cutoff_unavailable` JSON                                       |
| 12  | Interrupted final turns analyzable                                                 | S12 | pass                     | `555b029b`, `f652ea40`, `5cf89eba`: interrupted=1, match audit (lines 30, 275, 256)                                     |
| 13  | See where time and tokens concentrated                                             | S13 | fail                     | Only session totals; no per-turn tokens; CC has no turn timing                                                          |
| 14  | Source-reported cost labeled when present                                          | S14 | fail (CC)                | Cost present in `cost-state` but reported unavailable (B3)                                                              |
| 15  | Repeated failures and subsequent attempts surfaced                                 | S15 | pass                     | `bed998fd` failures at 184/434/458, attempts 188/436/460 match audit                                                    |
| 16  | Recorded/derived/hypothesis/unavailable distinguished                              | S16 | partial                  | Mostly right; cost reason false (B3); `permission_denials` `recorded` vs counts `derived` (D9)                          |
| 17  | One evidence-backed next step                                                      | S17 | partial                  | Correct per rules; 97% are "Check why Bash fails", unactionable (section 6)                                             |
| 18  | Compare a few selected finished sessions                                           | S18 | pass                     | `compare --json 3d91751e b84319b3 4b7319a3` exit 0                                                                      |
| 19  | Comparisons keep evidence and coverage gaps                                        | S19 | pass                     | `evidence_commands[]`, `not_covered` with synthetic log                                                                 |
| 20  | Evidence for an individual finding                                                 | S20 | partial                  | Works; but no evidence for turn counts, and up to 48 KB (section 5)                                                     |
| 21  | Runs on-device                                                                     | S21 | pass                     | No network use observed; pure file reads                                                                                |
| R1  | Id looked up under `$CODEX_HOME` / `$CLAUDE_CONFIG_DIR`                            | R   | pass                     | `CODEX_HOME=$S/codexhome ... overview` found synthetic log                                                              |
| R2  | Full id wins over prefix                                                           | R   | pass                     | `01a228c2` ambiguous (2 logs); full id resolves                                                                         |
| R3  | Unique prefix resolves                                                             | R   | pass                     | `overview --json 01a228c2-5726` exit 0                                                                                  |
| R4  | `last`: cwd match, requesting agent, excludes live                                 | R   | partial                  | CC pass; Codex picks subagent (B2)                                                                                      |
| R5  | No eligible `last` exits 1                                                         | R   | pass                     | empty dir: exit 1, "no prior claude-code session"                                                                       |
| R6  | `current` cutoff = start of last turn                                              | R   | pass                     | cutoff line 4 is the user record with `promptId` = `turn_id`                                                            |
| R7  | Cutoff-unavailable conditions                                                      | R   | partial                  | "no requesting agent" tested; other 4 untested (no such live state)                                                     |
| R8  | `evidence_command` for current names `current`                                     | R   | pass                     | `rundown evidence current elapsed-span`                                                                                 |
| R9  | Resolved id/prefix gives full-id `evidence_command`                                | R   | pass                     | `bed998fd` -> `rundown evidence bed998fd-ca07-... elapsed-span`                                                         |
| R10 | Ambiguous: list, exit 1, at most 10, newest first                                  | R   | pass                     | 10 of 17 in JSON, ordered by `last_event_at` desc; no total field (B7)                                                  |
| R11 | Text and JSON render same findings                                                 | R   | pass                     | all 7 summaries and all measurement names of `bed998fd` found in text                                                   |
| R12 | `sessions` newest first                                                            | R   | pass                     | `jq '[.sessions[].last_event_at]                                                                                        | .==(sort | reverse)'` true (2 dirs) |
| R13 | Exact cwd, cleaned, subdirs excluded                                               | R   | pass                     | parent dir 0; `./`, trailing `/`, `../rundown/./cmd/..` all 24                                                          |
| R14 | Unknown `--agent` exits 2                                                          | R   | pass                     | `sessions --agent gemini` exit 2                                                                                        |
| R15 | CC subagent logs not listed                                                        | R   | pass                     | no `subagents/` path in listings                                                                                        |
| R16 | Unreadable log skipped with stderr warning                                         | R   | pass                     | chmod 000 synthetic log: warning, exit 0                                                                                |
| R17 | No matches: exit 0, empty array / `No sessions.`                                   | R   | pass                     | `sessions --project /nonexistent` 20 B; empty dir text `No sessions.`                                                   |
| R18 | Coverage turn counts by recorded outcome                                           | R   | partial                  | CC `<task-notification>` counted as turns (B5); Codex forks (B1)                                                        |
| R19 | Findings in fixed order                                                            | R   | pass                     | same 7 ids in same order in every scanned overview (563)                                                                |
| R20 | Codex totals = max cumulative, `recorded`                                          | R   | pass                     | `01a228c2`: 7989084 = max `total_token_usage` over 102 events                                                           |
| R21 | CC usage deduped per message id                                                    | R   | pass                     | `bed998fd` 8788014/35081 = audit = `cost-state.modelUsage` opus                                                         |
| R22 | CC reasoning unavailable when some lack thinking count                             | R   | pass                     | `5cf89eba`: "only 24 of 25 responses record thinking tokens"                                                            |
| R23 | "Current Claude Code logs record [no cost]"                                        | R   | fail                     | 525/526 logs have `cost-state.totalCostUSD` (B3)                                                                        |
| R24 | CC `tool_calls` / `failed_tool_items` definitions                                  | R   | pass                     | `254581ce`: 158 calls, 1 failed; audit equal                                                                            |
| R25 | Failure-to-attempt timing                                                          | R   | pass                     | `bed998fd`: 12841 total, 6222 max; audit equal                                                                          |
| R26 | Permission denial by content prefix                                                | R   | pass                     | `f652ea40`, `5cf89eba`, `10b285cc`: 1 denial each; audit equal                                                          |
| R27 | `retry_overhead_tokens` per distinct message                                       | R   | pass                     | `bed998fd` 481021, `dc2947b8` 86589; audit equal                                                                        |
| R28 | `next-step` rules and tie-break                                                    | R   | partial                  | check-why variant correct (`bed998fd`); pre-approve variant untested: no session has 2+ denials in one turn             |
| R29 | Codex failures: `item.status` failed or exit header                                | R   | pass                     | `01a228c2` 3 items; `019de782` 6 exit-code failures; audit equal                                                        |
| R30 | Codex denial/overhead fields unavailable                                           | R   | pass                     | `01a228c2` failed-attempts                                                                                              |
| R31 | Compare 2-5, ref order, `current` exit 2                                           | R   | pass                     | 1 ref, 6 refs, `current` all exit 2                                                                                     |
| R32 | `absent` is not zero                                                               | R   | pass                     | `calls:Write` `[absent, absent, 2]`                                                                                     |
| R33 | `differs` only when all cells available and unequal                                | R   | pass                     | `total_failure_to_subsequent_attempt_ms` `[12841, 15165, unavailable]` -> false                                         |
| R34 | `recurring.tools`, `not_covered`                                                   | R   | pass                     | Bash in `bed998fd`+`d0c6a6ea`; synthetic log not covered                                                                |
| R35 | `duplicate_session` exit 1 with JSON                                               | R   | pass                     | `compare --json bed998fd bed998fd-ca07-...` 165 B, exit 1                                                               |
| R36 | stdout empty on failure except 3 outcomes                                          | R   | pass                     | 16 error cases (section 3 of method); text-mode outcomes 0 B                                                            |
| R37 | Exit codes 0/1/2                                                                   | R   | pass                     | unknown session/finding/foreign/empty/unreadable/missing path 1; flags/args 2                                           |
| K1  | `rundown` with no args prints usage                                                | K   | pass                     | usage on stderr, exit 2                                                                                                 |
| K2  | For the other agent's last, take first id of `sessions --agent`                    | K   | fail                     | For Codex this can be a subagent thread (B2)                                                                            |

## 3. Bugs

### B1 - Codex forked subagent logs count the parent's replayed history (high)

- Repro: `rundown overview --json 01a228dd-5d0e-7b30-8639-904b4984bdda`
- Actual: `turns_started` 21, completed 20, interrupted 1, `tool_calls` 38,
  `total_turn_duration_ms` 432022 while `elapsed_ms` is 64601.
- Log: `~/.codex/sessions/2026/11/29/rollout-2026-11-29T22-52-06-01a228dd-5d0e-....jsonl`.
  Line 1 `session_meta` has `source.subagent` and `forked_from_id` = parent; line 2 is the parent's
  `session_meta`. Lines 3-236 replay parent turns, all stamped 19:52:06.65. The subagent's own work
  is one turn, `task_started` line 237 to `task_complete` line 299, with 9 tool calls.
- Expected: R "Turn counts by recorded outcome" for this session; S9 "a gap between turns does not
  masquerade as slow agent work". `docs/log-formats.md:34` already notes forks embed the parent.
- Tokens are correct (all `token_count` events are after line 249).
- Also `01a228d7-606b-...`: span 69557 ms, turn total 308795 ms.

### B2 - Codex `last` and `sessions` include subagent threads (high)

- Repro: `cd /Users/bora/projects/liftlog && env -u CLAUDECODE -u CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID=01a2186f-015e-7350-87d1-b78c00870b9e rundown overview --json last`
- Actual: `01a21876-679e-...`, whose line 1 `session_meta.payload.source` is `{"subagent": ...}`.
- Expected: prior main session `01a20eab-e88a-...` (S5 "the work I meant"; K "my last session").
- 22 of 41 Codex logs are subagent threads; 12 of 17 rows in the `agent-lens` listing.
- R excludes only Claude Code subagent logs, so this is both a bug against S5 and a README gap.

### B3 - Claude Code cost reported unavailable though the log records it (high)

- Repro: `rundown overview --json bed998fd` -> `source_reported_cost_usd` unavailable,
  reason "this Claude Code log records no costUSD".
- Log: `~/.claude/projects/-Volumes-T7-Projects-meddies/bed998fd-....jsonl:466,469`,
  `type: cost-state`, `totalCostUSD` 3.6044583, same `sessionId`.
- 525 of 526 CC logs contain `cost-state`. Its `modelUsage` for the main model equals Rundown's
  derived totals exactly on `bed998fd` (8788014 in / 35081 out) and `254581ce` (31311983 / 79989),
  so it is session-scoped, not process-wide.
- Expected: S14 "source-reported cost estimates clearly labeled when present"; R23 claim is wrong.
- `cost-state` also records `totalAPIDuration` and `totalToolDuration`, unused.

### B4 - Claude Code subagent logs silently dropped from token totals (medium-high)

- Repro: `rundown overview --json 5cf89eba-ead0-4d52-a7be-ce38425d7882`
- Actual: `session.logs` lists only the main log; input 2067150, output 25599; no coverage note.
- `5cf89eba/subagents/agent-a86f....jsonl` and `agent-acb4....jsonl`: 4 responses each,
  186862 + 184066 tokens. `cost-state.modelUsage` (main log, last record) shows 2328832 in /
  40397 out for the main model.
- 41 of 530 CC sessions have `subagents/` directories (93 logs).
- Expected: S13 token concentration; S16 mark what is missing. R says totals include "subagent
  messages written to the same log" but never says separate subagent logs are excluded;
  only `docs/log-formats.md` does.

### B5 - `<task-notification>` records counted as developer turns (medium)

- Repro: `rundown overview --json 10b285cc-60a9-4d29-b39f-ebbf90371b3c` -> `turns_started` 3.
- Log: `~/.claude/projects/-Volumes-T7-Projects-liftlog/10b285cc-....jsonl:94` is a main-thread
  user record whose text starts `<task-notification>`, 33 h after line 57. It also stretches
  `elapsed_ms` to 122625091 (34 h).
- Expected: R "Turns start at a prompt the developer sends on the main thread."
- Corpus: 135 `<task-notification>` vs about 1400 real prompts are counted as turn starts
  (`jq` classification over all CC logs).

### B6 - Claude Code turn timing is always unavailable on current versions (high, gap)

- Repro: any CC session, e.g. `rundown overview --json bed998fd` -> "Turn durations are unavailable."
- `jq 'select(.type=="system")|.subtype'` over 526 logs: 0 `turn_duration`; 1557
  `stop_hook_summary`, 7 `api_error`, 4 `local_command`. 45 sampled sessions: 113 turns, 0 completed.
- README says "Many Claude Code logs record no turn durations" (consistent wording, but in practice
  it means all). S9 and S13 fail for CC.
- `bed998fd`: `stop_hook_summary` at lines 392, 418, 464 closes each of its 3 turns (starts at 4,
  395, 421); this works only when Stop hooks are set up, so it cannot be the only signal.

### B7 - Ambiguous JSON truncates to 10 with no total (low)

- Repro: `rundown overview --json 01a228` -> `matches` length 10; stderr says "matches 17 logs ... (7 more)".
- R documents "at most 10", so it is consistent, but JSON has no `total` or `truncated` field and the
  agent cannot tell the list is incomplete.

### B8 - Codex turn total slightly exceeds elapsed span (low)

- `01a228d7-60e3-...`: span 5496 ms, turn total 5537; `01a228ce-4f34-...`: 3056 vs 3060.
- `task_complete.duration_ms` is clocked from before the first logged record. Harmless, but a reader
  sees turn time > wall time. Document or clamp.

### B9 - `current` on a first turn reports a 6 ms span (low)

- Repro: `rundown overview --json current` on turn 1 -> 0 turns, `elapsed_ms` 6 `derived`, from two
  `queue-operation` records (lines 2-3). The summary implies work happened. Should say nothing to analyze.

## 4. Doc gaps

- D1 R "current Claude Code logs record none" (cost): false for CC 2.1.3xx (`cost-state`).
- D2 R "Many Claude Code logs record no turn durations": should say current versions record none.
- D3 R and K are silent on Codex subagent/forked threads; K tells agents to take the first id from
  `sessions --agent`, which may be a subagent.
- D4 R does not say separate CC subagent logs are excluded from totals (only `docs/log-formats.md`).
- D5 K "`differs` only says the values are unequal" omits that `false` also means "some cell
  unavailable or absent". `false` does not mean equal.
- D6 `sessions` lists the live session first, unmarked, while `last` excludes it. K does not warn
  when an agent builds "my last 3 sessions" from the listing.
- D7 `coverage.cutoff.turn_id` and `longest_turn_id` for CC are `promptId`; undocumented.
- D8 No cross-project discovery documented: K's `--project <dir>` assumes the agent knows the dir.
- D9 `permission_denials` is `recorded` while `failed_calls` is `derived`; both count records matching a
  rule. Define why, or make it consistent.
- D10 "Failed" includes harmless non-zero exits (grep no-match exit 1, `bed998fd:458`), so "Check
  why Bash fails" overstates. Document that failure = `is_error`, not "something went wrong".
- D11 `evidence` output size is unbounded (48 KB for `token-usage` on `254581ce`); R calls it targeted.

## 5. Agent-UX friction (Phase 1, blind, SKILL.md only)

| Task                                | Calls     | Trial and error                                                                                                                 | Could explain without guessing?                                                                       |
| ----------------------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| 0. Setup                            | 2         | `rundown` not on PATH; built from source                                                                                        | n/a                                                                                                   |
| 1. Rundown my last session          | 1         | none                                                                                                                            | Mostly. "2 turns, 0 completed, 2 without outcome" for a finished session needed the README to explain |
| 2. Why slow / token-heavy, prove it | 2         | none                                                                                                                            | No. Evidence lists per-response totals; turn-timing evidence is `[]`. Nothing says which turn or why  |
| 3. How is this conversation going   | 1         | none                                                                                                                            | Yes. Empty (turn 1), cutoff named correctly                                                           |
| 4. Compare last 3 in this project   | 2         | had to notice the live session is row 1 of `sessions` and skip it                                                               | Partly. `calls:Write` `differs:false` for `[absent, absent, 2]` surprised me until README             |
| 5a. Last Codex session              | 7, failed | `--agent codex` empty here; tried other dir; `overview --project` exit 2; had to read `~/.codex/sessions/**` `session_meta.cwd` | n/a, broke the no-raw-logs rule                                                                       |
| 5b. Another project via `--project` | 2         | none once dir known                                                                                                             | Yes                                                                                                   |
| 6. Ambiguous and unique prefix      | 2         | none                                                                                                                            | Yes, but 10 of 17 matches with no total in JSON                                                       |

Total about 19 calls; tasks 1, 3, 6 meet the pass condition, task 5a fails it.

## 6. Usefulness gaps and follow-ups (ranked)

1. CC "where did time go" is unanswerable. Derive turn duration from prompt to the last record of the
   turn (`derived`), or use `stop_hook_summary` when present. Use `cost-state.totalAPIDuration` and
   `totalToolDuration` to split model time from tool time.
2. Read CC `cost-state.totalCostUSD` as the source-reported cost. Dollars were the first thing I wanted.
3. Per-turn breakdown: tokens, responses, tool calls and duration per turn, plus the top turn. Totals
   alone do not show concentration (S13). 98% of input on `bed998fd` is cache reads; show uncached
   input and cache writes separately, since cost is driven by those.
4. Make failures actionable: evidence should carry the first line of the error and the tool input
   summary (redacted), and separate harmless exits. The 3 Bash failures in `bed998fd` were a lint
   error, a shell syntax error and a grep with no match; "Check why Bash fails" (97 of 103
   suggestions in 563 sessions) does not help.
5. Include subagent work for both agents, with its own coverage line. Exclude fork replay (B1).
6. Discovery: `sessions --all-projects` (or list cwds), `--limit N`, and an `is_live` flag. 215
   sessions in one listing is 66 KB.
7. Evidence for coverage (turn starts and their outcome records) so turn counts can be verified.
8. Bound evidence output (`--limit`, or the top N by size) for agent context.

Questions I had that Rundown could not answer: which turn cost the most; how much was subagents;
what failed and why; how much time was model vs tools; what this session cost in dollars.

## 7. Proposed GitHub issues (not created)

### 1. Codex forked subagent logs count replayed parent turns

Body: A Codex subagent rollout starts with its own `session_meta` (with `forked_from_id`) followed by
the parent's, then replays the parent's turns. Rundown counts those as the subagent's own.
Repro: `rundown overview --json 01a228dd-5d0e-7b30-8639-904b4984bdda` gives 21 turns, 38 tool calls
and 432022 ms of turn time inside a 64601 ms span; the subagent's own work is lines 237-299
(1 turn, 9 calls). Acceptance: forked logs report only records after the fork point; turn total
never exceeds elapsed span for forks; a fixture covers a fork.

### 2. Exclude Codex subagent threads from `last` and `sessions`

Body: 22 of 41 Codex rollouts here are subagent threads (`session_meta.payload.source.subagent`).
From Codex in `/Users/bora/projects/liftlog`, `last` resolves to subagent `01a21876` instead of main
session `01a20eab`. Acceptance: subagent threads are not listed or chosen by `last` (match CC
behavior), still resolvable by explicit id; README and SKILL updated.

### 3. Report Claude Code `cost-state.totalCostUSD` as source-reported cost

Body: 525/526 CC logs carry `cost-state` with `totalCostUSD`; its `modelUsage` matches Rundown's
derived token totals exactly for sessions without subagents, so it is session-scoped. Rundown says
"this Claude Code log records no costUSD". Acceptance: cost-estimate uses the last `cost-state`
(basis `recorded`), README line on current CC logs corrected, evidence cites the record.

### 4. Claude Code turn timing unavailable on every current log

Body: 0 of 526 CC logs contain `system:turn_duration`, so turn timing is always unavailable and S9
fails for CC. Proposal: derive duration from the prompt to the turn's last record (`derived`), use
`stop_hook_summary` as a completion signal when present, and say which was used. Update README's
"many logs" wording either way.

### 5. Count Claude Code subagent logs or flag their absence

Body: Newer CC writes subagents to `<id>/subagents/*.jsonl`; Rundown ignores them. `5cf89eba` misses
370928 subagent tokens (about 18%). 41/530 sessions affected. Acceptance: either include them in
totals with their own coverage, or add a coverage field such as `subagent_logs_not_read: 2`; README
states which.

### 6. Do not count `<task-notification>` records as developer turns

Body: Background-task notifications are main-thread user records. `10b285cc` line 94 counts as a
third turn 33 h after the work. 135 such records across the corpus. Acceptance: they do not start
turns; README lists which injected prompts are ignored.

### 7. Ambiguous-session JSON should state the match total

Body: `overview --json 01a228` returns 10 matches with no hint that 17 exist (stderr has it). Add
`total` (or `truncated: true`). Acceptance: README example updated.

### 8. Make next-step and failure evidence actionable

Body: 97 of 103 suggestions across 563 sessions are "Check why Bash fails". Evidence lists call ids
only. Add the first error line and a short input summary (redacted) to failed-attempts evidence, and
classify common harmless non-zero exits (grep/rg no match). Acceptance: `rundown evidence <id>
next-step` shows what failed without reading the log.

### 9. Per-turn breakdown in overview

Body: S13 asks where time and tokens concentrated; overview gives only totals. Add the top turn by
tokens and by duration (with turn id and evidence), and uncached vs cache-read input.

### 10. Session discovery and listing limits for agents

Body: An agent cannot find a Codex session unless it knows the project dir; `sessions` has no limit
(66 KB for 215 sessions) and marks no live session. Add `--limit`, an all-projects mode, and an
`is_live` field. Update SKILL for "last N sessions".

### 11. SKILL and README wording fixes

Body: (a) `differs: false` does not mean equal when a cell is unavailable or absent; (b) CC `turn_id` is
`promptId`; (c) `permission_denials` basis vs other counts; (d) "failed" means `is_error`/non-zero exit,
not necessarily an error; (e) document that `current` on turn 1 has nothing to report;
(f) Codex `duration_ms` can exceed the logged span by a few ms.
