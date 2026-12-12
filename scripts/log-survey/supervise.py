"""Run the predicate pass and publish only a validated report."""

from contextlib import ExitStack, contextmanager
from functools import partial
import json
import os
from pathlib import Path
import re
import resource
import secrets
import select
import shutil
import signal
import subprocess
import sys
import time

POLL_SECONDS = 0.05
TOKENS = {b"true\n", b"false\n", b"null\n", b"other\n", b"error\n"}
WORKER_DIR = Path(__file__).resolve().parent
ROLLOUT = re.compile(r"\Arollout-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-(.+)\.jsonl(?:\.zst)?\Z", re.S)
SUBAGENT = re.compile(rb"\Aagent-(.+)\.jsonl\Z", re.S)
# Shell commands that list logs and write their decompressed content, from where.sh.
LOG_PATHS = ["bash", "-c", 'source "$1"; shift; log_paths "$@"', "log-paths", str(WORKER_DIR / "where.sh")]
CAT_LOGS = ["bash", "-c", 'source "$1"; shift; cat_logs "$@"', "cat-logs", str(WORKER_DIR / "where.sh")]
# Codex links name a log by a field of its first session_meta payload.
CODEX_LINKS = {"parent": "parent_thread_id", "root": "session_id", "fork": "forked_from_id"}


class PassFailure(Exception):
    def __init__(self, code, diagnostic):
        self.code = code
        self.diagnostic = diagnostic


def limit(name, default):
    # The launcher validates decimal syntax. Values beyond 18 digits exceed
    # any attainable CPU time, RSS or pass duration.
    value = os.environ.get(name, str(default)).lstrip("0")
    return int(value) if len(value) <= 18 else 10**18


class Worker:
    def __init__(self, child, tokens, completion, marker):
        self.child = child
        self.tokens = tokens
        self.completion = completion
        self.marker = marker
        self.units = 0


class Pass:
    def __init__(self, directory, jq):
        self.directory = Path(directory)
        self.jq = [jq, "-L", str(self.directory / "lib")]
        self.worker_env = {
            "HOME": str(self.directory / "home"),
            "LC_ALL": "C",
            "TZ": "UTC0",
        }
        self.cpu_seconds = limit("LOG_SURVEY_CPU_SECONDS", 300)
        self.memory_kib = limit("LOG_SURVEY_MEMORY_MB", 1024) * 1024
        # 64 MB of linked logs keeps a jq worker well under the default memory limit.
        self.link_bytes = limit("LOG_SURVEY_LINK_MB", 64) * 1024 * 1024
        self.deadline = time.monotonic() + limit("LOG_SURVEY_WALL_SECONDS", 600)
        self.children = []

    def remaining(self):
        remaining = self.deadline - time.monotonic()
        if remaining <= 0:
            raise PassFailure(4, "wall-clock limit exceeded")
        return remaining

    def start(self, command, **options):
        self.remaining()
        options.setdefault("stdout", subprocess.DEVNULL)
        options.setdefault("stderr", subprocess.DEVNULL)
        child = subprocess.Popen(command, start_new_session=True, **options)
        self.children.append(child)
        return child

    def wait(self, child, monitor=None):
        while True:
            try:
                status = child.wait(timeout=min(POLL_SECONDS, self.remaining()))
            except subprocess.TimeoutExpired:
                if monitor is not None:
                    monitor()
                continue
            self.remaining()
            return status

    def stop(self):
        # Signal each stage's group so descendants (including xargs' child)
        # cannot keep a pipeline open. Wait for every child we started.
        for child in self.children:
            if child.returncode is not None:
                continue
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            except PermissionError:
                # macOS can return EPERM for an already empty process group.
                if child.poll() is None:
                    child.kill()
        for child in self.children:
            child.wait()
            if child.stdin is not None:
                child.stdin.close()

    def set_cpu_limit(self):
        signal.signal(signal.SIGXCPU, signal.SIG_DFL)
        _, hard = resource.getrlimit(resource.RLIMIT_CPU)
        requested_hard = self.cpu_seconds + 1
        if hard != resource.RLIM_INFINITY:
            requested_hard = min(hard, requested_hard)
        resource.setrlimit(
            resource.RLIMIT_CPU, (min(self.cpu_seconds, requested_hard), requested_hard)
        )

    def start_worker(self, index):
        nice = shutil.which("nice")
        if nice is None:
            raise PassFailure(4, "incomplete worker")
        tokens = self.directory / f"tokens-{index}"
        completion = self.directory / f"completion-{index}"
        # Each worker's trusted jq code writes its own nonce after input ends.
        marker = "worker-complete:" + secrets.token_hex(32)
        with tokens.open("wb") as output, completion.open("wb") as diagnostics:
            try:
                child = self.start(
                    [nice, "-n", "10", *self.jq, "-ncr",
                     "-f", self.directory / "worker.jq", "--arg", "_survey_completion", marker],
                    stdin=subprocess.PIPE, stdout=output, stderr=diagnostics,
                    env=self.worker_env, preexec_fn=self.set_cpu_limit,
                )
            except (OSError, subprocess.SubprocessError) as error:
                raise PassFailure(4, "incomplete worker") from error
        os.set_blocking(child.stdin.fileno(), False)
        return Worker(child, tokens, completion, marker.encode("ascii"))

    def poll_worker(self, worker, filter_count):
        child = worker.child
        pid, status, usage = os.wait4(child.pid, os.WNOHANG)
        if not pid:
            try:
                sample = subprocess.run(
                    ["ps", "-o", "rss=", "-p", str(child.pid)],
                    stdout=subprocess.PIPE,
                    stderr=subprocess.DEVNULL,
                    timeout=min(1, self.remaining()),
                    check=False,
                )
            except subprocess.TimeoutExpired:
                return
            rss = sample.stdout.strip()
            if rss.isdigit() and int(rss) > self.memory_kib:
                raise PassFailure(4, "resident-memory limit exceeded")
            return

        # Record the status on Popen because wait4 already reaped it.
        child.returncode = (
            -os.WTERMSIG(status) if os.WIFSIGNALED(status) else os.WEXITSTATUS(status)
        )
        self.remaining()
        if child.returncode == -signal.SIGXCPU or (
            child.returncode == -signal.SIGKILL
            and usage.ru_utime + usage.ru_stime >= self.cpu_seconds
        ):
            raise PassFailure(4, "CPU limit exceeded")
        # wait4 catches peaks that occur between live RSS samples.
        peak_kib = usage.ru_maxrss / 1024 if sys.platform == "darwin" else usage.ru_maxrss
        if peak_kib > self.memory_kib:
            raise PassFailure(4, "resident-memory limit exceeded")
        if child.returncode != 0 or not child.stdin.closed:
            raise PassFailure(4, "incomplete worker")
        with worker.completion.open("rb") as completion:
            if completion.read(len(worker.marker) + 1) != worker.marker:
                raise PassFailure(4, "incomplete worker")
        with worker.tokens.open("rb") as tokens:
            for _ in range(worker.units * filter_count):
                self.remaining()
                if tokens.readline(7) not in TOKENS:
                    raise PassFailure(3, "invalid worker stream")
            if tokens.read(1):
                raise PassFailure(3, "invalid worker stream")

    def ready(self, fd, event, monitor):
        poller = select.poll()
        poller.register(fd, event)
        while True:
            monitor()
            timeout = min(POLL_SECONDS, self.remaining())
            if poller.poll(max(1, int(timeout * 1000))):
                return

    def record_rows(self, source, monitor):
        # records.jq emits newline-terminated rows, including units larger than a pipe read.
        pending = bytearray()
        source_fd = source.fileno()
        while True:
            self.ready(source_fd, select.POLLIN, monitor)
            chunk = os.read(source_fd, 65536)
            if not chunk:
                break
            *units, tail = chunk.split(b"\n")
            if not units:
                pending.extend(tail)
                continue
            if pending:
                pending.extend(units[0])
                units[0] = pending
            pending = bytearray(tail)
            yield from units
        if pending:
            raise PassFailure(1, "could not read logs")

    def selected_units(self, source, metadata, kind_pattern, monitor):
        matches = {}
        for row in self.record_rows(source, monitor):
            # Compact JSON escapes literal tabs and newlines. Only jq supplies the delimiters.
            fields = row.split(b"\t", 2)
            if len(fields) < 2:
                raise PassFailure(1, "could not read logs")
            kind = bytes(fields[0])
            if kind_pattern is not None:
                if kind not in matches:
                    monitor()
                    # Use Bash's ERE and locale, just as the launcher does.
                    matcher = self.start(["bash", "-c", '[[ $1 =~ $2 ]]', "match-kind",
                                          kind, kind_pattern], stdin=subprocess.DEVNULL)
                    status = self.wait(matcher, monitor)
                    if status not in (0, 1):
                        raise PassFailure(1, "could not read logs")
                    matches[kind] = status == 0
                if not matches[kind]:
                    continue
            metadata.write((fields[2] if len(fields) == 3 else kind) + b"\n")
            yield fields[1]

    def dispatch(self, jobs, filter_count, feed):
        workers = []
        next_sample = 0

        def monitor():
            nonlocal next_sample
            self.remaining()
            now = time.monotonic()
            if now >= next_sample:
                next_sample = now + POLL_SECONDS
                for worker in workers:
                    if worker.child.returncode is None:
                        self.poll_worker(worker, filter_count)

        index = 0

        def send(unit):
            nonlocal index
            if index == len(workers):
                workers.append(self.start_worker(index))
            worker = workers[index]
            fd = worker.child.stdin.fileno()
            data = memoryview(unit + b"\n")
            while data:
                monitor()
                try:
                    data = data[os.write(fd, data):]
                except BlockingIOError:
                    self.ready(fd, select.POLLOUT, monitor)
                except BrokenPipeError:
                    # The reaped status can explain the failure (e.g. CPU limit).
                    while worker.child.returncode is None:
                        monitor()
                        time.sleep(min(POLL_SECONDS, self.remaining()))
                    raise PassFailure(4, "incomplete worker")
            worker.units += 1
            index = (index + 1) % jobs

        for unit in feed(monitor):
            monitor()
            send(unit)

        for worker in workers:
            worker.child.stdin.close()
        while True:
            monitor()
            if all(worker.child.returncode is not None for worker in workers):
                break
            time.sleep(min(POLL_SECONDS, self.remaining()))
        return workers

    def merge_tokens(self, workers, filter_count, output):
        # Round-robin dispatch makes each shard's next token group correspond
        # to the next unit in the selector's original input order.
        with ExitStack() as files:
            streams = [files.enter_context(worker.tokens.open("rb")) for worker in workers]
            unit_count = sum(worker.units for worker in workers)
            for unit in range(unit_count):
                self.remaining()
                stream = streams[unit % len(streams)]
                for _ in range(filter_count):
                    output.write(stream.readline(7))

    def run(self, agent, vocab, filter_kind, kind_pattern, block, filter_count, jobs, by, mode, link,
            paths):
        with (self.directory / "paths").open("w+b") as files:
            self.wait(self.start([*LOG_PATHS, *paths], stdout=files))
            if files.tell() == 0:
                raise PassFailure(1, "no .jsonl logs under: " + " ".join(paths))
            files.seek(0)
            if any(path.endswith(b".zst") for path in files.read().split(b"\0")) \
                    and shutil.which("zstd") is None:
                raise PassFailure(2, ".zst logs require zstd")
            files.seek(0)
            if mode == "log":
                return self.count_logs(files, agent, filter_count, jobs, link)
            self.count(files, agent, vocab, filter_kind, kind_pattern, block, filter_count, jobs, by)

    def read_text(self, path):
        copy = self.directory / "log"
        with copy.open("wb") as output:
            if self.wait(self.start([*CAT_LOGS, path], stdout=output)) != 0:
                raise PassFailure(1, "could not read logs")
        return copy.read_bytes().decode("utf-8", "replace")

    def read_lines(self, path):
        lines = self.read_text(path).split("\n")
        if lines[-1] == "":
            lines.pop()
        return lines

    @contextmanager
    def open_log(self, path):
        """Yield the log's decompressed content as a binary stream."""
        if not path.endswith(b".zst"):
            with open(path, "rb") as log:
                yield log
            return
        child = self.start([*CAT_LOGS, path], stdout=subprocess.PIPE)
        try:
            yield child.stdout
        finally:
            child.stdout.close()
            if child.poll() is None:
                child.kill()
            child.wait()

    def log_size(self, path):
        """Return the log's size in bytes, decompressed for a .zst log."""
        if not path.endswith(b".zst"):
            return os.stat(path).st_size
        size = 0
        with self.open_log(path) as log:
            while chunk := log.read(1 << 20):
                self.remaining()
                size += len(chunk)
        return size

    def codex_header(self, path, field):
        """Return the first session_meta's payload id and the link field. Ids are join keys only."""
        with self.open_log(path) as log:
            for line in log:
                self.remaining()
                try:
                    record = json.loads(line)
                except ValueError:
                    continue
                if not isinstance(record, dict) or record.get("type") != "session_meta":
                    continue
                payload = record.get("payload")
                if not isinstance(payload, dict):
                    return None, None
                own, target = payload.get("id"), payload.get(field)
                own = own if isinstance(own, str) else None
                target = target if isinstance(target, str) else None
                # A link to the log's own id is no link.
                return own, None if target == own else target
        return None, None

    def link_index(self, paths, agent, link):
        """Map each log to the logs its link names, or None when it has no link."""
        targets = [None] * len(paths)
        metas = [None] * len(paths)
        if agent == "codex":
            headers = [self.codex_header(path, CODEX_LINKS[link]) for path in paths]
            by_id = {}
            for index, (own, _) in enumerate(headers):
                if own is not None:
                    by_id.setdefault(own, []).append(index)
            for index, (_, target) in enumerate(headers):
                if target is not None:
                    targets[index] = by_id.get(target, [])
        else:
            # <session dir>/<id>/subagents/agent-<agentId>.jsonl names <session dir>/<id>.jsonl.
            by_path = {path: index for index, path in enumerate(paths)}
            for index, path in enumerate(paths):
                found = SUBAGENT.match(os.path.basename(path))
                subagents = os.path.dirname(path)
                if not found or os.path.basename(subagents) != b"subagents":
                    continue
                session = os.path.dirname(subagents)
                main = os.path.join(os.path.dirname(session), os.path.basename(session) + b".jsonl")
                targets[index] = [by_path[main]] if main in by_path else []
                meta = os.path.join(subagents, b"agent-" + found.group(1) + b".meta.json")
                if os.path.isfile(meta):
                    metas[index] = meta
        children = [[] for _ in paths]
        for index, named in enumerate(targets):
            for target in named or ():
                children[target].append(index)
        return targets, children, metas

    def log_units(self, paths, agent, index=None):
        """Read each log and yield its id and raw lines, with its linked logs, as one unit."""
        for position, path in enumerate(paths):
            name = os.path.basename(path).decode("utf-8", "replace")
            if agent == "claude":
                file_id = name.removesuffix(".zst")[:-len(".jsonl")]
            else:
                found = ROLLOUT.match(name)
                file_id = found.group(1) if found else None
            if index is None:
                yield json.dumps({"id": file_id, "lines": self.read_lines(path)}).encode("ascii")
                continue
            targets, children, metas = index
            parents = targets[position] or []
            linked = [paths[other] for other in parents + children[position]]
            if metas[position] is not None:
                linked.append(metas[position])
            # Measure the linked set before reading any of it.
            if sum(self.log_size(other) for other in linked) > self.link_bytes:
                yield json.dumps({"id": file_id, "over": True}).encode("ascii")
                continue
            yield json.dumps({
                "id": file_id,
                "lines": self.read_lines(path),
                "parent": [self.read_lines(paths[other]) for other in parents],
                "children": [self.read_lines(paths[other]) for other in children[position]],
                "meta": None if metas[position] is None else self.read_text(metas[position]),
            }).encode("ascii")

    def count_logs(self, files, agent, filter_count, jobs, link):
        units = self.directory / "units"
        paths = files.read().split(b"\0")[:-1]
        index = self.link_index(paths, agent, link) if link else None
        with (self.directory / "tokens").open("w+b") as tokens, \
                (self.directory / "report").open("w+b") as report:
            workers = self.dispatch(jobs, filter_count, lambda _: self.log_units(paths, agent, index))
            with units.open("wb") as metadata:
                metadata.write(b"logs\n" * sum(worker.units for worker in workers))
            self.merge_tokens(workers, filter_count, tokens)
            tokens.seek(0)
            renderer = self.start(
                [*self.jq, "-Rrs", "--argjson", "filters", str(filter_count),
                 "--arg", "heading", "log", "--rawfile", "units", units,
                 "-f", WORKER_DIR / "counts.jq"],
                stdin=tokens, stdout=report, env=self.worker_env,
            )
            if self.wait(renderer) != 0:
                raise PassFailure(3, "invalid worker stream")
            if index is not None:
                named = [targets for targets in index[0] if targets is not None]
                unresolved = sum(1 for targets in named if not targets)
                ambiguous = sum(1 for targets in named if len(targets) > 1)
                report.write(f"--link {link}\n{len(named)} links (unresolved {unresolved}, "
                             f"ambiguous {ambiguous})\n".encode("ascii"))
            report.seek(0)
            self.remaining()
            shutil.copyfileobj(report, sys.stdout.buffer)

    def count(self, files, agent, vocab, filter_kind, kind_pattern, block, filter_count, jobs, by):
        units = self.directory / "units"
        with (self.directory / "tokens").open("w+b") as tokens, \
                (self.directory / "report").open("w+b") as report:
            histogram = by != "[]"
            read_command = ["xargs", "-0", *CAT_LOGS]
            if histogram:
                read_command = ["bash", "-c", 'source "$1"; read_matching_lines ""',
                                "read-lines", WORKER_DIR / "where.sh"]
            reader = self.start(read_command, stdin=files, stdout=subprocess.PIPE)
            records = self.start(
                [*self.jq, "-Rnr", "--arg", "mode", "where", "--arg", "agent", agent,
                 "--arg", "block", block, "--argjson", "vocab", vocab, "--argjson", "by", by,
                 "-f", WORKER_DIR / "records.jq"],
                stdin=reader.stdout, stdout=subprocess.PIPE, env=self.worker_env,
            )
            reader.stdout.close()
            pattern = kind_pattern if filter_kind == "true" else None
            with records.stdout, units.open("wb") as metadata:
                feed = partial(self.selected_units, records.stdout, metadata, pattern)
                workers = self.dispatch(jobs, filter_count, feed)
            if any(self.wait(child) != 0 for child in (reader, records)):
                raise PassFailure(1, "could not read logs")

            self.merge_tokens(workers, filter_count, tokens)
            tokens.seek(0)
            if histogram:
                with units.open("rb") as metadata:
                    renderer = self.start(
                        [*self.jq, "-nRr", "--argjson", "by", by,
                         "--rawfile", "decisions", tokens.name, "-f", WORKER_DIR / "histogram.jq"],
                        stdin=metadata, stdout=report, env=self.worker_env,
                    )
            else:
                renderer = self.start(
                    [*self.jq, "-Rrs", "--argjson", "filters", str(filter_count),
                     "--arg", "heading", "where", "--rawfile", "units", units,
                     "-f", WORKER_DIR / "counts.jq"],
                    stdin=tokens, stdout=report, env=self.worker_env,
                )
            if self.wait(renderer) != 0:
                raise PassFailure(3, "invalid worker stream")
            report.seek(0)
            self.remaining()
            shutil.copyfileobj(report, sys.stdout.buffer)


def main(directory, jq, agent, vocab, filter_kind, kind_pattern, block, filter_count, jobs, by, mode, link,
         *paths):
    survey = Pass(directory, jq)
    try:
        # Counts beyond 18 significant digits exceed the number of units
        # a pass can process, so a practical upper bound preserves behavior.
        jobs = jobs.lstrip("0")
        survey.run(agent, vocab, filter_kind, kind_pattern, block, int(filter_count),
                   int(jobs) if len(jobs) <= 18 else 10**18, by, mode, link, paths)
    except (OSError, subprocess.SubprocessError):
        survey.stop()
        print("log-survey: could not read logs", file=sys.stderr)
        return 1
    except PassFailure as failure:
        survey.stop()
        print("log-survey: " + failure.diagnostic, file=sys.stderr)
        return failure.code
    except KeyboardInterrupt:
        survey.stop()
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
