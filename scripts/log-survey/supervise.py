"""Run the serial predicate pass and publish only a validated report."""

import os
from pathlib import Path
import resource
import secrets
import shutil
import signal
import subprocess
import sys
import time

POLL_SECONDS = 0.05
WORKER_DIR = Path(__file__).resolve().parent


class PassFailure(Exception):
    def __init__(self, code, diagnostic):
        self.code = code
        self.diagnostic = diagnostic


def limit(name, default):
    # The launcher validates decimal syntax. Values beyond 18 digits exceed
    # any attainable CPU time, RSS or pass duration.
    value = os.environ.get(name, str(default)).lstrip("0")
    return int(value) if len(value) <= 18 else 10**18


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

    def wait(self, child):
        while True:
            try:
                status = child.wait(timeout=min(POLL_SECONDS, self.remaining()))
            except subprocess.TimeoutExpired:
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

    def set_cpu_limit(self):
        signal.signal(signal.SIGXCPU, signal.SIG_DFL)
        _, hard = resource.getrlimit(resource.RLIMIT_CPU)
        requested_hard = self.cpu_seconds + 1
        if hard != resource.RLIM_INFINITY:
            requested_hard = min(hard, requested_hard)
        resource.setrlimit(
            resource.RLIMIT_CPU, (min(self.cpu_seconds, requested_hard), requested_hard)
        )

    def wait_worker(self, worker):
        while True:
            pid, status, usage = os.wait4(worker.pid, os.WNOHANG)
            if pid:
                # Record the status on Popen because wait4 already reaped it.
                worker.returncode = (
                    -os.WTERMSIG(status) if os.WIFSIGNALED(status) else os.WEXITSTATUS(status)
                )
                break
            try:
                sample = subprocess.run(
                    ["ps", "-o", "rss=", "-p", str(worker.pid)],
                    stdout=subprocess.PIPE,
                    stderr=subprocess.DEVNULL,
                    timeout=min(1, self.remaining()),
                    check=False,
                )
            except subprocess.TimeoutExpired:
                continue
            rss = sample.stdout.strip()
            if rss.isdigit() and int(rss) > self.memory_kib:
                raise PassFailure(4, "resident-memory limit exceeded")
            time.sleep(min(POLL_SECONDS, self.remaining()))
        self.remaining()
        if worker.returncode == -signal.SIGXCPU or (
            worker.returncode == -signal.SIGKILL
            and usage.ru_utime + usage.ru_stime >= self.cpu_seconds
        ):
            raise PassFailure(4, "CPU limit exceeded")
        # wait4 catches peaks that occur between live RSS samples.
        peak_kib = usage.ru_maxrss / 1024 if sys.platform == "darwin" else usage.ru_maxrss
        if peak_kib > self.memory_kib:
            raise PassFailure(4, "resident-memory limit exceeded")
        if worker.returncode != 0:
            raise PassFailure(4, "incomplete worker")

    def run(self, agent, vocab, filter_kind, kind_pattern, filter_count, paths):
        with (self.directory / "paths").open("w+b") as files:
            self.wait(self.start(
                ["find", *paths, "-type", "f", "-name", "*.jsonl", "-print0"],
                stdout=files,
            ))
            if files.tell() == 0:
                raise PassFailure(1, "no .jsonl logs under: " + " ".join(paths))
            files.seek(0)
            self.count(files, agent, vocab, filter_kind, kind_pattern, filter_count)

    def count(self, files, agent, vocab, filter_kind, kind_pattern, filter_count):
        units = self.directory / "units"
        # Only this worker has the dedicated completion descriptor. Its
        # trusted jq code emits the nonce on that descriptor after input ends.
        marker = "worker-complete:" + secrets.token_hex(32)
        expected = marker.encode("ascii")
        with (self.directory / "tokens").open("w+b") as tokens, \
                (self.directory / "completion").open("w+b") as completion, \
                (self.directory / "report").open("w+b") as report:
            reader = self.start(["xargs", "-0", "cat", "--"], stdin=files, stdout=subprocess.PIPE)
            records = self.start(
                [*self.jq, "-Rnr", "--arg", "mode", "where", "--arg", "agent", agent,
                 "--argjson", "vocab", vocab, "-f", WORKER_DIR / "records.jq"],
                stdin=reader.stdout, stdout=subprocess.PIPE, env=self.worker_env,
            )
            reader.stdout.close()
            selector = self.start(
                ["bash", "-c", 'source "$1"; filter_kind=$2; kind_pattern=$3; selected_records 3>"$4"',
                 "select-records", WORKER_DIR / "where.sh", filter_kind, kind_pattern, units],
                stdin=records.stdout, stdout=subprocess.PIPE,
            )
            records.stdout.close()
            nice = shutil.which("nice")
            if nice is None:
                raise PassFailure(4, "incomplete worker")
            try:
                worker = self.start(
                    [nice, "-n", "10", *self.jq, "-ncr",
                     "-f", self.directory / "worker.jq", "--arg", "_survey_completion", marker],
                    stdin=selector.stdout, stdout=tokens, stderr=completion,
                    env=self.worker_env, preexec_fn=self.set_cpu_limit,
                )
            except (OSError, subprocess.SubprocessError) as error:
                raise PassFailure(4, "incomplete worker") from error
            finally:
                selector.stdout.close()
            self.wait_worker(worker)
            completion.seek(0)
            if completion.read(len(expected) + 1) != expected:
                raise PassFailure(4, "incomplete worker")
            if any(self.wait(child) != 0 for child in (reader, records, selector)):
                raise PassFailure(1, "could not read logs")

            tokens.seek(0)
            renderer = self.start(
                [*self.jq, "-Rrs", "--argjson", "filters", filter_count,
                 "--rawfile", "units", units, "-f", WORKER_DIR / "counts.jq"],
                stdin=tokens, stdout=report, env=self.worker_env,
            )
            if self.wait(renderer) != 0:
                raise PassFailure(3, "invalid worker stream")
            report.seek(0)
            self.remaining()
            shutil.copyfileobj(report, sys.stdout.buffer)


def main(directory, jq, agent, vocab, filter_kind, kind_pattern, filter_count, *paths):
    survey = Pass(directory, jq)
    try:
        survey.run(agent, vocab, filter_kind, kind_pattern, filter_count, paths)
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
