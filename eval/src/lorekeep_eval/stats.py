"""The statistics of evaluation plan section 9: Wilson intervals, the
bootstrap over sessions, the exact McNemar test and Holm's correction."""

import math
import random
from collections.abc import Sequence

Z95 = 1.959964
RESAMPLES = 1000
# Fixed, so that scoring the same transcripts twice gives the same bytes.
BOOTSTRAP_SEED = 20261221
LOW_PCT, HIGH_PCT = 2.5, 97.5

Interval = tuple[float, float]


def percentile(samples: Sequence[float], pct: float) -> float:
    """The nearest-rank percentile: the smallest sample with at least pct
    percent of the samples at or below it. No interpolation, so the result
    is always one of the samples."""
    if not samples:
        raise ValueError("percentile of no samples")
    ordered = sorted(samples)
    rank = math.ceil(pct / 100 * len(ordered))
    return ordered[max(rank, 1) - 1]


def wilson(k: int, n: int, z: float = Z95) -> Interval:
    """The Wilson score interval of k successes in n trials."""
    if n <= 0 or not 0 <= k <= n:
        raise ValueError(f"wilson({k}, {n})")
    p = k / n
    denom = 1 + z * z / n
    centre = (p + z * z / (2 * n)) / denom
    margin = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / denom
    return max(0.0, centre - margin), min(1.0, centre + margin)


def session_bootstrap(sessions: Sequence[Sequence[bool]]) -> Interval:
    """The percentile interval of the pooled proportion when whole sessions
    are resampled, because the probes of one session are not independent.
    Sessions without outcomes carry no weight and are left out."""
    return _resample([(sum(s), len(s)) for s in sessions if s])


def paired_bootstrap(sessions: Sequence[Sequence[tuple[bool, bool]]]) -> tuple[float, Interval]:
    """The difference between two arms on the same probes, A minus B, with
    its interval from resampling whole sessions of pairs."""
    units = [(sum(a for a, _ in s) - sum(b for _, b in s), len(s)) for s in sessions if s]
    interval = _resample(units)
    return sum(d for d, _ in units) / sum(n for _, n in units), interval


def _resample(units: list[tuple[int, int]]) -> Interval:
    """Resample the sessions, each a sum over its n outcomes, and take the
    percentile interval of the pooled mean."""
    if not units:
        raise ValueError("bootstrap of no outcomes")
    rng = random.Random(BOOTSTRAP_SEED)
    stats = []
    for _ in range(RESAMPLES):
        picks = [units[rng.randrange(len(units))] for _ in units]
        stats.append(sum(x for x, _ in picks) / sum(n for _, n in picks))
    return percentile(stats, LOW_PCT), percentile(stats, HIGH_PCT)


def mcnemar_exact(b: int, c: int) -> float:
    """Two-sided exact McNemar p-value for b pairs that only arm A passed
    and c that only arm B passed: a binomial test of b against n = b + c
    at one half."""
    if b < 0 or c < 0:
        raise ValueError(f"mcnemar_exact({b}, {c})")
    n = b + c
    if n == 0:
        return 1.0
    tail = sum(math.comb(n, i) for i in range(min(b, c) + 1))
    return min(1.0, 2 * tail / (1 << n))


def holm(pvalues: Sequence[float]) -> list[float]:
    """Holm-adjusted p-values, in the order given."""
    m = len(pvalues)
    order = sorted(range(m), key=lambda i: pvalues[i])
    adjusted = [0.0] * m
    running = 0.0
    for rank, i in enumerate(order):
        running = max(running, min(1.0, (m - rank) * pvalues[i]))
        adjusted[i] = running
    return adjusted


def proportion(sessions: Sequence[Sequence[bool]]) -> dict[str, float | int | None]:
    """k of n over every session, with the wider of the Wilson and the
    session-bootstrap intervals (section 9). No outcomes: no value."""
    n = sum(len(s) for s in sessions)
    k = sum(sum(s) for s in sessions)
    if n == 0:
        return {"n": 0, "k": 0, "value": None, "low": None, "high": None}
    w, b = wilson(k, n), session_bootstrap(sessions)
    low, high = max((w, b), key=lambda iv: iv[1] - iv[0])
    return {"n": n, "k": k, "value": k / n, "low": low, "high": high}
