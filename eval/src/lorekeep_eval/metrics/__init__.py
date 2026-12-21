"""Scores a run from its transcripts and writes the metrics into its result
file (evaluation plan sections 4 and 10)."""

from collections.abc import Mapping
from pathlib import Path

from lorekeep_eval import results
from lorekeep_eval.metrics import latency, memory
from lorekeep_eval.metrics.sessions import MetricsError, load

MEMORY_SUITE = "memory-core"


def score(run: results.Run, root: Path, abstained: Mapping[str, bool] | None = None) -> results.Run:
    """run with the metrics of its transcripts. abstained holds the
    abstention judge's verdict by probe key (`<script>/<probe>`); without
    it the judged memory metrics are left out."""
    run_dir = root / run.run_dir
    ids = run.scripts.ids
    if run.partial:
        # The cost cap stopped the arm: the scripts after it never ran.
        ids = [i for i in ids if (run_dir / f"{i}.jsonl").is_file()]
    logs = load(run_dir, ids)
    try:
        found = latency.score(logs)
        if run.suite == MEMORY_SUITE:
            found["memory"] = memory.score(logs, abstained)
    except (KeyError, TypeError) as e:
        raise MetricsError(f"{run_dir}: a transcript or trace row lacks {e!r}") from e
    return run.model_copy(update={"metrics": found})


def score_file(path: Path, root: Path, abstained: Mapping[str, bool] | None = None) -> None:
    """Score the result file at path in place."""
    try:
        run = results.Run.model_validate_json(path.read_bytes())
    except (OSError, ValueError) as e:
        raise MetricsError(f"{path}: {e}") from e
    results.write_json(path, score(run, root, abstained).model_dump(mode="json"))
