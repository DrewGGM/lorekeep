"""The sessions of a run as the metrics read them.

A run directory under eval/runs/ holds, per script, the transcript
`<id>.jsonl` (one line per step, one per filler turn), the trace
`<id>.trace.json` and the session database `<id>.db`.
"""

import json
from collections.abc import Iterator
from dataclasses import dataclass
from pathlib import Path
from typing import Any

TURN_KINDS = frozenset({"say", "probe", "filler"})


class MetricsError(Exception):
    """Transcripts that cannot be scored as they are."""


@dataclass(frozen=True)
class SessionLog:
    """What one script left behind in its run directory."""

    id: str
    records: list[dict[str, Any]]
    # Trace rows by turn id.
    trace: dict[str, dict[str, Any]]
    db: Path

    def turns(self) -> Iterator[tuple[int, dict[str, Any]]]:
        """Every turn record with its number in the session, from 1. Player
        actions and clock steps are not turns."""
        n = 0
        for r in self.records:
            if r["kind"] in TURN_KINDS:
                n += 1
                yield n, r

    def live(self) -> Iterator[tuple[int, dict[str, Any]]]:
        """The live turns that count for latency and tokens: a say or a
        probe. Filler is left out even when a control run speaks it to the
        live model (section 3)."""
        return ((n, r) for n, r in self.turns() if r["kind"] != "filler")

    def trace_of(self, record: dict[str, Any]) -> dict[str, Any] | None:
        """The trace row of a turn; none for one the server refused
        before its stream started."""
        turn_id = record.get("turn_id")
        return self.trace.get(turn_id) if turn_id else None


def load(run_dir: Path, ids: list[str]) -> list[SessionLog]:
    """The sessions of a run, in the order of its scripts."""
    logs = []
    for sid in ids:
        try:
            lines = (run_dir / f"{sid}.jsonl").read_text("utf-8").splitlines()
            records = [json.loads(line) for line in lines]
            rows = json.loads((run_dir / f"{sid}.trace.json").read_text("utf-8"))
            trace = {str(t["turn_id"]): t for t in rows}
        except (OSError, ValueError, KeyError, TypeError) as e:
            raise MetricsError(f"{run_dir}: {sid}: {e!r}") from e
        db = run_dir / f"{sid}.db"
        if not db.is_file():
            raise MetricsError(f"{db}: missing")
        logs.append(SessionLog(sid, records, trace, db))
    return logs


def speech(record: dict[str, Any]) -> str:
    """The speech the player was shown: the deltas in order, restarted by
    every speech.replace of the output guard."""
    text = ""
    for e in record.get("events", []):
        if e["name"] == "speech.delta":
            text += e["data"]["text"]
        elif e["name"] == "speech.replace":
            text = e["data"]["text"]
    return text
