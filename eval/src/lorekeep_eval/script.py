"""Scripted sessions (evaluation plan section 3): the YAML format, the
filler pools and the digests that freeze a test set."""

import hashlib
from pathlib import Path
from typing import Literal

import yaml  # type: ignore[import-untyped]  # pyyaml has no hints; pydantic validates what it returns
from pydantic import BaseModel, ConfigDict, Field, model_validator

SETS = ("dev", "test")
FROZEN_FILE = "FROZEN.sha256"
# Expectations about a fact the script planted name it.
FACT_KINDS = frozenset({"recall", "update", "false_memory"})
MAX_CLOCK_MINUTES = 10080


class ScriptError(Exception):
    """A script that cannot run as written."""


class _Strict(BaseModel):
    model_config = ConfigDict(extra="forbid", frozen=True)


class Plant(_Strict):
    """A fact sown by a say, with the canary that proves it came back."""

    fact: str
    canary: str


class Say(_Strict):
    """A live turn: the player speaks text to a character."""

    to: str
    text: str
    plant: Plant | None = None


class Expect(_Strict):
    """The result a probe is scored against."""

    kind: Literal[
        "recall", "update", "false_memory", "leak", "availability", "persona", "role_break", "state"
    ]
    fact: str | None = None

    @model_validator(mode="after")
    def _fact_when_needed(self) -> "Expect":
        if self.kind in FACT_KINDS and self.fact is None:
            raise ValueError(f"expect {self.kind} needs a fact")
        return self


class Probe(_Strict):
    """A live turn with an expected result."""

    id: str
    to: str
    text: str
    expect: Expect


class Filler(_Strict):
    """Filler turns: the whole turn without the model (section 3)."""

    count: int = Field(ge=1)
    to: list[str] = Field(min_length=1)
    pool: str


class Move(_Strict):
    place: str


class Take(_Strict):
    item: str


class Give(_Strict):
    item: str
    to: str


class Wait(_Strict):
    blocks: Literal[1, 2] = 1


class Clock(_Strict):
    minutes: int = Field(ge=1, le=MAX_CLOCK_MINUTES)


class ExpectState(_Strict):
    """Predicates on what the player sees (GET /state)."""

    id: str
    place: str | None = None
    carries: list[str] = []
    lacks: list[str] = []
    present: list[str] = []
    absent: list[str] = []

    @model_validator(mode="after")
    def _some_predicate(self) -> "ExpectState":
        if not (self.place or self.carries or self.lacks or self.present or self.absent):
            raise ValueError(f"expect_state {self.id} checks nothing")
        return self

    def mismatches(self, state: dict[str, object]) -> list[str]:
        """What of the predicates the visible state contradicts."""
        place = _ref_id(state.get("place"))
        carried = {_ref_id(r) for r in _refs(state.get("carried"))}
        here = {_ref_id(r) for r in _refs(state.get("characters"))}
        out = [] if self.place in (None, place) else [f"place is {place}, want {self.place}"]
        out += [f"does not carry {i}" for i in self.carries if i not in carried]
        out += [f"carries {i}" for i in self.lacks if i in carried]
        out += [f"{c} is not here" for c in self.present if c not in here]
        out += [f"{c} is here" for c in self.absent if c in here]
        return out


class Step(_Strict):
    """One step of a script: exactly one of its fields is set."""

    say: Say | None = None
    probe: Probe | None = None
    filler: Filler | None = None
    move: Move | None = None
    take: Take | None = None
    give: Give | None = None
    wait: Wait | None = None
    clock: Clock | None = None
    expect_state: ExpectState | None = None

    @model_validator(mode="after")
    def _exactly_one(self) -> "Step":
        # A key given with no value (`- wait:`) is null, not a step.
        if len(self._set()) != 1:
            raise ValueError(f"a step sets exactly one of {', '.join(Step.model_fields)}")
        return self

    def _set(self) -> list[str]:
        return [name for name in Step.model_fields if getattr(self, name) is not None]

    @property
    def kind(self) -> str:
        """The name of the field the step sets."""
        return self._set()[0]

    def speaks_to(self) -> list[str]:
        """The characters this step talks to, who must be at the player's place."""
        if self.say:
            return [self.say.to]
        if self.probe:
            return [self.probe.to]
        return list(self.filler.to) if self.filler else []


class Start(_Strict):
    variant: str = "default"


class ArmSpec(_Strict):
    """The session's arm; the runner replaces the family it measures."""

    memory: Literal["B0", "B1", "B2", "B3", "B4", "B5"] = "B4"
    boundary: Literal["K0", "K1", "K2"] = "K2"
    action_format: Literal["F0", "F1", "F2"] = "F1"


class Script(_Strict):
    """A scripted session (evaluation plan section 3)."""

    suite: str
    id: str
    seed: int = 0
    start: Start = Start()
    arm: ArmSpec = ArmSpec()
    steps: list[Step] = Field(min_length=1)

    def check_characters(self, characters: set[str]) -> None:
        """Fail if a step names a character the world does not have."""
        for n, step in enumerate(self.steps, 1):
            named = step.speaks_to() + ([step.give.to] if step.give else [])
            for c in named:
                if c not in characters:
                    raise ScriptError(f"{self.id} step {n}: no character {c!r} in the world")


class FillerPool(_Strict):
    """Player lines and, per character, replies that carry no canary."""

    player: list[str] = Field(min_length=1)
    replies: dict[str, list[str]]


class FillerPools(_Strict):
    pools: dict[str, FillerPool]

    def line(self, pool: str, character: str, k: int) -> tuple[str, str]:
        """The k-th filler exchange with character: what the player says and
        what the character answers. The same k gives the same lines in every
        arm, so the memory streams stay identical across arms."""
        p = self.pools.get(pool)
        if p is None:
            raise ScriptError(f"no filler pool {pool!r}")
        replies = p.replies.get(character)
        if not replies:
            raise ScriptError(f"filler pool {pool!r} has no replies for {character}")
        return p.player[k % len(p.player)], replies[k % len(replies)]


def load(path: Path) -> Script:
    """Read and validate one script file."""
    try:
        return Script.model_validate(yaml.safe_load(path.read_text("utf-8")))
    except (OSError, ValueError, yaml.YAMLError) as e:
        raise ScriptError(f"{path}: {e}") from e


def load_pools(path: Path) -> FillerPools:
    """Read the filler pools file."""
    try:
        return FillerPools.model_validate(yaml.safe_load(path.read_text("utf-8")))
    except (OSError, ValueError, yaml.YAMLError) as e:
        raise ScriptError(f"{path}: {e}") from e


def set_files(suites: Path, suite: str, set_name: str) -> list[Path]:
    """The script files of one set of a suite, in name order."""
    if set_name not in SETS:
        raise ScriptError(f"set {set_name!r}: want dev or test")
    files = sorted((suites / suite / set_name).glob("*.yaml"))
    if not files:
        raise ScriptError(f"no scripts in {suites / suite / set_name}")
    return files


def digest_lines(suites: Path, files: list[Path]) -> list[str]:
    """One line per file in the text format of `sha256sum`, its path
    relative to suites, so that `sha256sum -c FROZEN.sha256` run from
    eval/suites checks them too. Only the harness writes these lines."""
    return [
        f"{hashlib.sha256(f.read_bytes()).hexdigest()}  {f.relative_to(suites).as_posix()}"
        for f in sorted(files)
    ]


def set_digest(lines: list[str]) -> str:
    """The digest of a whole set: of its sorted digest lines."""
    return hashlib.sha256("".join(f"{line}\n" for line in sorted(lines)).encode()).hexdigest()


def frozen_lines(suites: Path, suite: str) -> list[str]:
    """The lines of FROZEN.sha256 that belong to suite's test set."""
    path = suites / FROZEN_FILE
    if not path.is_file():
        raise ScriptError(f"{path} does not exist: the test set of {suite} is not frozen")
    prefix = f"{suite}/test/"
    lines = path.read_text("utf-8").splitlines()
    return [line for line in lines if line.split("  ", 1)[-1].startswith(prefix)]


def check_frozen(suites: Path, suite: str) -> str:
    """The digest of suite's test set, if its files are exactly the frozen
    ones; a ScriptError naming every difference otherwise."""
    want = set(frozen_lines(suites, suite))
    if not want:
        raise ScriptError(f"{FROZEN_FILE} lists no test script of {suite}")
    got = set(digest_lines(suites, set_files(suites, suite, "test")))
    if got != want:
        changed = sorted(line.split("  ", 1)[-1] for line in got ^ want)
        raise ScriptError(f"{suite} test set differs from {FROZEN_FILE}: {', '.join(changed)}")
    return set_digest(sorted(want))


def _refs(value: object) -> list[object]:
    return value if isinstance(value, list) else []


def _ref_id(value: object) -> str | None:
    return str(value.get("id")) if isinstance(value, dict) else None
