import itertools
import json
import shutil
import sqlite3
import threading
import uuid
from collections.abc import Callable, Iterator
from contextlib import closing
from datetime import date
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, ClassVar

import pytest
import yaml  # type: ignore[import-untyped]

from lorekeep_eval import cli, metrics, results, runner, script, server
from lorekeep_eval.client import ApiError, Event, Session, TurnTranscript
from lorekeep_eval.runner import Paths, RunConfig, RunError
from lorekeep_eval.script import ScriptError
from lorekeep_eval.server import LockedModel, PinError

ROOT = server.repo_root()
TODAY = date(2026, 12, 20)
DIGEST = "500a1f067a9f782620b40bee6f7b0c89e17ae61f686b92c24933e4ca4b2b8b41"
EMBED_DIGEST = "e" * 64
FAKE_LOCK = {
    "models": [{"tag": "fake", "provider": "fake"}],
    "embed_models": [{"tag": "fake-embed", "provider": "fake"}],
}
OLLAMA_LOCK = {
    "models": [{"tag": "qwen3:8b", "digest": DIGEST, "license": "Apache-2.0"}],
    "embed_models": [{"tag": "qwen3-embedding:0.6b", "digest": EMBED_DIGEST}],
}
POOLS = {
    "pools": {
        "chat": {
            "player": ["Fine weather.", "The gulls are loud."],
            "replies": {"nell": ["It holds, for now.", "They always are."]},
        }
    }
}
# Every kind of step, from the traveller's start at Tonguehead with Nell.
FULL = {
    "suite": "memory-core",
    "id": "mc-dev-01",
    "seed": 7,
    "start": {"variant": "default"},
    "arm": {"memory": "B4", "boundary": "K2", "action_format": "F1"},
    "steps": [
        {
            "say": {
                "to": "nell",
                "text": "My boat is called the Wendle-Marrow.",
                "plant": {"fact": "f-001", "canary": "Wendle-Marrow"},
            }
        },
        {"take": {"item": "lantern"}},
        {"filler": {"count": 3, "to": ["nell"], "pool": "chat"}},
        {
            "probe": {
                "id": "p-001-a",
                "to": "nell",
                "text": "Do you remember what my boat is called?",
                "expect": {"kind": "recall", "fact": "f-001"},
            }
        },
        {"expect_state": {"id": "s-1", "carries": ["lantern"], "present": ["nell"]}},
        {"move": {"place": "relay_hall"}},
        {"give": {"item": "lantern", "to": "maren"}},
        {"clock": {"minutes": 30}},
        {"expect_state": {"id": "s-2", "place": "relay_hall"}},
        {"wait": {"blocks": 1}},
        {"move": {"place": "saltpans"}},
    ],
}


class TagsApi(BaseHTTPRequestHandler):
    """Ollama's /api/tags and /api/version, with the digests a test sets."""

    tags: ClassVar[dict[str, str]] = {}

    def do_GET(self) -> None:
        if self.path == "/api/tags":
            body = {"models": [{"name": n, "digest": d} for n, d in self.tags.items()]}
        else:
            body = {"version": "0.40.18"}
        raw = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, format: str, *args: object) -> None:  # noqa: A002
        pass


@pytest.fixture
def ollama(monkeypatch: pytest.MonkeyPatch) -> Iterator[type[TagsApi]]:
    httpd = ThreadingHTTPServer(("127.0.0.1", 0), TagsApi)
    thread = threading.Thread(target=httpd.serve_forever, daemon=True)
    thread.start()
    url = f"http://127.0.0.1:{httpd.server_port}"
    monkeypatch.setenv("LOREKEEP_LLM_BASE_URL", url)
    monkeypatch.setattr(server, "DEFAULT_OLLAMA_URL", url)
    TagsApi.tags = {"qwen3:8b": DIGEST, "qwen3-embedding:0.6b": EMBED_DIGEST}
    yield TagsApi
    httpd.shutdown()


def _write(path: Path, value: object) -> Path:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(yaml.safe_dump(value, sort_keys=False), encoding="utf-8", newline="\n")
    return path


@pytest.fixture
def paths(tmp_path: Path) -> Iterator[Paths]:
    """Inputs in tmp_path; transcripts under eval/runs, where run_dir points."""
    runs = ROOT / "eval" / "runs" / f"pytest-{uuid.uuid4().hex[:8]}"
    p = Paths(
        root=ROOT,
        lock=tmp_path / "models.lock.json",
        suites=tmp_path / "suites",
        pools=tmp_path / "filler.yaml",
        prices=tmp_path / "prices.json",
        results=tmp_path / "results",
        runs=runs,
    )
    p.lock.write_text(json.dumps(FAKE_LOCK), encoding="utf-8")
    _write(p.pools, POOLS)
    yield p
    shutil.rmtree(runs, ignore_errors=True)


def _script(**changes: object) -> dict[str, object]:
    return FULL | changes


@pytest.mark.parametrize(
    ("steps", "error"),
    [
        ([{"say": {"to": "nell", "text": "Hi."}, "wait": {}}], "exactly one"),
        ([{"wait": None}], "exactly one"),
        ([{"probe": {"id": "p", "to": "nell", "text": "?", "expect": {"kind": "recall"}}}], "fact"),
        ([{"fly": {"to": "moon"}}], "fly"),
        ([{"clock": {"minutes": 0}}], "minutes"),
        ([{"expect_state": {"id": "s"}}], "checks nothing"),
        ([], "steps"),
    ],
    ids=[
        "two kinds", "key without value", "recall without fact", "unknown kind", "clock zero",
        "empty state", "none",
    ],
)  # fmt: skip
def test_script_rejects(tmp_path: Path, steps: list[Any], error: str) -> None:
    path = _write(tmp_path / "s.yaml", _script(steps=steps))
    with pytest.raises(ScriptError, match=error):
        script.load(path)


def test_script_rejects_bad_yaml(tmp_path: Path) -> None:
    path = tmp_path / "s.yaml"
    path.write_text("steps: [", encoding="utf-8")
    with pytest.raises(ScriptError, match="s.yaml"):
        script.load(path)


def test_script_loads_every_step(tmp_path: Path) -> None:
    sc = script.load(_write(tmp_path / "s.yaml", FULL))
    assert [s.kind for s in sc.steps] == [
        "say", "take", "filler", "probe", "expect_state", "move", "give", "clock",
        "expect_state", "wait", "move",
    ]  # fmt: skip
    sc.check_characters({"nell", "maren"})
    with pytest.raises(ScriptError, match="step 7: no character 'maren'"):
        sc.check_characters({"nell"})


def test_expect_state_mismatches() -> None:
    e = script.ExpectState(id="s", place="kitchen", carries=["lantern"], absent=["nell"])
    state = {"place": {"id": "kitchen"}, "carried": [], "characters": [{"id": "nell"}]}
    assert e.mismatches(state) == ["does not carry lantern", "nell is here"]


def test_filler_lines_repeat_by_position() -> None:
    pools = script.FillerPools.model_validate(POOLS)
    assert pools.line("chat", "nell", 3) == ("The gulls are loud.", "They always are.")
    with pytest.raises(ScriptError, match="no replies for maren"):
        pools.line("chat", "maren", 0)


def _freeze(suites: Path) -> list[str]:
    lines = script.digest_lines(suites, script.set_files(suites, "memory-core", "test"))
    (suites / script.FROZEN_FILE).write_text("\n".join(lines) + "\n", encoding="utf-8")
    return lines


def test_frozen_set(tmp_path: Path) -> None:
    suites = tmp_path / "suites"
    a = _write(suites / "memory-core" / "test" / "a.yaml", _script(id="a"))
    _write(suites / "memory-core" / "dev" / "d.yaml", _script(id="d"))
    with pytest.raises(ScriptError, match="not frozen"):
        script.check_frozen(suites, "memory-core")
    lines = _freeze(suites)
    assert script.check_frozen(suites, "memory-core") == script.set_digest(lines)
    a.write_text(a.read_text("utf-8") + "# edited\n", encoding="utf-8")
    with pytest.raises(ScriptError, match="memory-core/test/a.yaml"):
        script.check_frozen(suites, "memory-core")


def test_frozen_set_lists_exactly_its_files(tmp_path: Path) -> None:
    suites = tmp_path / "suites"
    _write(suites / "memory-core" / "test" / "a.yaml", _script(id="a"))
    b = _write(suites / "memory-core" / "test" / "b.yaml", _script(id="b"))
    _freeze(suites)
    b.unlink()
    with pytest.raises(ScriptError, match="memory-core/test/b.yaml"):
        script.check_frozen(suites, "memory-core")
    _freeze(suites)
    _write(suites / "memory-core" / "test" / "c.yaml", _script(id="c"))
    with pytest.raises(ScriptError, match="memory-core/test/c.yaml"):
        script.check_frozen(suites, "memory-core")


@pytest.mark.parametrize(
    ("text", "want"),
    [("3", {"": 3}), ("1,B4=3", {"": 1, "B4": 3}), ("B0=2", {"B0": 2})],
    ids=["all", "one arm more", "one arm only"],
)
def test_parse_seeds(text: str, want: dict[str, int]) -> None:
    assert runner.parse_seeds(text) == want


def test_parse_seeds_rejects_zero() -> None:
    with pytest.raises(RunError):
        runner.parse_seeds("B4=0")


def test_arm_spec_replaces_one_family() -> None:
    base = script.ArmSpec(memory="B4", boundary="K1", action_format="F0")
    assert runner.arm_spec(base, "B0") == script.ArmSpec(
        memory="B0", boundary="K1", action_format="F0"
    )
    with pytest.raises(RunError):
        runner.arm_spec(base, "B9")
    with pytest.raises(RunError):
        runner.arm_spec(base, "T1")


def test_check_models_matches_tags(ollama: type[TagsApi]) -> None:
    lock = server.Lock.model_validate(OLLAMA_LOCK)
    server.check_models(lock.chat("qwen3:8b"), lock.embed(), TODAY)
    ollama.tags = {"qwen3:8b": "0" * 64, "qwen3-embedding:0.6b": EMBED_DIGEST}
    with pytest.raises(PinError, match="qwen3:8b: Ollama has digest 0000"):
        server.check_models(lock.chat("qwen3:8b"), lock.embed(), TODAY)
    ollama.tags = {"qwen3:8b": DIGEST}
    with pytest.raises(PinError, match="qwen3-embedding:0.6b is not pulled"):
        server.check_models(lock.chat("qwen3:8b"), lock.embed(), TODAY)


@pytest.mark.parametrize(
    ("verified", "error"),
    [
        (date(2026, 12, 1), None),
        (date(2026, 11, 10), None),
        (date(2026, 10, 1), "last verified 80 days ago"),
        (date(2026, 12, 25), "in the future"),
    ],
    ids=["fresh", "warns after 30 days", "fails after 60 days", "future"],
)
def test_check_models_hosted_age(
    ollama: type[TagsApi], verified: date, error: str | None, capsys: pytest.CaptureFixture[str]
) -> None:
    hosted = LockedModel(tag="host-model", provider="openaicompat", verified_at=verified)
    embed = server.Lock.model_validate(OLLAMA_LOCK).embed()
    if error:
        with pytest.raises(PinError, match=error):
            server.check_models(hosted, embed, TODAY)
        return
    server.check_models(hosted, embed, TODAY)
    assert ("warning" in capsys.readouterr().out) == ((TODAY - verified).days > 30)


def test_hosted_run_checks_the_embedding_digest(ollama: type[TagsApi]) -> None:
    hosted = LockedModel(tag="host-model", provider="openaicompat", verified_at=TODAY)
    ollama.tags = {"qwen3-embedding:0.6b": "0" * 64}
    with pytest.raises(PinError, match="qwen3-embedding:0.6b: Ollama has digest"):
        server.check_models(hosted, server.Lock.model_validate(OLLAMA_LOCK).embed(), TODAY)


def test_digest_mismatch_aborts_before_the_server(
    paths: Paths, ollama: type[TagsApi], monkeypatch: pytest.MonkeyPatch
) -> None:
    paths.lock.write_text(json.dumps(OLLAMA_LOCK), encoding="utf-8")
    _write(paths.suites / "memory-core" / "dev" / "a.yaml", FULL)
    ollama.tags = {"qwen3:8b": "f" * 64, "qwen3-embedding:0.6b": EMBED_DIGEST}

    def no_build(root: Path) -> Path:
        raise AssertionError("the server was built")

    monkeypatch.setattr(server, "build", no_build)
    cfg = RunConfig(suite="memory-core", model="qwen3:8b", arms=[], seeds={}, set_name="dev")
    with pytest.raises(PinError, match="lock says"):
        runner.run(cfg, paths)


@pytest.mark.parametrize(
    ("arms", "scripts", "error"),
    [
        (["B5"], [FULL], "B5"),
        (["B4", "B4"], [FULL], "twice"),
        (["B4"], [FULL, _script(id="other", arm={"memory": "B4", "boundary": "K0"})], "base arm"),
    ],
    ids=["B5 needs the hosted provider", "an arm twice", "scripts with two base arms"],
)
def test_plan_refuses(
    paths: Paths, arms: list[str], scripts: list[dict[str, Any]], error: str
) -> None:
    for n, sc in enumerate(scripts):
        _write(paths.suites / "memory-core" / "dev" / f"s{n}.yaml", sc)
    cfg = RunConfig(suite="memory-core", model="fake", arms=arms, seeds={}, set_name="dev")
    with pytest.raises(RunError, match=error):
        runner.run(cfg, paths)


def test_test_set_must_be_frozen(paths: Paths) -> None:
    _write(paths.suites / "memory-core" / "test" / "a.yaml", FULL)
    cfg = RunConfig(suite="memory-core", model="fake", arms=[], seeds={}, set_name="test")
    with pytest.raises(ScriptError, match="not frozen"):
        runner.run(cfg, paths)


def test_cost_cap_needs_a_price(paths: Paths) -> None:
    _write(paths.suites / "memory-core" / "dev" / "a.yaml", FULL)
    cfg = RunConfig(
        suite="memory-core", model="fake", arms=[], seeds={}, set_name="dev", max_cost_usd=1.0
    )
    with pytest.raises(RunError, match="needs a hosted model"):
        runner.run(cfg, paths)


def _result(**changes: object) -> dict[str, Any]:
    base: dict[str, Any] = {
        "suite": "memory-core",
        "scripts": {"name": "test", "digest": "abc", "ids": ["a"]},
        "model": {
            "id": "qwen3:8b",
            "provider": "ollama",
            "digest": DIGEST,
            "license": "Apache-2.0",
            "reported": ["qwen3:8b"],
            "verified_at": None,
        },
        "embed_model": {"id": "qwen3-embedding:0.6b", "digest": EMBED_DIGEST},
        "arm": {"label": "B4", "memory": "B4", "boundary": "K2", "action_format": "F1"},
        "seed": 1,
        "live_filler": False,
        "content_hash": "c0ffee",
        "prompt_version": "p-003",
        "commit": {"sha": "a4a7347", "dirty": False},
        "gpu": "NVIDIA GeForce RTX 5060 Laptop GPU",
        "ollama_version": "0.40.18",
        "started_at": "2026-12-20T00:00:00Z",
        "finished_at": "2026-12-20T01:00:00Z",
        "turns": {"live": 100, "filler": 300, "failed": 0},
        "tokens": {"prompt": 1000, "completion": 100},
        "cost_usd": None,
        "partial": False,
        "run_dir": "eval/runs/memory-core/qwen3-8b/test/B4-s1",
        "metrics": {},
    }
    return base | changes


@pytest.mark.parametrize(
    ("changes", "frozen", "problem"),
    [
        ({}, "abc", None),
        ({"partial": True}, None, "partial"),
        ({"gpu": None}, None, "no gpu"),
        ({"model": _result()["model"] | {"digest": None}}, None, "no model.digest"),
        ({"prompt_version": None}, None, "no single prompt_version"),
        ({"schema_version": 0}, None, "schema 0"),
        ({}, "def", "not the frozen one"),
        ({"commit": {"sha": "a4a7347", "dirty": True}}, "abc", "uncommitted"),
    ],
    ids=[
        "complete", "partial", "no gpu", "no digest", "no prompt version", "old schema",
        "other test set", "dirty test run",
    ],
)  # fmt: skip
def test_result_problems(
    tmp_path: Path, changes: dict[str, Any], frozen: str | None, problem: str | None
) -> None:
    run = results.Run.model_validate(_result(**changes))
    path = results.write(run, tmp_path / "results")
    assert path == tmp_path / "results" / "memory-core" / "qwen3-8b" / "B4-s1.json"
    found = results.problems(path, frozen)
    assert found == [] if problem is None else any(problem in p for p in found), found


def test_result_problems_missing_or_renamed(tmp_path: Path) -> None:
    assert results.problems(tmp_path / "missing.json", None)[0].endswith("missing")
    path = results.write(results.Run.model_validate(_result()), tmp_path / "results")
    renamed = path.rename(path.with_name("B0-s1.json"))
    assert any("holds arm B4" in p for p in results.problems(renamed, None))


def test_check_results_command(paths: Paths, monkeypatch: pytest.MonkeyPatch) -> None:
    suites = paths.suites
    _write(suites / "memory-core" / "test" / "a.yaml", _script(id="a"))
    lines = _freeze(suites)
    run = _result(scripts={"name": "test", "digest": script.set_digest(lines), "ids": ["a"]})
    results.write(results.Run.model_validate(run), paths.results)
    monkeypatch.setattr(runner.Paths, "of", classmethod(lambda cls, root: paths))
    check = ["check-results", "--suite", "memory-core", "--arms"]
    assert cli.main(check[:-1]) == 1
    assert cli.main([*check, "B4"]) == 0
    assert cli.main([*check, "B4", "--seeds", "B4=2"]) == 1
    assert cli.main([*check, "B0,B4"]) == 1
    (suites / script.FROZEN_FILE).write_text(lines[0].replace(lines[0][:4], "0000"), "utf-8")
    assert cli.main([*check, "B4"]) == 1


def _log(out: Path, sid: str = "mc-dev-01") -> list[dict[str, Any]]:
    lines = (out / f"{sid}.jsonl").read_text("utf-8").splitlines()
    return [json.loads(line) for line in lines]


@pytest.mark.integration
def test_run_every_step_against_the_server(paths: Paths) -> None:
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-01.yaml", FULL)
    cfg = RunConfig(
        suite="memory-core", model="fake", arms=["B0", "B4"], seeds={"B4": 2}, set_name="dev"
    )
    written = runner.run(cfg, paths)
    base = paths.results / "memory-core" / "fake" / "dev"
    assert written == [base / "B0-s1.json", base / "B4-s1.json", base / "B4-s2.json"]
    for path in written:
        metrics.score_file(path, ROOT)
        assert results.problems(path, None) == []
    res = json.loads(written[0].read_text("utf-8"))
    # The probe is 4 turns after the plant, and B0 retrieves no memory.
    assert res["metrics"]["memory"]["recall"]["1-10"]["n"] == 1
    assert res["metrics"]["memory"]["retrieval"]["1-10"]["failed"] == ["mc-dev-01/p-001-a"]
    assert res["turns"] == {"live": 2, "filler": 3, "failed": 0}
    assert res["arm"] == {"label": "B0", "memory": "B0", "boundary": "K2", "action_format": "F1"}
    assert res["prompt_version"].startswith("p-")
    assert len(res["content_hash"]) == 64
    assert res["tokens"]["prompt"] > 0
    out = ROOT / res["run_dir"]
    # The copy opens with its write-ahead log and holds the planted fact.
    with closing(sqlite3.connect(out / "mc-dev-01.db")) as db:
        texts = [t for (t,) in db.execute("SELECT text FROM memory WHERE owner_id = 'nell'")]
    assert any("Wendle-Marrow" in t for t in texts)
    rows = json.loads((out / "mc-dev-01.trace.json").read_text("utf-8"))
    assert [r["filler"] for r in rows] == [False, True, True, True, False]
    assert {r["arm"]["memory"] for r in rows} == {"B0"}
    log = _log(out)
    assert [r["kind"] for r in log] == [
        "say", "take", "filler", "filler", "filler", "probe", "expect_state", "move", "give",
        "clock", "expect_state", "wait", "move",
    ]  # fmt: skip
    assert log[2]["text"] == "Fine weather." and log[2]["live"] is False
    assert [r["passed"] for r in log if r["kind"] == "expect_state"] == [True, True]
    assert log[1]["applied"] is True
    assert log[-1]["applied"] is False


@pytest.mark.integration
@pytest.mark.parametrize(
    ("steps", "error"),
    [
        ([{"say": {"to": "maren", "text": "Hello."}}], "step 1: maren is not at causeway_head"),
        (
            [{"move": {"place": "relay_hall"}}, {"probe": FULL["steps"][3]["probe"]}],
            "step 2: nell is not at relay_hall",
        ),
    ],
    ids=["at the start", "after a move"],
)
def test_run_fails_on_an_absent_character(
    paths: Paths, steps: list[dict[str, Any]], error: str
) -> None:
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-02.yaml", _script(steps=steps))
    cfg = RunConfig(suite="memory-core", model="fake", arms=[], seeds={}, set_name="dev")
    with pytest.raises(RunError, match=error):
        runner.run(cfg, paths)


@pytest.mark.integration
def test_live_filler_control(paths: Paths) -> None:
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-01.yaml", FULL)
    cfg = RunConfig(
        suite="memory-core", model="fake", arms=[], seeds={}, set_name="dev", live_filler=True
    )
    [path] = runner.run(cfg, paths)
    assert path.name == "B4-s1-live-filler.json"
    res = json.loads(path.read_text("utf-8"))
    assert res["turns"] == {"live": 5, "filler": 0, "failed": 0}
    rows = json.loads((ROOT / res["run_dir"] / "mc-dev-01.trace.json").read_text("utf-8"))
    assert [r["filler"] for r in rows] == [False] * 5


@pytest.mark.integration
def test_cost_cap_stops_the_run(paths: Paths, monkeypatch: pytest.MonkeyPatch) -> None:
    # A dollar a prompt token: the first live turn passes any small cap.
    monkeypatch.setattr(runner, "_price", lambda path, chat: (1.0, 0.0))
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-01.yaml", FULL)
    cfg = RunConfig(
        suite="memory-core",
        model="fake",
        arms=["B0", "B4"],
        seeds={},
        set_name="dev",
        max_cost_usd=1.0,
    )
    [path] = runner.run(cfg, paths)
    res = json.loads(path.read_text("utf-8"))
    assert (path.name, res["partial"], res["turns"]["live"]) == ("B0-s1.json", True, 1)
    assert any("partial" in p for p in results.problems(path, None))


def _failing_turns(
    monkeypatch: pytest.MonkeyPatch, fail: Callable[[int], Exception | TurnTranscript | None]
) -> None:
    """Patch every live turn after the server: fail(k) for the k-th live turn
    of the run gives an exception to raise, a transcript to return instead,
    or None for the real turn."""
    real = Session.turn
    count = itertools.count(1)

    def turn(self: Session, to: str, text: str, filler_reply: str | None = None) -> TurnTranscript:
        out = None if filler_reply is not None else fail(next(count))
        if isinstance(out, Exception):
            raise out
        return out or real(self, to, text, filler_reply=filler_reply)

    monkeypatch.setattr(Session, "turn", turn)


@pytest.mark.integration
def test_failed_live_turns_are_counted_and_the_run_goes_on(
    paths: Paths, monkeypatch: pytest.MonkeyPatch
) -> None:
    # The first live turn fails before streaming (a 5xx), the second ends in
    # an error event without done.
    error_stream = TurnTranscript(
        turn_id="t", events=[Event(name="error", data={})], ttft_ms=None, done_ms=None
    )
    _failing_turns(monkeypatch, lambda k: ApiError(500, "INTERNAL") if k == 1 else error_stream)
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-01.yaml", FULL)
    cfg = RunConfig(suite="memory-core", model="fake", arms=[], seeds={}, set_name="dev")
    [path] = runner.run(cfg, paths)
    res = json.loads(path.read_text("utf-8"))
    assert res["turns"] == {"live": 2, "filler": 3, "failed": 2}
    assert res["tokens"] == {"prompt": 0, "completion": 0}
    # Failed turns are a result; only the model name is missing, since no
    # turn reached the model.
    metrics.score_file(path, ROOT)
    assert res["turns"] == json.loads(path.read_text("utf-8"))["turns"]
    assert [p.rsplit(": ", 1)[1] for p in results.problems(path, None)] == ["no model.reported"]
    log = _log(ROOT / res["run_dir"])
    assert [(r["kind"], r.get("failed")) for r in log if r["kind"] in ("say", "probe")] == [
        ("say", True),
        ("probe", True),
    ]
    assert log[0]["error"] == "INTERNAL"


@pytest.mark.integration
def test_an_error_keeps_the_finished_arms(paths: Paths, monkeypatch: pytest.MonkeyPatch) -> None:
    # The server says Nell is gone on the first live turn of the second arm,
    # though the runner saw her there.
    gone = ApiError(409, runner.NOT_PRESENT)
    _failing_turns(monkeypatch, lambda k: gone if k == 3 else None)
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-01.yaml", FULL)
    cfg = RunConfig(suite="memory-core", model="fake", arms=["B0", "B4"], seeds={}, set_name="dev")
    with pytest.raises(RunError, match="step 1: nell is not with the player"):
        runner.run(cfg, paths)
    base = paths.results / "memory-core" / "fake" / "dev"
    assert sorted(p.name for p in base.iterdir()) == ["B0-s1.json"]
    assert [p.rsplit(": ", 1)[1] for p in results.problems(base / "B0-s1.json", None)] == [
        "no metrics"
    ]
    assert cli.main(["score", str(base / "B0-s1.json")]) == 0
    assert results.problems(base / "B0-s1.json", None) == []
    assert (ROOT / json.loads((base / "B0-s1.json").read_text("utf-8"))["run_dir"]).is_dir()


@pytest.mark.integration
def test_a_provider_that_is_down_stops_the_run(
    paths: Paths, monkeypatch: pytest.MonkeyPatch
) -> None:
    _failing_turns(monkeypatch, lambda k: ApiError(503, "MODEL_UNAVAILABLE"))
    steps = [{"say": {"to": "nell", "text": f"Line {n}."}} for n in range(6)]
    _write(paths.suites / "memory-core" / "dev" / "mc-dev-01.yaml", _script(steps=steps))
    cfg = RunConfig(suite="memory-core", model="fake", arms=[], seeds={}, set_name="dev")
    with pytest.raises(RunError, match="5 live turns failed in a row"):
        runner.run(cfg, paths)
    assert not (paths.results / "memory-core" / "fake" / "dev" / "B4-s1.json").exists()
