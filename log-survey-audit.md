# Log survey performance audit

The five-file Claude block-predicate benchmark went from **21.91 s to 1.96 s**, an **11.2× speedup**. System CPU dropped from 18.34 s to 0.17 s, below the new user CPU time of 2.08 s. The large benchmark, the repeated-predicate benchmark and all 24 mode comparisons produced byte-identical reports. [Issue #94](https://github.com/BraveHeart-tex/Rundown/issues/94)

## Benchmark

On macOS arm64 with the system Bash, Python 3 and `jq-1.7.1-apple`, the baseline was commit `213037fceb60`. Each run passed the same five explicit file paths, one worker and default resource limits. The files contained 120,758,416 bytes (115.16 MiB) and produced 1,048 selected blocks, totaling 58,265,149 framed bytes. SHA-256 fingerprints matched before and after.

```sh
scripts/log-survey.sh claude --block tool_result --where '(.content|type)=="array"' "${files[@]}"
```

Times are seconds from `/usr/bin/time -lp` at 0.01 s resolution, with a warm file cache. Stages were replayed against materialized inputs. Both selectors read from pipes and wrote payloads and metadata to files. The supervised replay includes selection only in the new pipeline, since the old pipeline supplied already-selected JSON. Stages overlap end to end. The parse-only and worker-only rows are controls.

| Stage | Before wall | Before user | Before system | After wall | After user | After system |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Full command | 21.91 | 9.66 | 18.34 | 1.96 | 2.08 | 0.17 |
| Discover and sort five paths | 0.00 | 0.00 | 0.00 | 0.00 | 0.00 | 0.00 |
| Direct `cat` to null | 0.01 | 0.00 | 0.01 | 0.01 | 0.00 | 0.00 |
| Actual reader to file | 0.05 | 0.00 | 0.03 | 0.06 | 0.00 | 0.03 |
| Parse-only `jq -c empty` | 0.71 | 0.69 | 0.02 | 0.71 | 0.68 | 0.02 |
| `records.jq` extraction and serialization | 1.63 | 1.59 | 0.03 | 1.62 | 1.57 | 0.03 |
| Selector, including both output writes | 21.64 | 7.16 | 17.90 | 0.11 | 0.07 | 0.03 |
| Predicate preflight | 0.01 | 0.00 | 0.00 | 0.01 | 0.00 | 0.00 |
| Generated jq worker | 0.33 | 0.31 | 0.01 | 0.32 | 0.31 | 0.01 |
| Supervised dispatch, worker, validation and merge | 0.46 | 0.41 | 0.06 | 0.46 | 0.42 | 0.05 |
| Final `counts.jq` renderer | 0.01 | 0.01 | 0.00 | 0.01 | 0.01 | 0.00 |
| Two predicates with instrumented `cat` and `ps` | 22.65 | 10.13 | 19.69 | 3.03 | 2.25 | 0.25 |

The other unchanged run took 22.06 s. Three additional post-change runs took 1.97, 1.95 and 1.97 s, each with 0.17 s system CPU. Even the slowest of these beat the faster local baseline by 11.1×.

## Change and safety

The old selector read every byte of a selected unit through a Bash `while read` loop. A controlled pipe probe recorded 131,584 Unix system calls for 131,168 input bytes. The new supervisor reads 64 KiB chunks, retains incomplete rows, separates the tab-delimited trusted metadata from the opaque JSON, and sends each selected unit to its assigned worker. With `--kind`, Bash evaluates the caller's ERE once per distinct rendered kind, keeping its regex and locale semantics. Isolated selection saved **21.53 s**. The full command saved **19.95 s**. [Original selector](https://github.com/BraveHeart-tex/Rundown/blob/213037fceb60/scripts/log-survey/where.sh#L74) · [Buffered rows and selection](scripts/log-survey/supervise.py#L198) · [Pipeline integration](scripts/log-survey/supervise.py#L489)

The change retains the worker's clean environment, isolated home and module path, pinned builtin inventory, caller-filter wrappers and per-worker completion nonce. The supervisor continues to monitor the wall deadline and each worker's CPU and RSS limits, including while waiting for kind matches or a pipe. Live RSS sampling keeps its 50 ms cadence and `wait4` checks peak RSS on exit. Round-robin token validation and buffered report publication still precede output. No safety limit, sampling interval or runtime dependency changed. [Worker setup and checks](scripts/log-survey/supervise.py#L119) · [Dispatch](scripts/log-survey/supervise.py#L242)

## Output identity

Each provider used three fixed real files across all its modes, with one compressed file in the comparison corpus. The 12 cases per provider covered default, kind, recent, repeated grep, field, by, where, block, log, link, multiworker repeated predicates and by-with-where. The before and after runs verified fingerprints and mtimes, returned status 0 and produced empty stderr. Each diff below returned 0 with empty output.

```console
$ diff -u block.before block.after
$ diff -u two.before two.after
$ diff -ru identity/before identity/after
```

A public-interface regression test sends 150,005-character accepted and rejected block payloads, including escaped tabs and newlines, through two workers. It checks that Bash kind selection and histogram metadata remain aligned with predicate results across chunk boundaries. [Regression test](scripts/test/log-survey-where.sh#L101)

## Remaining costs

- **jq extraction** now dominates at 1.62 s. This stage parses all 115.16 MiB, computes record kinds, selects blocks and serializes them. [Record extraction](scripts/log-survey/records.jq#L131)
- **RSS sampling** launched 38 `ps` processes in the shorter instrumented two-predicate run, down from 332. The isolated supervised replay spent 0.019 s across six samples. Grouping PIDs could help higher worker counts. This benchmark used one worker. [RSS checks](scripts/log-survey/supervise.py#L143)
- **Dispatch** made 2,727 write attempts in the new replay. Dispatch, worker, validation and merge together took 0.46 s, versus 0.32 s for the worker alone. Write batching would affect a fraction of that difference and would add buffering and ordering concerns. [Worker writes](scripts/log-survey/supervise.py#L262)
- **Repeated predicates** already share one read. In both instrumented runs, five input files produced five single-file `cat` calls for two predicates. [Predicate generation](scripts/log-survey/where.sh#L61)
- **Recent-only predicates** would address a different workload. The newest 20 of 666 local plain Claude logs held 33,667,375 of 1,105,269,204 bytes. Supporting that selection would require a flag-contract change. [Predicate flag validation](scripts/log-survey.sh#L123)
