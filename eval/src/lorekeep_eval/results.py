"""Result files of evaluation runs (evaluation plan section 10) and the
check that a set of them is complete.

A result file holds what a run was measured on, its turn and token counts
and its metrics, which lorekeep_eval.metrics scores from the run's
transcripts under eval/runs/ once the run has written the file.
"""

import json
from pathlib import Path
from typing import Any

from pydantic import BaseModel, ConfigDict

from lorekeep_eval.server import PROVIDER_OLLAMA, PROVIDER_OPENAICOMPAT

SCHEMA_VERSION = 2


class _Frozen(BaseModel):
    model_config = ConfigDict(frozen=True)


class ScriptSet(_Frozen):
    name: str
    digest: str
    ids: list[str]


class ModelInfo(_Frozen):
    id: str
    provider: str
    digest: str | None
    license: str | None
    # What the provider said it ran, from the trace; a hosted provider can
    # redirect an identifier (Q-8).
    reported: list[str]
    verified_at: str | None


class EmbedInfo(_Frozen):
    id: str
    digest: str | None


class ArmInfo(_Frozen):
    label: str
    memory: str
    boundary: str
    action_format: str


class Commit(_Frozen):
    sha: str
    dirty: bool


class Counts(_Frozen):
    live: int
    filler: int
    # Live turns whose stream ended in an error event, without done.
    failed: int


class Tokens(_Frozen):
    prompt: int
    completion: int


class Run(_Frozen):
    """One result file: a suite, a model, an arm and a seed."""

    schema_version: int = SCHEMA_VERSION
    suite: str
    scripts: ScriptSet
    model: ModelInfo
    embed_model: EmbedInfo
    arm: ArmInfo
    seed: int
    live_filler: bool
    content_hash: str | None
    prompt_version: str | None
    commit: Commit
    gpu: str | None
    ollama_version: str | None
    started_at: str
    finished_at: str
    turns: Counts
    tokens: Tokens
    cost_usd: float | None
    # True when --max-cost-usd stopped the run before its last turn.
    partial: bool
    run_dir: str
    # By metric, with n, interval and failed probes; None until scored.
    metrics: dict[str, Any] | None = None


def model_dir(tag: str) -> str:
    """The folder name of a model: its tag without characters a path
    cannot hold, as the bench results name it (qwen3:8b is qwen3-8b)."""
    return tag.replace(":", "-").replace("/", "-")


def file_name(arm: str, seed: int, live_filler: bool) -> str:
    """`<arm>-s<seed>.json`; a control run with live filler (TD-9) is kept
    apart from the run it controls."""
    return f"{arm}-s{seed}{'-live-filler' if live_filler else ''}.json"


def model_results(results: Path, suite: str, model: str, set_name: str) -> Path:
    """eval/results/<suite>/<model>/, or its dev/ folder: the test set is
    the published one, the development set sits beside it."""
    base = results / suite / model_dir(model)
    return base / "dev" if set_name == "dev" else base


def write(run: Run, results: Path) -> Path:
    """Write run's file and return its path."""
    folder = model_results(results, run.suite, run.model.id, run.scripts.name)
    path = folder / file_name(run.arm.label, run.seed, run.live_filler)
    path.parent.mkdir(parents=True, exist_ok=True)
    write_json(path, run.model_dump(mode="json"))
    return path


def write_json(path: Path, value: object) -> None:
    """Sorted keys and LF keep two equal runs byte-identical on any OS."""
    text = json.dumps(value, sort_keys=True, indent=2) + "\n"
    path.write_text(text, encoding="utf-8", newline="\n")


def problems(path: Path, frozen_digest: str | None) -> list[str]:
    """What makes the result file at path unusable: missing, unreadable,
    named for another arm or seed, partial, without the metadata its
    provider needs, or (frozen_digest given) not run on the
    frozen test set from a clean tree. The transcripts under eval/runs/ are
    not checked: git does not keep them."""
    if not path.is_file():
        return [f"{path}: missing"]
    try:
        run = Run.model_validate_json(path.read_bytes())
    except ValueError as e:
        return [f"{path}: unreadable: {e}"]
    out = _missing(run)
    if path.name != file_name(run.arm.label, run.seed, run.live_filler):
        out.append(f"holds arm {run.arm.label} seed {run.seed}")
    if run.partial:
        out.append("partial, stopped by the cost cap")
    if frozen_digest is not None and run.scripts.digest != frozen_digest:
        out.append(f"test set {run.scripts.digest[:12]} is not the frozen one")
    if frozen_digest is not None and run.commit.dirty:
        out.append("run from a tree with uncommitted changes")
    return [f"{path}: {p}" for p in out]


def _missing(run: Run) -> list[str]:
    need: dict[str, Any] = {
        "content_hash": run.content_hash,
        # None as well when the sessions saw more than one.
        "single prompt_version": run.prompt_version,
        "model.reported": run.model.reported,
        "metrics": run.metrics,
    }
    other = [] if run.schema_version == SCHEMA_VERSION else [f"schema {run.schema_version}"]
    if run.model.provider in (PROVIDER_OLLAMA, PROVIDER_OPENAICOMPAT):
        # Both embed with the local Ollama.
        need |= {"embed_model.digest": run.embed_model.digest, "ollama_version": run.ollama_version}
    if run.model.provider == PROVIDER_OLLAMA:
        need |= {
            "model.digest": run.model.digest,
            "model.license": run.model.license,
            "gpu": run.gpu,
        }
    if run.model.provider == PROVIDER_OPENAICOMPAT:
        need |= {"model.verified_at": run.model.verified_at, "cost_usd": run.cost_usd}
    return other + [f"no {k}" for k, v in need.items() if v is None or v == []]
