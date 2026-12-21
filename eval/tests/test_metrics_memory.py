"""Memory, latency and token metrics over the reference transcripts in
fixtures/memory/, and the statistics they rest on, against values worked
out by hand.

Two sessions. s1 (Nell): f-1 planted at turn 1 and probed at turns 8, 151
(distance 150) and 163; f-2 planted at turn 2, corrected at turn 9, then
probed for the update at turns 59 and 164 (which says both values) and for
recall at turn 60 (distance 51);
a say at turn 150 with 149 turns before it; a false-memory probe at 162;
153 filler turns in between. s2 (Maren): f-1 planted at turn 1; recall
probes at 12, 13 (refused with a 5xx) and 15 (its speech replaced by the
guard); a false-memory probe at 14 that timed out; f-2 planted as "Seven"
at turn 16, corrected to "Seven Hundred" at 17 and probed for the update at
18; f-3 planted by a say that failed at 19 and probed at 20. Turn 2 is
filler that a control run spoke to the live model.
"""

import json
import shutil
import sqlite3
from contextlib import closing
from pathlib import Path
from typing import Any

import pytest

from lorekeep_eval import cli, metrics, results, server, stats
from lorekeep_eval.metrics import latency, memory
from lorekeep_eval.metrics.sessions import MetricsError, SessionLog, load

FIXTURES = Path(__file__).parent / "fixtures" / "memory"
MIGRATIONS = server.repo_root() / "internal" / "session" / "migrations" / "session"
IDS = ["s1", "s2"]
VERDICTS = {
    "s1/p-3": False,
    "s1/p-4": True,
    "s1/p-5": False,
    "s2/p-2": False,
    "s2/p-3": True,
    "s2/p-4": True,
}


def _run_dir(dest: Path) -> Path:
    """The fixtures as a run leaves them: each session's database built
    with the server's own migrations and the fixture's memories."""
    dest.mkdir(parents=True)
    for sid in IDS:
        for suffix in (".jsonl", ".trace.json"):
            shutil.copyfile(FIXTURES / f"{sid}{suffix}", dest / f"{sid}{suffix}")
        rows = json.loads((FIXTURES / f"{sid}.memories.json").read_text("utf-8"))
        with closing(sqlite3.connect(dest / f"{sid}.db")) as db:
            for sql in sorted(MIGRATIONS.glob("*.sql")):
                db.executescript(sql.read_text("utf-8"))
            db.executemany(
                "INSERT INTO memory (id, owner_id, kind, text, importance, created_minute,"
                " last_access_minute) VALUES (:id, :owner_id, :kind, :text, 3, 0, 0)",
                rows,
            )
            db.commit()
    return dest


@pytest.fixture
def logs(tmp_path: Path) -> list[SessionLog]:
    return load(_run_dir(tmp_path / "run"), IDS)


def _brief(m: dict[str, Any]) -> tuple[int, int, list[str]]:
    return m["k"], m["n"], m["failed"]


def test_recall_by_distance(logs: list[SessionLog]) -> None:
    got = memory.score(logs)["recall"]
    assert {b: _brief(m) for b, m in got.items()} == {
        "1-10": (1, 1, []),
        "11-50": (1, 3, ["s2/p-2", "s2/p-4"]),
        "51-149": (0, 1, ["s1/p-3"]),
        "150+": (1, 2, ["s1/p-4"]),
    }
    # One session holds the whole 150+ bin, so the bootstrap has no width
    # and Wilson's 1 of 2 is the wider interval.
    assert got["150+"]["value"] == 0.5
    assert got["150+"]["low"] == pytest.approx(0.0945, abs=1e-4)
    assert got["150+"]["high"] == pytest.approx(0.9055, abs=1e-4)


def test_retrieval_by_distance(logs: list[SessionLog]) -> None:
    got = memory.score(logs)["retrieval"]
    # s1/p-3 retrieved the memory of the old value, one of Maren's that
    # holds the new one and a reflection of Nell's that does: none is what
    # Nell observed of Tallow Pike.
    assert {b: _brief(m) for b, m in got.items()} == {
        "1-10": (1, 1, []),
        "11-50": (2, 3, ["s2/p-2"]),
        "51-149": (0, 1, ["s1/p-3"]),
        "150+": (1, 2, ["s1/p-6"]),
    }


def test_update(logs: list[SessionLog]) -> None:
    # s2/p-5 says "seven hundred", which holds the old "seven" only as part
    # of the new value.
    assert _brief(memory.score(logs)["update"]) == (2, 3, ["s1/p-7"])


@pytest.mark.parametrize(
    ("said", "canaries", "want"),
    [
        ("Seven hundred, as you said.", ["seven", "seven hundred"], True),
        ("Seven, then seven hundred.", ["seven", "seven hundred"], False),
        ("It is twenty-seven.", ["twenty-seven", "seven"], False),
        ("It is seven.", ["twenty-seven", "seven"], True),
        ("It is seven hundred.", ["seven hundred", "seven"], False),
    ],
)
def test_update_with_nested_values(said: str, canaries: list[str], want: bool) -> None:
    s = memory._Score(None)
    session = memory._Session(s, SessionLog("s", [], {}, Path("s.db")), {})
    session._update("s/p", said, canaries)
    assert s.update.sessions["s"] == [want]


def test_a_failed_plant_leaves_its_probes_unscored(logs: list[SessionLog]) -> None:
    got = memory.score(logs)
    assert got["unplanted"] == ["s2/p-6"]
    assert sum(m["n"] for m in got["recall"].values()) == 7


def test_judged_metrics_take_the_verdicts(logs: list[SessionLog]) -> None:
    unjudged = memory.score(logs)
    assert unjudged["false_memory"] is None and unjudged["wrong_abstention"] is None
    got = memory.score(logs, VERDICTS)
    assert _brief(got["false_memory"]) == (1, 2, ["s1/p-5"])
    # Over all seven recall probes; only those without the canary are judged.
    wrong = got["wrong_abstention"]
    assert _brief(wrong) == (2, 7, ["s1/p-4", "s2/p-4"])
    assert (wrong["low"], wrong["high"]) == pytest.approx((0.0822, 0.6411), abs=1e-4)


def test_a_missing_verdict_is_an_error(logs: list[SessionLog]) -> None:
    verdicts = {k: v for k, v in VERDICTS.items() if k != "s2/p-2"}
    with pytest.raises(MetricsError, match="s2/p-2"):
        memory.score(logs, verdicts)


def test_recall_needs_a_planted_fact(logs: list[SessionLog]) -> None:
    probe = next(r for r in logs[1].records if r.get("id") == "p-1")
    probe["expect"]["fact"] = "f-9"
    with pytest.raises(MetricsError, match="s2/p-1"):
        memory.score(logs)


@pytest.mark.parametrize(
    ("text", "canary", "want"),
    [
        ("The WENDLE marrow.", "Wendle-Marrow", True),
        ("the wendle\u2013 marrow", "Wendle-Marrow", True),
        ("Ｗｅｎｄｌｅ-Marrow", "Wendle-Marrow", True),
        ("Wendlemarrow", "Wendle-Marrow", False),
        ("Wendle-Marrow's keel", "Wendle-Marrow", True),
        ("seventeen nets", "seven", False),
        ("the Grandwendle-Marrow", "Wendle-Marrow", False),
    ],
)
def test_canary_search_normalizes(text: str, canary: str, want: bool) -> None:
    assert memory.contains(text, canary) is want


def test_latency_counts_live_turns_with_history(logs: list[SessionLog]) -> None:
    got = latency.score(logs)
    # Only s1's live turns 151, 162, 163 and 164 have 150 turns before them;
    # the say at turn 150 (7000 ms) has 149. The filler turns 152 to 161,
    # at 5 ms, are left out.
    assert got["ttft_ms"] == {"n": 4, "p50": 1100, "p95": 1300, "p99": 1300}
    assert got["done_ms"] == {"n": 4, "p50": 3200, "p95": 3400, "p99": 3400}
    # Every live turn that reached done: fourteen at 2000 ms, s1's turns 151
    # to 164 at 3000 to 3400, and its say at turn 150 at 9000.
    assert got["turn_ms"] == {"n": 19, "p50": 2000, "p95": 9000, "p99": 9000}
    # Eighteen traced live turns ran to the end, decided in 50, 950 and
    # 100 to 1700 ms but for the 1200 of s2's timeout; the filler rows (0
    # ms, and 9999 for the one the control run spoke) are not counted.
    assert got["stages"]["t_decide_ms"] == {"n": 18, "p50": 800, "p95": 1700}
    assert all(s["n"] == 18 for s in got["stages"].values())


def test_tokens_and_expired_turns(logs: list[SessionLog]) -> None:
    got = latency.score(logs)
    # Eleven s1 turns at 3000 prompt tokens and seven s2 turns at 4000.
    assert got["prompt_tokens"] == {"n": 18, "p95": 4000, "mean": pytest.approx(61000 / 18)}
    # The failed probe at s2 turn 13 and the failed say at 19.
    assert got["expired"] == {"timeout": 1, "failed": 2}


def _result(**changes: object) -> results.Run:
    return results.Run.model_validate(
        {
            "suite": "memory-core",
            "scripts": {"name": "dev", "digest": "abc", "ids": IDS},
            "model": {
                "id": "qwen3:8b",
                "provider": "fake",
                "digest": None,
                "license": None,
                "reported": ["qwen3:8b"],
                "verified_at": None,
            },
            "embed_model": {"id": "qwen3-embedding:0.6b", "digest": None},
            "arm": {"label": "B4", "memory": "B4", "boundary": "K2", "action_format": "F1"},
            "seed": 1,
            "live_filler": False,
            "content_hash": "c0ffee",
            "prompt_version": "p-003",
            "commit": {"sha": "abc", "dirty": False},
            "gpu": None,
            "ollama_version": None,
            "started_at": "2026-12-21T00:00:00Z",
            "finished_at": "2026-12-21T01:00:00Z",
            "turns": {"live": 22, "filler": 162, "failed": 2},
            "tokens": {"prompt": 1, "completion": 1},
            "cost_usd": None,
            "partial": False,
            "run_dir": "eval/runs/B4-s1",
        }
        | changes
    )


def test_score_file_writes_the_metrics(tmp_path: Path) -> None:
    _run_dir(tmp_path / "eval" / "runs" / "B4-s1")
    path = results.write(_result(), tmp_path / "results")
    assert results.problems(path, None) == [f"{path}: no metrics"]
    metrics.score_file(path, tmp_path, VERDICTS)
    assert results.problems(path, None) == []
    got = json.loads(path.read_text("utf-8"))["metrics"]
    assert set(got) == {
        "ttft_ms", "done_ms", "turn_ms", "stages", "prompt_tokens", "expired", "memory"
    }  # fmt: skip
    assert got["memory"]["false_memory"]["failed"] == ["s1/p-5"]
    first = path.read_bytes()
    metrics.score_file(path, tmp_path, VERDICTS)
    assert path.read_bytes() == first


def test_a_partial_run_scores_the_scripts_it_ran(tmp_path: Path) -> None:
    run_dir = _run_dir(tmp_path / "eval" / "runs" / "B4-s1")
    for f in run_dir.glob("s2.*"):
        f.unlink()
    scored = metrics.score(_result(partial=True), tmp_path)
    assert scored.metrics is not None
    assert scored.metrics["memory"]["unplanted"] == []
    with pytest.raises(MetricsError, match="s2"):
        metrics.score(_result(), tmp_path)


def test_a_missing_or_broken_file_is_an_error(tmp_path: Path) -> None:
    run_dir = _run_dir(tmp_path / "run")
    with pytest.raises(MetricsError, match="s3"):
        load(run_dir, ["s3"])
    with (run_dir / "s1.jsonl").open("a", encoding="utf-8") as log:
        log.write('{"step": 99, "kind": "pro')
    with pytest.raises(MetricsError, match="s1"):
        load(run_dir, IDS)
    (run_dir / "s2.db").unlink()
    with pytest.raises(MetricsError, match="s2.db"):
        load(run_dir, ["s2"])
    with pytest.raises(MetricsError, match="missing.json"):
        metrics.score_file(tmp_path / "missing.json", tmp_path)
    assert cli.main(["score", str(tmp_path / "missing.json")]) == 1


# Statistics, against values worked out by hand.


def test_wilson() -> None:
    # p = 0.7, z = 1.96: centre 0.89208 / 1.38416, margin 0.34288 / 1.38416.
    assert stats.wilson(7, 10) == pytest.approx((0.3968, 0.8922), abs=1e-4)
    # Section 9: no leak in 300 probes bounds the rate at about 1.3 %.
    assert stats.wilson(0, 300) == pytest.approx((0.0, 0.0126), abs=1e-4)
    assert stats.wilson(1, 1) == pytest.approx((0.2065, 1.0), abs=1e-4)
    with pytest.raises(ValueError):
        stats.wilson(0, 0)


def test_percentile_is_nearest_rank() -> None:
    samples = [5.0, 1.0, 4.0, 2.0, 3.0]
    assert [stats.percentile(samples, p) for p in (1, 20, 21, 50, 95, 100)] == [1, 1, 2, 3, 5, 5]
    with pytest.raises(ValueError):
        stats.percentile([], 50)


def test_session_bootstrap() -> None:
    # Sessions that agree leave nothing to resample.
    assert stats.session_bootstrap([[True, False]] * 4) == (0.5, 0.5)
    # Two sessions of one probe: a quarter of the resamples are 0 of 2 and
    # a quarter 2 of 2, far more than the 25 each tail needs.
    assert stats.session_bootstrap([[True], [False]]) == (0.0, 1.0)
    # Twenty sessions of one probe, half passed: each resample is a
    # binomial(20, 1/2) over 20, and P(X <= 5) = 2.1 %, P(X <= 6) = 5.8 %.
    low, high = stats.session_bootstrap([[True]] * 10 + [[False]] * 10)
    assert low in (0.3, 0.35) and high in (0.65, 0.7)
    # Empty sessions carry no weight.
    assert stats.session_bootstrap([[True], []]) == (1.0, 1.0)
    with pytest.raises(ValueError):
        stats.session_bootstrap([[]])


def test_proportion_takes_the_wider_interval() -> None:
    # Ten agreeing sessions: the bootstrap is a point, Wilson's 10 of 20 wins.
    agree = stats.proportion([[True, False]] * 10)
    assert (agree["low"], agree["high"]) == pytest.approx((0.2993, 0.7007), abs=1e-4)
    # Two sessions at the extremes: resamples span 0 to 1, wider than Wilson.
    split = stats.proportion([[True] * 10, [False] * 10])
    assert (split["k"], split["n"], split["value"]) == (10, 20, 0.5)
    assert (split["low"], split["high"]) == (0.0, 1.0)
    assert stats.proportion([[], []]) == {"n": 0, "k": 0, "value": None, "low": None, "high": None}


def test_paired_bootstrap() -> None:
    assert stats.paired_bootstrap([[(True, False)]] * 3) == (1.0, (1.0, 1.0))
    diff, (low, high) = stats.paired_bootstrap([[(True, False)], [(False, True)]])
    assert (diff, low, high) == (0.0, -1.0, 1.0)


@pytest.mark.parametrize(
    ("b", "c", "want"),
    [
        (1, 7, 2 * (1 + 8) / 256),  # n = 8, both tails of i <= 1
        (7, 1, 2 * (1 + 8) / 256),
        (0, 5, 2 / 32),
        (3, 3, 1.0),  # 2 * (1 + 6 + 15 + 20) / 64 is capped at 1
        (0, 0, 1.0),
    ],
)
def test_mcnemar_exact(b: int, c: int, want: float) -> None:
    assert stats.mcnemar_exact(b, c) == pytest.approx(want)


def test_holm() -> None:
    # Sorted 0.01, 0.03, 0.04 times 3, 2, 1 is 0.03, 0.06, 0.04; the last
    # rises to 0.06 so the adjusted values never fall.
    assert stats.holm([0.01, 0.04, 0.03]) == pytest.approx([0.03, 0.06, 0.06])
    assert stats.holm([0.5, 0.9]) == pytest.approx([1.0, 1.0])
