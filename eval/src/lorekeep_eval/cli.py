"""The lorekeep-eval command."""

import argparse
import json
import os
import socket
import subprocess
import tempfile
import time
from collections.abc import Iterator
from contextlib import contextmanager
from pathlib import Path

import httpx
import yaml  # type: ignore[import-untyped]  # pyyaml has no hints; pydantic validates what it returns
from pydantic import BaseModel, ConfigDict

from lorekeep_eval.client import Client, TurnTranscript

SMOKE_SCRIPT = Path("eval", "suites", "smoke", "smoke.yaml")
SMOKE_RUNS = Path("eval", "runs", "smoke")
HEALTH_TIMEOUT_S = 15.0
HEALTH_POLL_S = 0.05
STOP_TIMEOUT_S = 10.0
TIMING_DECIMALS = 1


class Say(BaseModel):
    """A live turn: the player speaks text to a character."""

    model_config = ConfigDict(extra="forbid")

    to: str
    text: str


class Step(BaseModel):
    """One step of a script. The smoke suite only speaks."""

    model_config = ConfigDict(extra="forbid")

    say: Say


class Script(BaseModel):
    """A scripted session (evaluation plan section 3)."""

    model_config = ConfigDict(extra="forbid")

    suite: str
    id: str
    steps: list[Step]


def main(argv: list[str] | None = None) -> int:
    """Entry point; returns the process exit code."""
    parser = argparse.ArgumentParser(prog="lorekeep-eval")
    commands = parser.add_subparsers(dest="command", required=True)
    smoke = commands.add_parser("smoke", help="deterministic smoke suite with the fake model")
    smoke.add_argument(
        "--twice",
        action="store_true",
        help="run twice and fail if the two metrics.json files differ in any byte",
    )
    args = parser.parse_args(argv)
    return run_smoke(args.twice)


def run_smoke(twice: bool) -> int:
    """Build the server, run the smoke script once or twice, and compare."""
    root = _repo_root()
    binary = _build(root)
    script = Script.model_validate(yaml.safe_load((root / SMOKE_SCRIPT).read_text("utf-8")))
    runs = 2 if twice else 1
    outputs = []
    for n in range(1, runs + 1):
        out = root / SMOKE_RUNS / f"run-{n}"
        _run_once(root, binary, script, out)
        outputs.append(out / "metrics.json")
        print(f"smoke run {n}: {outputs[-1]}")
    if twice and outputs[0].read_bytes() != outputs[1].read_bytes():
        print("smoke: metrics.json differs between the two runs")
        return 1
    if twice:
        print("smoke: metrics.json is identical across both runs")
    return 0


def _metrics(transcripts: list[TurnTranscript]) -> dict[str, int]:
    """The deterministic figures of a run: nothing that depends on the clock."""
    return {
        "turns": len(transcripts),
        "proposals": sum(t.proposals for t in transcripts),
        "rejections": sum(t.rejections for t in transcripts),
        "prompt_tokens": sum(t.prompt_tokens for t in transcripts),
        "completion_tokens": sum(t.completion_tokens for t in transcripts),
    }


def _run_once(root: Path, binary: Path, script: Script, out: Path) -> None:
    with tempfile.TemporaryDirectory() as data_dir, _server(root, binary, data_dir) as url:
        with Client(url) as client:
            session = client.create_session()
            transcripts = [session.turn(s.say.to, s.say.text) for s in script.steps]
    # A turn without exactly one decision and one done fails here, before
    # anything is written.
    metrics = _metrics(transcripts)
    timings = [{"ttft_ms": _round(t.ttft_ms), "done_ms": _round(t.done_ms)} for t in transcripts]
    out.mkdir(parents=True, exist_ok=True)
    _write_json(out / "metrics.json", metrics)
    _write_json(out / "timings.json", {"turns": timings})


def _round(ms: float | None) -> float | None:
    return None if ms is None else round(ms, TIMING_DECIMALS)


def _write_json(path: Path, value: object) -> None:
    # Sorted keys and a fixed newline keep equal runs byte-identical on any OS.
    text = json.dumps(value, sort_keys=True, indent=2) + "\n"
    path.write_text(text, encoding="utf-8", newline="\n")


def _repo_root() -> Path:
    for d in [Path.cwd(), *Path.cwd().parents]:
        if (d / "go.mod").is_file():
            return d
    raise RuntimeError("run lorekeep-eval inside the lorekeep repository")


def _build(root: Path) -> Path:
    binary = root / "bin" / ("lorekeep.exe" if os.name == "nt" else "lorekeep")
    subprocess.run(["go", "build", "-o", str(binary), "./cmd/lorekeep"], cwd=root, check=True)
    return binary


@contextmanager
def _server(root: Path, binary: Path, data_dir: str) -> Iterator[str]:
    """Run the server in eval mode with the fake model on a free loopback port."""
    addr = f"127.0.0.1:{_free_port()}"
    env = os.environ | {
        "LOREKEEP_MODE": "eval",
        "LOREKEEP_DATA_DIR": data_dir,
        "LOREKEEP_ADDR": addr,
    }
    proc = subprocess.Popen([binary, "serve", "--provider", "fake"], cwd=root, env=env)
    try:
        url = f"http://{addr}"
        _wait_healthy(proc, url)
        yield url
    finally:
        proc.terminate()
        proc.wait(timeout=STOP_TIMEOUT_S)


def _free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port: int = s.getsockname()[1]
        return port


def _wait_healthy(proc: subprocess.Popen[bytes], url: str) -> None:
    deadline = time.monotonic() + HEALTH_TIMEOUT_S
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise RuntimeError(f"server exited with code {proc.returncode}")
        try:
            if httpx.get(f"{url}/v1/health").status_code == httpx.codes.OK:
                return
        except httpx.TransportError:
            pass
        time.sleep(HEALTH_POLL_S)
    raise RuntimeError(f"server not healthy after {HEALTH_TIMEOUT_S} s")
