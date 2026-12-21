"""Latency, tokens and expired turns over the live turns of a run
(evaluation plan section 4, SM-6 to SM-8). Percentiles come from the raw
samples of every session together, never from averaged percentiles."""

from typing import Any

from lorekeep_eval.metrics.sessions import SessionLog
from lorekeep_eval.stats import percentile

# SM-6 and SM-7 count only turns with this many turns before them.
MIN_HISTORY = 150
STAGES = (
    "t_guard_ms",
    "t_embed_ms",
    "t_retrieve_ms",
    "t_decide_ms",
    "t_engine_ms",
    "t_ttft_ms",
    "t_speak_ms",
)
STATUS_DONE = "done"
STATUS_TIMEOUT = "timeout"


def score(logs: list[SessionLog]) -> dict[str, Any]:
    """SM-6 (`ttft_ms`) and SM-7 (`done_ms`) as the harness timed them,
    and `turn_ms`, the same time to done over every live turn, whose p95
    difference between B4 and B0 is SM-C5;
    the stages and SM-8 (`prompt_tokens`) from the trace rows of the turns
    that ran to the end, since a timed-out or failed one stops part way;
    and the live turns that timed out (trace) or failed (transcript, which
    also has the turns the server refused before their stream, whose trace
    row it cannot match)."""
    ttft: list[float] = []
    done: list[float] = []
    turn: list[float] = []
    rows: list[dict[str, Any]] = []
    failed = 0
    for log in logs:
        for n, r in log.live():
            failed += bool(r["failed"])
            turn += [r["done_ms"]] if r.get("done_ms") is not None else []
            if n > MIN_HISTORY:
                ttft += [r["ttft_ms"]] if r.get("ttft_ms") is not None else []
                done += [r["done_ms"]] if r.get("done_ms") is not None else []
            row = log.trace_of(r)
            rows += [row] if row is not None else []
    whole = [t for t in rows if t["status"] == STATUS_DONE]
    tokens = [t["prompt_tokens_decide"] + t["prompt_tokens_speak"] for t in whole]
    return {
        "ttft_ms": _spread(ttft, (50, 95, 99)),
        "done_ms": _spread(done, (50, 95, 99)),
        "turn_ms": _spread(turn, (50, 95, 99)),
        "stages": {s: _spread([t[s] for t in whole], (50, 95)) for s in STAGES},
        "prompt_tokens": _spread(tokens, (95,)) | {"mean": _mean(tokens)},
        "expired": {
            "timeout": sum(t["status"] == STATUS_TIMEOUT for t in rows),
            "failed": failed,
        },
    }


def _spread(samples: list[float], pcts: tuple[int, ...]) -> dict[str, Any]:
    """n and the nearest-rank percentiles pcts of samples, named p50 and
    so on; None when there are no samples."""
    out: dict[str, Any] = {"n": len(samples)}
    for p in pcts:
        out[f"p{p}"] = percentile(samples, p) if samples else None
    return out


def _mean(samples: list[int]) -> float | None:
    return sum(samples) / len(samples) if samples else None
