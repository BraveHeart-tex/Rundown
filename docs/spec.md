# Rundown MVP specification

## Problem Statement

When a Claude Code or Codex session feels slow or token-heavy, a developer has to piece together what happened from the agent's account and its local logs. That makes it hard to distinguish measured elapsed time and usage from plausible explanations, especially when tool calls fail or the agent tries several approaches. An agent asked to investigate faces the same problem. Reading raw logs or exploring unrelated sessions can consume substantial context before it has an answer.

## Solution

Rundown is a local-first profiler distributed as `rundown`. Developers and coding agents can get a compact overview of a finished session or compare a few explicitly selected sessions. The overview shows where elapsed time and reported tokens concentrated, highlights evidence of repeated tool failures, and suggests one next step when the evidence warrants it. The caller can request evidence for a specific finding.

**Agent acceptance criterion:** After one-time setup, either Claude Code or Codex can use a short set of discoverable instructions to turn a clear request naming Rundown into an overview for the intended session or sessions. The documented API supports a direct path from the reference to the overview, without requiring a broad session listing, raw log reads, or trial and error to interpret the results. The report identifies its coverage, measurements, notable findings, and how to retrieve supporting evidence.

## User Stories

1. As a developer, I want to find and analyze a finished session directly, so that I can investigate without involving a coding agent.
2. As a developer, I want to ask Claude Code or Codex to use Rundown in ordinary language, so that I can delegate a session investigation.
3. As a coding agent, I want short instructions that explain the API and its result meanings, so that I can use Rundown with little context.
4. As a coding agent, I want to pass a clear session reference and get its overview directly, so that I can answer without exploring unrelated history.
5. As a developer, I want “my last session” to resolve within the current project and requesting coding agent, so that the result concerns the work I meant.
6. As a developer, I want to explicitly select another project, agent, or session, so that I can investigate work outside the default scope.
7. As a developer, I want a short list of plausible matches when a reference is ambiguous, so that I can choose the intended session.
8. As a developer, I want resumed work in the same conversation grouped into one session, so that I can investigate its full history.
9. As a developer, I want the first-to-last elapsed span and individual turn timing distinguished, so that a gap between turns does not masquerade as slow agent work.
10. As a developer, I want to explicitly request completed work in the current conversation, so that I can investigate what happened before this analysis request.
11. As a coding agent, I want the report to identify what it covers or indicate that a current-conversation cutoff is unavailable, so that I can accurately explain its limits.
12. As a developer, I want past sessions with interrupted final turns to be analyzable, so that I can investigate work that stopped unexpectedly.
13. As a developer, I want to see where elapsed time and reported token usage concentrated, so that I can decide what to investigate first.
14. As a developer, I want source-reported cost estimates clearly labeled when present, so that I can interpret the dollar figure correctly.
15. As a developer, I want repeated failed tool calls and subsequent attempts surfaced, so that I can identify friction my workflow introduced.
16. As a coding agent, I want to distinguish recorded and derived values from hypotheses and unavailable measurements, so that I can relay findings with the right level of certainty.
17. As a developer, I want one evidence-backed next step when available, so that I can try a targeted improvement on the next run.
18. As a developer, I want to compare a few explicitly selected finished sessions side by side, so that I can see whether a pattern recurs or changed after an adjustment.
19. As a coding agent, I want comparisons to retain each session's evidence and coverage gaps, so that I can describe differences without assuming equivalent measurement or work.
20. As a developer or coding agent, I want to retrieve evidence for an individual finding, so that I can verify a claim without loading the transcript.
21. As a developer, I want Rundown's analysis to run on-device, so that profiling my sessions needs no external analysis service.

## Implementation Decisions

- Support Claude Code and Codex local session logs. A session follows the conversation identity provided by its coding agent. Resuming the same conversation continues that session.
- The normal scope is a finished session or a few explicitly selected finished sessions. A current-conversation report is available on explicit request only when the logs establish a reliable cutoff before the request. State the portion covered. If the cutoff is unclear, report that the analysis is unavailable.
- A past session with an interrupted final turn remains analyzable. Include available recorded token usage and tool activity. Flag known interruptions, exclude interrupted turns from completed-turn duration comparisons, and show an unknown outcome when the evidence does not establish one.
- For “my last session,” select the most recent eligible prior session in the current project from the requesting coding agent. Respect explicit selections. Return plausible matches if a reference remains ambiguous so the developer can choose.
- Keep the default overview compact. Include elapsed span, turn timing, token usage, source-reported cost estimate, and tool activity wherever the evidence supports those measurements. Distinguish first-to-last elapsed span from individual turn timing. Mark missing measurements unavailable. A source-reported cost estimate is approximate and comes directly from the source log.
- Distinguish recorded values, derived values, and hypotheses. Surface repeated failed calls and subsequent attempts when observable. Identify permission-related retries and attribute token overhead to a retry only where the evidence supports those claims. Present potential savings as a hypothesis.
- Compare measurable differences and recurring patterns while preserving per-session coverage and evidence. Leave judgments about relative efficiency to the developer.
- Give developers direct access to the same findings, evidence, and limitations that coding agents can access. Run analysis on-device. Return targeted evidence on request. Evidence retrieved by a coding agent may enter that agent's model context.
- Provide a documented agent API and discoverable usage instructions. The API transport and internal module design are open implementation choices.

## Testing Decisions

- Exercise externally visible behavior through Rundown's public interface with representative Claude Code and Codex log fixtures. Verify session resolution, overview, comparison, and evidence retrieval through that interface. Rundown has no existing application code or test suite to reuse.
- For both sources, verify the direct overview path from a clear reference and evidence retrieval for a finding. Verify that an ambiguous reference returns a short set of plausible matches and respects the developer's selection.
- Check the most recent eligible prior session default and explicit project, agent, and session selections. Cover a resumed conversation, an interrupted turn, an unknown turn outcome, and a current conversation with and without a reliable cutoff.
- Verify that supported time and token measurements survive provider-specific log shapes, including repeated usage records or cumulative counts. Check that a recorded duration stays distinct from a derived elapsed span, and that missing timing or cost appears as unavailable.
- Verify that a report surfaces logged failures and later attempts while keeping uncertain relationships and potential savings labeled as hypotheses. Verify a side-by-side comparison of explicitly selected sessions with different evidence coverage.
- After setup, try a natural-language request naming Rundown in each supported coding agent. Verify that a clear request reaches the correct overview without broad discovery or raw logs, and that the same findings and evidence are usable directly by a developer.

## Out of Scope

- Live profiling of work in progress.
- CPU, memory, disk I/O, and network profiling.
- Rundown-generated dollar estimates, reconciliation to actual charges, and automated relative-efficiency judgments.
- Automatic invocation when the developer does not name Rundown.
- A dedicated dashboard or external analysis service.

## Further Notes

Local log discovery found token usage and tool activity in both sources. Explicit timing and failure coverage vary, and a log can contain multiple representations of the same usage. A subsequent attempt may be observable even when its causal relationship to an earlier failure is uncertain. Permission and approval coverage varied in the samples. Those limitations shape the report's evidence labels and coverage indicators.

