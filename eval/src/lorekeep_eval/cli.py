"""The lorekeep-eval command."""

import argparse
import sys
import tempfile
from pathlib import Path

import httpx

from lorekeep_eval import results, runner, script, server
from lorekeep_eval.client import ApiError, Client, TurnTranscript
from lorekeep_eval.metrics import score_file
from lorekeep_eval.metrics.sessions import MetricsError
from lorekeep_eval.runner import RunConfig, RunError
from lorekeep_eval.script import ScriptError
from lorekeep_eval.server import PinError, ServerError

SMOKE_SCRIPT = Path("eval", "suites", "smoke", "smoke.yaml")
SMOKE_RUNS = Path("eval", "runs", "smoke")
TIMING_DECIMALS = 1
FAKE = {"LOREKEEP_PROVIDER": server.PROVIDER_FAKE}


def main(argv: list[str] | None = None) -> int:
    """Entry point; returns the process exit code."""
    args = _parser().parse_args(argv)
    try:
        if args.command == "run":
            return _run(args)
        if args.command == "check-results":
            return _check_results(args)
        if args.command == "score":
            return _score(args.results)
        return run_smoke(args.twice)
    # The HTTP errors are a server or an Ollama that stopped answering.
    except (
        RunError,
        ScriptError,
        PinError,
        ServerError,
        MetricsError,
        ApiError,
        httpx.HTTPError,
    ) as e:
        print(f"lorekeep-eval: {e}", file=sys.stderr)
        return 1


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="lorekeep-eval")
    commands = parser.add_subparsers(dest="command", required=True)
    smoke = commands.add_parser("smoke", help="deterministic smoke suite with the fake model")
    smoke.add_argument(
        "--twice",
        action="store_true",
        help="run twice and fail if the two metrics.json files differ in any byte",
    )
    run = commands.add_parser("run", help="run a suite's scripted sessions against one model")
    _selection(run, "comma-separated, e.g. B0,B1; the suite's headline arm by default")
    run.add_argument("--model", required=True, help="a model of eval/models.lock.json")
    run.add_argument("--max-cost-usd", type=_positive, help="stop the hosted row at this cost")
    run.add_argument(
        "--live-filler",
        action="store_true",
        help="speak the filler lines to the model too (the control run of TD-9)",
    )
    check = commands.add_parser("check-results", help="fail unless a suite's results are complete")
    _selection(check, "comma-separated, e.g. B0,B1; every arm the suite's run plan needs")
    check.add_argument("--model", action="append", help="check this model only; repeatable")
    score = commands.add_parser(
        "score", help="score result files again from their transcripts under eval/runs/"
    )
    score.add_argument("results", nargs="+", type=Path, help="result files to score in place")
    return parser


def _selection(p: argparse.ArgumentParser, arms_help: str) -> None:
    p.add_argument("--suite", required=True)
    p.add_argument("--arms", default="", help=arms_help)
    p.add_argument("--seeds", default="1", help="n for every arm, or e.g. 1,B4=3")
    p.add_argument("--set", dest="set_name", choices=script.SETS, default="test")


def _positive(text: str) -> float:
    value = float(text)
    if value <= 0:
        raise argparse.ArgumentTypeError(f"{text}: want more than 0")
    return value


def _arms(args: argparse.Namespace) -> list[str]:
    return [a for a in args.arms.split(",") if a]


def _run(args: argparse.Namespace) -> int:
    cfg = RunConfig(
        suite=args.suite,
        model=args.model,
        arms=_arms(args),
        seeds=runner.parse_seeds(args.seeds),
        set_name=args.set_name,
        max_cost_usd=args.max_cost_usd,
        live_filler=args.live_filler,
    )
    # A run stopped by an error still writes its finished arms, unscored:
    # `score` scores them.
    written = runner.run(cfg, runner.Paths.of(server.repo_root()))
    return _score(written)


def _score(paths: list[Path]) -> int:
    root = server.repo_root()
    for path in paths:
        score_file(path, root)
        print(f"wrote {path}")
    return 0


def _check_results(args: argparse.Namespace) -> int:
    arms = _arms(args)
    if not arms:
        # Which arms a suite needs is its run plan's call (evaluation plan
        # section 8), so the caller names them.
        print("check-results: give --arms", file=sys.stderr)
        return 1
    paths = runner.Paths.of(server.repo_root())
    frozen = script.check_frozen(paths.suites, args.suite) if args.set_name == "test" else None
    suite_dir = paths.results / args.suite
    models = args.model and [results.model_dir(m) for m in args.model]
    models = models or sorted(d.name for d in suite_dir.glob("*") if d.is_dir())
    if not models:
        print(f"check-results: no results under {suite_dir}", file=sys.stderr)
        return 1
    seeds = runner.parse_seeds(args.seeds)
    found = []
    for m in models:
        base = suite_dir / m if args.set_name == "test" else suite_dir / m / "dev"
        for arm in arms:
            for seed in range(1, runner.seed_count(seeds, arm) + 1):
                path = base / results.file_name(arm, seed, False)
                found += results.problems(path, frozen)
    for p in found:
        print(f"check-results: {p}", file=sys.stderr)
    return 1 if found else 0


def run_smoke(twice: bool) -> int:
    """Build the server, run the smoke script once or twice, and compare."""
    root = server.repo_root()
    binary = server.build(root)
    smoke = script.load(root / SMOKE_SCRIPT)
    runs = 2 if twice else 1
    outputs = []
    for n in range(1, runs + 1):
        out = root / SMOKE_RUNS / f"run-{n}"
        _run_once(binary, smoke, out)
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


def _run_once(binary: Path, smoke: script.Script, out: Path) -> None:
    timeout = server.FAKE_HEALTH_TIMEOUT_S
    with (
        tempfile.TemporaryDirectory() as data,
        server.serve(binary, Path(data), FAKE, timeout) as url,
    ):
        with Client(url) as client:
            session = client.create_session()
            says = [s.say for s in smoke.steps if s.say]
            transcripts = [session.turn(s.to, s.text) for s in says]
    # A turn without exactly one decision and one done fails here, before
    # anything is written.
    metrics = _metrics(transcripts)
    timings = [{"ttft_ms": _round(t.ttft_ms), "done_ms": _round(t.done_ms)} for t in transcripts]
    out.mkdir(parents=True, exist_ok=True)
    results.write_json(out / "metrics.json", metrics)
    results.write_json(out / "timings.json", {"turns": timings})


def _round(ms: float | None) -> float | None:
    return None if ms is None else round(ms, TIMING_DECIMALS)
