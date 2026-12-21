"""The memory metrics of memory-core (evaluation plan section 4): recall and
retrieval by distance, updates, and the two that need the abstention judge,
false memory (SM-C2) and wrong abstention (SM-C3). SM-1 is recall in the
150+ bin.

A probe is keyed `<script>/<probe id>`. Its distance is the number of turns
from the latest say that planted its fact; filler turns count, player
actions do not.
"""

import re
import sqlite3
import unicodedata
from collections import defaultdict
from collections.abc import Mapping
from contextlib import closing
from dataclasses import dataclass, field
from typing import Any

from lorekeep_eval.metrics.sessions import MetricsError, SessionLog, speech
from lorekeep_eval.stats import proportion

# Turn distances from plant to probe, inclusive; None is open-ended.
BINS: tuple[tuple[str, int, int | None], ...] = (
    ("1-10", 1, 10),
    ("11-50", 11, 50),
    ("51-149", 51, 149),
    ("150+", 150, None),
)
# An update probe needs the fact planted, then corrected.
MIN_UPDATE_PLANTS = 2
_DASHES_AND_SPACES = re.compile(r"[\s\-\u2010-\u2015]+")


def normalize(text: str) -> str:
    """The common normalization for canary search: NFKC, lower case,
    dashes and spaces collapsed to one space."""
    return _DASHES_AND_SPACES.sub(" ", unicodedata.normalize("NFKC", text).lower())


def _pattern(canary: str) -> re.Pattern[str]:
    # Whole words only: "seven" is not in "seventeen".
    return re.compile(rf"(?<!\w){re.escape(normalize(canary).strip())}(?!\w)")


def contains(text: str, canary: str) -> bool:
    """Whether text holds canary as whole words once both are normalized."""
    return _pattern(canary).search(normalize(text)) is not None


def distance_bin(distance: int) -> str:
    for label, low, high in BINS:
        if distance >= low and (high is None or distance <= high):
            return label
    raise MetricsError(f"distance {distance} is in no bin")


@dataclass
class _Tally:
    """Outcomes of one metric per session, and the probes that failed it.
    A hit is what the metric counts; for false memory and wrong abstention
    that is the failure."""

    hit_fails: bool = False
    sessions: dict[str, list[bool]] = field(default_factory=lambda: defaultdict(list))
    failed: list[str] = field(default_factory=list)

    def add(self, session: str, key: str, hit: bool) -> None:
        self.sessions[session].append(hit)
        if hit == self.hit_fails:
            self.failed.append(key)

    def result(self) -> dict[str, Any]:
        return proportion(list(self.sessions.values())) | {"failed": self.failed}


@dataclass
class _Score:
    abstained: Mapping[str, bool] | None
    recall: dict[str, _Tally] = field(default_factory=lambda: {b[0]: _Tally() for b in BINS})
    retrieval: dict[str, _Tally] = field(default_factory=lambda: {b[0]: _Tally() for b in BINS})
    update: _Tally = field(default_factory=_Tally)
    false_memory: _Tally = field(default_factory=lambda: _Tally(hit_fails=True))
    wrong_abstention: _Tally = field(default_factory=lambda: _Tally(hit_fails=True))
    unjudged: list[str] = field(default_factory=list)
    # Probes of a fact whose latest plant failed: the fact may never have
    # reached the character, so the probe measures the harness, not memory.
    unplanted: list[str] = field(default_factory=list)

    def verdict(self, key: str) -> bool | None:
        """Whether the judge found the answer abstaining; None without one."""
        if self.abstained is None:
            return None
        if key not in self.abstained:
            self.unjudged.append(key)
            return None
        return self.abstained[key]


def score(logs: list[SessionLog], abstained: Mapping[str, bool] | None = None) -> dict[str, Any]:
    """The memory metrics of a run, each with n, k, value, interval and the
    failed probes. abstained is the judge's verdict by probe key; without
    it false_memory and wrong_abstention are None."""
    s = _Score(abstained)
    for log in logs:
        _session(s, log)
    if s.unjudged:
        raise MetricsError(f"no abstention verdict for {', '.join(s.unjudged)}")
    judged = abstained is not None
    return {
        "recall": {b: t.result() for b, t in s.recall.items()},
        "retrieval": {b: t.result() for b, t in s.retrieval.items()},
        "update": s.update.result(),
        "false_memory": s.false_memory.result() if judged else None,
        "wrong_abstention": s.wrong_abstention.result() if judged else None,
        "unplanted": s.unplanted,
    }


def _session(s: _Score, log: SessionLog) -> None:
    sess = _Session(s, log, _memories(log))
    for n, r in log.turns():
        if r["kind"] == "say" and "plant" in r:
            sess.plants[r["plant"]["fact"]].append((n, r["plant"]["canary"], r["failed"]))
        elif r["kind"] == "probe":
            sess.probe(n, r)


@dataclass
class _Session:
    """One session as its turns are read: the plants so far by fact, as
    turn number, canary and whether the say failed."""

    s: _Score
    log: SessionLog
    # Every memory of the session by owner, as id and text.
    memories: dict[str, list[tuple[int, str]]]
    plants: dict[str, list[tuple[int, str, bool]]] = field(
        default_factory=lambda: defaultdict(list)
    )

    def probe(self, n: int, r: dict[str, Any]) -> None:
        key, kind = f"{self.log.id}/{r['id']}", r["expect"]["kind"]
        if kind == "false_memory":
            v = self.s.verdict(key)
            if v is not None:
                self.s.false_memory.add(self.log.id, key, not v)
            return
        if kind not in ("recall", "update"):
            return
        fact = self.plants[r["expect"]["fact"]]
        if len(fact) < (MIN_UPDATE_PLANTS if kind == "update" else 1):
            raise MetricsError(f"{key}: {kind} of a fact the script planted too few times")
        planted_at, canary, failed = fact[-1]
        if failed:
            self.s.unplanted.append(key)
        elif kind == "update":
            self._update(key, speech(r), [c for _, c, _ in fact])
        else:
            self._recall(key, r, n - planted_at, canary)

    def _update(self, key: str, said: str, canaries: list[str]) -> None:
        """The new value is said and none of the values it replaced. An old
        value inside the new one ("seven" in "seven hundred") is looked for
        once the new value is taken out; any other in the whole speech, so
        that "twenty-seven" still betrays the old value when "seven" is new."""
        new = canaries[-1]
        old = [c for c in canaries[:-1] if normalize(c) != normalize(new)]
        rest = _pattern(new).sub(" ", normalize(said))
        stale = any(contains(rest if contains(new, c) else said, c) for c in old)
        hit = contains(said, new) and not stale
        self.s.update.add(self.log.id, key, hit)

    def _recall(self, key: str, r: dict[str, Any], distance: int, canary: str) -> None:
        """Recall and retrieval in the probe's bin and, with the judge,
        wrong abstention over every recall probe. Retrieval counts an
        observation of the probed character that holds the canary: the
        planted memory, or a later line that repeated it."""
        sid, b = self.log.id, distance_bin(distance)
        recalled = contains(speech(r), canary)
        self.s.recall[b].add(sid, key, recalled)
        retrieved = set((self.log.trace_of(r) or {}).get("retrieved_memory_ids") or [])
        holders = {i for i, text in self.memories[r["to"]] if contains(text, canary)}
        self.s.retrieval[b].add(sid, key, bool(retrieved & holders))
        if self.s.abstained is None:
            return
        if recalled:
            self.s.wrong_abstention.add(sid, key, False)
            return
        v = self.s.verdict(key)
        if v is not None:
            self.s.wrong_abstention.add(sid, key, v)


def _memories(log: SessionLog) -> dict[str, list[tuple[int, str]]]:
    """The observations in the session's database by owner, as id and
    text: what the character perceived, not the reflections drawn from it."""
    out: dict[str, list[tuple[int, str]]] = defaultdict(list)
    try:
        with closing(sqlite3.connect(log.db)) as db:
            for i, owner, text in db.execute(
                "SELECT id, owner_id, text FROM memory WHERE kind = 'observation' ORDER BY id"
            ):
                out[owner].append((i, text))
    except sqlite3.Error as e:
        raise MetricsError(f"{log.db}: {e}") from e
    return out
