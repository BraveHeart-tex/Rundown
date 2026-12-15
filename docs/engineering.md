# Go engineering guide

## Toolchain and checks

Use **Go 1.27.4** for development and verification. When the first slice initializes the module, record `go 1.27.4` in `go.mod`. Use the same toolchain for CI when it is introduced. Check the active version with `go version`.

Run `make hooks` once per clone. The pre-commit hook runs `make check-format`, and
the commit-msg hook checks [commit headers](commits.md) and rejects attribution footers.

For issue work, run focused checks while iterating. `scripts/ship-issue.sh` runs the
full `make check` before pushing the final commit. CI runs the same suite on pushes
to `main`. With the pinned toolchain, `make check` runs the following checks and
stops at the first failure:

- `gofmt -l .` must print no file names. Format changed Go files with `gofmt -w`.
- `go vet ./...` must pass.
- `go test ./...` must pass.
- `scripts/test/commit-msg.sh` must pass. It exercises the installed commit hook
  against ordinary headers, attribution and Git-generated maintenance messages.
- `scripts/test/issue-scripts.sh`, `scripts/test/ticket-lint.sh`, `scripts/test/publish-tickets.sh` and `scripts/test/edit-issue-body.sh` must pass. They test the issue scripts, the ticket lint, the breakdown publisher and the body editor.
- `scripts/test/fixture-lint.sh`, `scripts/test/log-survey.sh`,
  `scripts/test/log-survey-where.sh`, `scripts/test/log-survey-log.sh` and
  `scripts/test/log-survey-link.sh` must pass. The fixture lint runs on `internal/cli/testdata`
  and rejects home paths, email addresses and source-generated ids copied from real logs.
  The log-survey tests need `jq`, Python 3 and `zstd` on `PATH`.

## Structure and code

- Use one Go module. Put the executable in `cmd/rundown` and add supporting packages under `internal/` as working slices need them.
- Prefer idiomatic Go, the standard library, concrete types, and simple composition. Introduce an interface when a real caller needs interchangeable behavior. Add a dependency when its benefit justifies maintaining it.
- Keep command parsing and output formatting in the CLI. Keep provider-specific log details in their readers and shared report semantics in the analysis. Render human-readable output and JSON from the same findings.
- Read [log formats](log-formats.md) before changing a reader, and update it in the same change.
- A value the source log omits is `unavailable`, with a reason, whether it is missing from every record or only from some. Never report a zero, an empty value, or a total over the records that have it. A partial sum looks recorded and understates the truth.
- Document public command inputs, JSON fields and their meanings, error outcomes, and how to request evidence for a finding. Treat that documented behavior as the contract for both developers and agents. A new or changed finding updates its measurement names in the README Findings table and their meaning in its `####` section there (`TestReadmeFindingsMatchOverview` checks ids, names and that the section exists) and, when its meaning needs caution, [the Rundown skill](../skills/rundown/SKILL.md). A new JSON field adds its full key path to the README field table of its command, or to the shared shape table its path links to (`TestReadmeDocumentsEveryJSONKeyPath` fails on an undocumented path).

## CLI streams and exit codes

- **stdout** carries the requested result. Human output is readable text. JSON mode emits a single JSON object for a result or an actionable outcome, such as plausible matches for an ambiguous reference.
- **stderr** carries diagnostics and usage errors. Progress text, warnings, and debug output go here so JSON consumers can parse stdout directly. If a command fails before it can form a result, leave stdout empty.

| Exit code | Meaning |
| --- | --- |
| `0` | The command completed. A valid report can include unavailable measurements. |
| `1` | The request could not be completed, such as an ambiguous session reference, an unavailable report, or an operational failure. |
| `2` | The invocation was invalid, such as an unknown flag or missing required argument. |

## Behavioral tests

Exercise user-visible behavior through the public interface. Check the result, stdout and stderr separation, and exit codes where they matter. Use small, sanitized session log fixtures that preserve the source format and the evidence needed for the case, with short patterned ids such as `call_1` and `01a20000-0000-7000-8000-000000000001`. Cover missing and ambiguous evidence alongside successful reports: a criterion that detects or links a record has a case where the record is absent or the link is ambiguous. Keep fixtures independent of personal session histories.
