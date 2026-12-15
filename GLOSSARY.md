# Rundown

Rundown profiles finished coding agent sessions so developers and coding agents can investigate how time and tokens were spent.

## Language

**Recorded**:
A value explicitly supplied by the source session log.

**Derived**:
A value calculated from recorded evidence, such as elapsed time between two timestamps.

**Hypothesis**:
An explanation or proposed improvement suggested by the evidence that still needs testing.

**Unavailable**:
A measurement whose required evidence is missing from the source log.

**Source-reported cost estimate**:
An approximate dollar amount for session usage supplied by the coding agent in its session log.

**Session**:
A conversation as identified by the coding agent. Resuming that conversation continues the same session.

**Thread**:
A session the coding agent started on another session's behalf, such as a Codex subagent or review thread. Listings and `last` skip it. It resolves by id, id prefix or log path. Its own tool activity and token usage count toward the root session when the report includes it.

**Subagent run**:
One subagent's work that the coding agent logs apart from the main thread of the same session, such as a Claude Code subagent log. Its token usage and recorded tool activity count toward the session's totals.

**Model call**:
One request to a model as a session log records it, whether or not the log records its token usage. A call that appears in two of the session's logs counts once.

**Accounting scope**:
The model calls one token total covers: the session, the main thread, the subagent runs, one run, one turn, the work before any turn, or the work assigned to no turn.

**Coverage gap**:
Work a log could hold that Rundown cannot account for, such as an unreadable record. It makes every total whose accounting scope could contain it unavailable.

**Subsequent attempt**:
The next call of the same tool after a failure in the same main-session turn, Codex thread or Claude Code subagent run. Whether it retries the failure is a hypothesis.

**Permission denial**:
A tool call the developer or the agent's approval policy refused, as recorded by the source log.

**Permission-related retry**:
A subsequent attempt after a permission denial.

**Retry overhead**:
The tokens of the responses that issued subsequent attempts. It is a hypothesis, because the log does not record that a response was spent on a retry.

**Context growth**:
The rise in a model response's input tokens (uncached input, cache reads and cache writes) over the previous response in the same turn or subagent run, attributed to the tool results returned in between. A drop is a context reset, such as compaction, and attributes nothing. It is derived.

**Carried tokens**:
A tool result's context growth times the later responses in the same turn or subagent run, each of which re-reads it. It is a hypothesis, because the log does not record what a response kept in context.

**Failure signature**:
What makes failures alike: the tool, the input (a shell command's leading words or a file tool's path, built as the README [`next-step`](README.md#next-step) section defines) and the first error line. Failures group by signature within one failure scope: a main-session turn, a Codex thread or a Claude Code subagent run.

**Next step**:
At most one suggested improvement: pre-approve a tool denied at least twice in one failure scope; or else the largest of the group of at least two failures sharing a failure signature, the slowest Claude Code call that does not wait on the user, and the most carried tool result, ranked by share of session tokens or observed activity, where a slow call or carried result needs 5%. It is a hypothesis.

**Potential savings**:
Tokens a run might save if the next step works: the retry overhead of its failure group or denied tool, or the carried tokens of its tool result. A slow call has none, because it costs time. It is a hypothesis.

**Current conversation**:
The live session of the coding agent running Rundown, analyzed only on explicit request.

**Injected turn**:
A turn started by input the coding agent wrote on the main thread, such as a background-task notification, rather than by a developer prompt. Its work counts in every total but not in the developer turn counts.

**Turn completion**:
An outcome established by an explicit completion record or, in Claude Code, by the
terminal main-thread response. A recorded duration comes from the completion marker.
A derived duration measures from the turn start to the final response record.

**Observed activity**:
The elapsed time from a turn's start to the last eligible timestamped record
before the next turn starts or the covered log ends. It can include gaps between
records and can be measured regardless of the turn's outcome.

**Cutoff**:
The start record of the turn that requested a current-conversation analysis. The report covers only records before it, and is unavailable when the logs cannot establish it.
