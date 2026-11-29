# Rundown product discovery

## Product

- Product name is Rundown. The CLI and repository are named `rundown`.
- Rundown is a local-first profiler for coding agent performance and cost, initially targeting Claude Code and Codex.
- Human developers and coding agents are first-class users. Developers should be able to ask their agents to investigate session efficiency and return evidence-based recommendations.
- Discoverability, concise results, and reliable interpretation are product requirements for agent users.

## Agreed MVP

### Session scope

- The MVP analyzes finished sessions. On explicit request it can also analyze completed turns in the current conversation if the logs establish a reliable cutoff before the analysis request. The report states its coverage. If the cutoff is unclear, Rundown says the report is unavailable.
- The MVP supports single-session analysis and side-by-side comparison of a few explicitly selected finished sessions. Findings retain their session evidence and show gaps in log coverage.
- Resuming the same conversation continues the same session. The report distinguishes first-to-last elapsed span from individual turn timing where the logs support it.
- A historical session remains analyzable if its final turn was interrupted. Include recorded token usage and tool activity, flag known interruptions, and exclude interrupted turns from completed-turn duration comparisons. Show the outcome as unknown when the log does not establish it.

### Reports and evidence

- The default report highlights where elapsed time and reported tokens concentrate. It suggests one next step when the evidence warrants it and presents potential savings as a hypothesis.
- The MVP prioritizes workflow friction from repeated failed tool calls, including permission-related retries where the evidence supports that interpretation. Show recorded failures, subsequent attempts, and available timing. Attribute token overhead to a retry only when the evidence supports that attribution.
- Findings distinguish recorded values, derived values, and hypotheses. Measurements with missing evidence are marked unavailable.
- The MVP covers elapsed time, reported token usage and source-reported cost estimates, and recorded tool activity.
- The MVP reports token usage for Claude Code and Codex wherever available. Dollar estimates are shown only when supplied by the source log and are marked unavailable otherwise.
- Side-by-side reports highlight recurring patterns and measurable differences. They expose differences in evidence coverage and leave judgments about relative efficiency to the developer.

### Developer and agent workflows

- Developers can independently find sessions, analyze and compare them, and inspect findings and evidence. Developers and coding agents have access to the same observations and limitations.
- After one-time setup, a developer can name Rundown in a natural-language request to Claude Code or Codex. A short set of discoverable instructions explains its capabilities, session lookup, and result interpretation.
- Once Rundown is installed and discoverable, a coding agent can resolve a clear reference to a finished session, get a compact summary, and retrieve the evidence needed to verify a finding. If multiple sessions plausibly match, it asks the developer to choose.
- “My last session” defaults to the most recent eligible prior session from the requesting coding agent and current project. Developers can explicitly select another project, agent, or session. When the reference is ambiguous, show plausible matches.
- Analysis runs entirely on-device and requires no external analysis service. A compact summary is the default. Developers and coding agents can request evidence for a specific finding. Evidence a coding agent retrieves may enter that agent's model context.

### Agent overview acceptance criterion

The normal agent workflow is to request an overview of one session or a few explicitly selected sessions through a clean, documented API. After setup, the agent can go directly from a clear session reference, such as “my last session” or a known selection, to a compact overview. It can do this without listing unrelated sessions, reading raw logs, or figuring out the meaning of result fields by trial and error. The overview identifies its session coverage, summarizes the available measurements and notable findings, and points to evidence the agent can request as needed. If the reference is ambiguous, the agent gets a short set of plausible matches so the developer can choose.

## Non-goals

- Live profiling of work in progress.
- CPU, memory, disk I/O, and network profiling.
- Independent dollar estimates and automated judgments of relative efficiency.
- Automatic invocation when the developer does not name Rundown.
- A dedicated dashboard or external analysis service.

## Local log evidence

These observations describe the sampled logs. Coverage may vary by version and session.

- Both sources recorded token usage and tool call and result links. Claude Code sometimes repeats the same usage across multiple records for a response. Codex recorded per-response or cumulative token usage, depending on the record.
- Codex sometimes recorded turn and tool durations explicitly. Tool-timing coverage varied across both sources. Claude Code supplied source-reported cost estimates in the samples. Codex supplied usage counts without dollar estimates.
- In 30 recent logs per source, Claude Code linked 1,190 of 1,190 tool calls to results and flagged 38 errors. Codex linked 600 of 603 calls and sometimes supplied explicit exit codes, status, and duration.
- Permission-like text appeared in two Claude Code tool results and in none of the sampled Codex tool results. The sample does not establish coverage of permission and approval events. A subsequent attempt can be observed, but its relationship to an earlier failure may need to be inferred. The sample did not establish retry-specific token accounting.
