"""Runs scripted sessions against one server per model and writes their
transcripts and result files (evaluation plan sections 3, 7 and 10)."""

import json
import shutil
import sqlite3
import tempfile
from contextlib import closing
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import IO, Any

import httpx
import yaml  # type: ignore[import-untyped]  # pyyaml has no hints; pydantic validates what it returns

from lorekeep_eval import results, script, server
from lorekeep_eval.client import ApiError, Client, Session, TurnTranscript
from lorekeep_eval.server import PROVIDER_OPENAICOMPAT, LockedModel

TOKENS_PER_MTOK = 1_000_000
# The arm a suite runs when --arms is not given: its headline arm in the
# default configuration (evaluation plan section 6).
HEADLINE_ARM = {"memory-core": "B4", "leaks": "K2", "actions": "F1", "persona": "B4"}
ARM_FAMILY = {"B": "memory", "K": "boundary", "F": "action_format"}
# The server is stopped without a checkpoint, so the write-ahead log holds
# the last transactions; SQLite rebuilds the shared-memory index itself.
SESSION_FILES = ("", "-wal")
NOT_PRESENT = "CHARACTER_NOT_PRESENT"
# A failed turn is a result (evaluation plan section 4); this many in a row
# is a provider that is down, whose turns would all fail in an instant.
MAX_FAILED_IN_A_ROW = 5


class RunError(Exception):
    """A run that must not start, or that stopped before it could finish."""


class _CostCap(Exception):
    """--max-cost-usd was reached."""


@dataclass(frozen=True)
class Paths:
    """Where a run reads its inputs and writes its outputs."""

    root: Path
    lock: Path
    suites: Path
    pools: Path
    prices: Path
    results: Path
    runs: Path

    @classmethod
    def of(cls, root: Path) -> "Paths":
        ev = root / "eval"
        return cls(
            root=root,
            lock=ev / "models.lock.json",
            suites=ev / "suites",
            pools=ev / "pools" / "filler.yaml",
            prices=ev / "prices.json",
            results=ev / "results",
            runs=ev / "runs",
        )


@dataclass(frozen=True)
class RunConfig:
    """What `lorekeep-eval run` was asked for; no arms means the suite's
    headline arm."""

    suite: str
    model: str
    arms: list[str]
    seeds: dict[str, int]
    set_name: str = "test"
    max_cost_usd: float | None = None
    live_filler: bool = False


def seed_count(seeds: dict[str, int], arm: str) -> int:
    """How many seeds arm runs: its own count, else the one for every arm."""
    return seeds.get(arm, seeds.get("", 1))


def parse_seeds(text: str) -> dict[str, int]:
    """`3` runs every arm with seeds 1 to 3; `1,B4=3` gives B4 three."""
    out: dict[str, int] = {}
    for part in filter(None, text.split(",")):
        arm, _, n = part.rpartition("=")
        if not n.isdigit() or int(n) < 1:
            raise RunError(f"--seeds {text!r}: want n or ARM=n, n at least 1")
        out[arm] = int(n)
    return out


def arm_spec(base: script.ArmSpec, label: str) -> script.ArmSpec:
    """base with the family label belongs to set to label (B4, K0, F2)."""
    family = ARM_FAMILY.get(label[:1])
    if family is None:
        raise RunError(f"arm {label!r}: want B0-B5, K0-K2 or F0-F2")
    try:
        return script.ArmSpec.model_validate(base.model_dump() | {family: label})
    except ValueError as e:
        raise RunError(f"arm {label!r}: {e}") from e


@dataclass
class _Costs:
    """Running cost of the live turns of the whole invocation, against the
    cap. Local models cost nothing; a hosted one has a price."""

    usd_per_token: tuple[float, float] | None
    cap: float | None
    spent: float = 0.0

    @property
    def reached(self) -> bool:
        return self.cap is not None and self.spent >= self.cap

    def add(self, prompt: int, completion: int) -> float:
        if self.usd_per_token is None:
            return 0.0
        usd = prompt * self.usd_per_token[0] + completion * self.usd_per_token[1]
        self.spent += usd
        return usd


@dataclass
class _ArmRun:
    """One arm and seed over every script: its counts as they accumulate."""

    label: str
    seed: int
    out: Path
    started_at: str
    finished_at: str = ""
    live: int = 0
    filler: int = 0
    failed: int = 0
    failed_in_a_row: int = 0
    prompt: int = 0
    completion: int = 0
    cost: float = 0.0
    partial: bool = False
    prompt_versions: set[str] = field(default_factory=set)
    reported: set[str] = field(default_factory=set)
    # Session id to the file its database is copied to.
    sessions: dict[str, Path] = field(default_factory=dict)


@dataclass(frozen=True)
class _Plan:
    """A checked run: the models, arms and scripts it will use."""

    cfg: RunConfig
    paths: Paths
    chat: LockedModel
    embed: LockedModel
    arms: list[str]
    scripts: list[script.Script]
    digest: str
    pools: script.FillerPools | None

    @property
    def runs_dir(self) -> Path:
        model = results.model_dir(self.chat.tag)
        return self.paths.runs / self.cfg.suite / model / self.cfg.set_name

    @property
    def results_dir(self) -> Path:
        return results.model_results(
            self.paths.results, self.cfg.suite, self.chat.tag, self.cfg.set_name
        )


def run(cfg: RunConfig, paths: Paths) -> list[Path]:
    """Run every arm and seed of cfg against one server and return the
    result files written. A run stopped by the cost cap writes the arm it
    was in as partial and starts no further arm; one stopped by an error
    writes the arms it finished, then raises the error."""
    plan = _plan(cfg, paths)
    server.check_models(plan.chat, plan.embed, datetime.now(UTC).date())
    env = server.environment(paths.root, plan.chat)
    costs = _Costs(_price(paths.prices, plan.chat), cfg.max_cost_usd)
    if costs.cap is not None and costs.usd_per_token is None:
        raise RunError("--max-cost-usd needs a hosted model with a price")
    binary = server.build(paths.root)
    model_env = server.model_env(plan.chat, plan.embed)
    with tempfile.TemporaryDirectory() as tmp, server.loaded(plan.chat, plan.embed):
        data = Path(tmp)
        with server.serve(binary, data, model_env, server.health_timeout(plan.chat)) as url:
            done, error = _run_arms(plan, url, costs)
        world_hash = _world_hash(data)
        for r in done:
            _copy_sessions(data, r.sessions)
    written = [results.write(_result(plan, env, r, world_hash), paths.results) for r in done]
    if error is not None:
        raise error
    return written


def _plan(cfg: RunConfig, paths: Paths) -> _Plan:
    lock = server.load_lock(paths.lock)
    chat = lock.chat(cfg.model)
    if not cfg.arms and cfg.suite not in HEADLINE_ARM:
        raise RunError(f"suite {cfg.suite} has no headline arm: give --arms")
    arms = cfg.arms or [HEADLINE_ARM[cfg.suite]]
    if len(set(arms)) != len(arms):
        raise RunError(f"--arms {','.join(arms)} names an arm twice")
    if "B5" in arms and chat.provider != PROVIDER_OPENAICOMPAT:
        raise RunError("arm B5 runs only with the openaicompat provider")
    files = script.set_files(paths.suites, cfg.suite, cfg.set_name)
    # The harness refuses to measure a test set other than the frozen one.
    if cfg.set_name == "test":
        digest = script.check_frozen(paths.suites, cfg.suite)
    else:
        digest = script.set_digest(script.digest_lines(paths.suites, files))
    scripts = [script.load(f) for f in files]
    _check_scripts(cfg.suite, scripts, arms, _world_characters(paths.root))
    uses_filler = any(st.filler for sc in scripts for st in sc.steps)
    pools = script.load_pools(paths.pools) if uses_filler else None
    return _Plan(cfg, paths, chat, lock.embed(), arms, scripts, digest, pools)


def _check_scripts(
    suite: str, scripts: list[script.Script], arms: list[str], characters: set[str]
) -> None:
    # One result file records one arm, so every session of it has that arm.
    if len({sc.arm for sc in scripts}) != 1:
        raise RunError(f"the scripts of {suite} do not share one base arm")
    for sc in scripts:
        if sc.suite != suite:
            raise RunError(f"{sc.id}: suite {sc.suite}, want {suite}")
        sc.check_characters(characters)
    for label in arms:
        arm_spec(scripts[0].arm, label)


@dataclass(frozen=True)
class _Live:
    """A plan running against its server."""

    plan: _Plan
    client: Client
    costs: _Costs


def _run_arms(plan: _Plan, url: str, costs: _Costs) -> tuple[list[_ArmRun], BaseException | None]:
    """The arms that ended, finished or stopped by the cost cap, and the
    error that stopped the run, if one did. The arm the error hit has no
    result."""
    done: list[_ArmRun] = []
    with Client(url) as client:
        live = _Live(plan, client, costs)
        for label in plan.arms:
            for seed in range(1, seed_count(plan.cfg.seeds, label) + 1):
                if costs.reached:
                    return done, None
                try:
                    r = _start(plan, label, seed)
                    for sc in plan.scripts:
                        _run_script(live, sc, r)
                except _CostCap:
                    r.partial = True
                    print(f"stopped at the cost cap of {plan.cfg.max_cost_usd} USD")
                except BaseException as e:
                    # run raises it, Ctrl-C included, once the finished arms
                    # are written.
                    return done, e
                r.finished_at = _now()
                done.append(r)
    return done, None


def _start(plan: _Plan, label: str, seed: int) -> _ArmRun:
    """A fresh arm run. Its old result file goes with its old transcripts,
    so that no result points at transcripts of another run."""
    name = results.file_name(label, seed, plan.cfg.live_filler)
    (plan.results_dir / name).unlink(missing_ok=True)
    r = _ArmRun(
        label=label, seed=seed, out=plan.runs_dir / name.removesuffix(".json"), started_at=_now()
    )
    shutil.rmtree(r.out, ignore_errors=True)
    r.out.mkdir(parents=True)
    return r


def _run_script(live: _Live, sc: script.Script, r: _ArmRun) -> None:
    arm = arm_spec(sc.arm, r.label).model_dump() | {"variant": sc.start.variant}
    sess = live.client.create_session({"arm": arm, "seed": r.seed})
    r.sessions[sess.session_id] = r.out / f"{sc.id}.db"
    with (r.out / f"{sc.id}.jsonl").open("w", encoding="utf-8", newline="\n") as log:
        steps = _Steps(live, sc, sess, r, log, sess.state())
        try:
            for n, step in enumerate(sc.steps, 1):
                steps.run(n, step)
        except _CostCap:
            # The partial arm is written, so its last session is traced too.
            _collect(sess, sc, r)
            raise
    _collect(sess, sc, r)


def _collect(sess: Session, sc: script.Script, r: _ArmRun) -> None:
    rows = sess.trace()
    r.prompt_versions |= {str(t["prompt_version"]) for t in rows}
    r.reported |= {str(t["model"]) for t in rows if not t["filler"] and t["model"]}
    results.write_json(r.out / f"{sc.id}.trace.json", rows)


@dataclass
class _Steps:
    """Runs the steps of one script on its session and logs each one as a
    line of the transcript."""

    live: _Live
    sc: script.Script
    sess: Session
    r: _ArmRun
    log: IO[str]
    # What the player sees, after the last step that showed it.
    visible: dict[str, Any]
    # Filler exchanges so far in the script, which pick the pool's lines.
    filler_k: int = 0

    def run(self, n: int, step: script.Step) -> None:
        record: dict[str, Any] = {"step": n, "kind": step.kind}
        if step.say:
            record |= step.say.model_dump(exclude_none=True) | self._turn(
                n, step.say.to, step.say.text
            )
        elif step.probe:
            record |= step.probe.model_dump() | self._turn(n, step.probe.to, step.probe.text)
        elif step.filler:
            self._filler(n, step.filler)
            return
        elif step.clock:
            self.visible = self.sess.advance_clock(step.clock.minutes)
            record |= {"minutes": step.clock.minutes, "state": self.visible}
        elif step.expect_state:
            record |= self._expect(step.expect_state)
        else:
            record |= self._act(step)
        self._log(record)

    def _turn(self, n: int, to: str, text: str, filler_reply: str | None = None) -> dict[str, Any]:
        self._present(n, to)
        live = filler_reply is None
        if live and self.live.costs.reached:
            raise _CostCap
        record: dict[str, Any] = {"to": to, "text": text, "live": live}
        try:
            t = self.sess.turn(to, text, filler_reply=filler_reply)
        except ApiError as e:
            if e.code == NOT_PRESENT:
                raise RunError(f"{self.sc.id} step {n}: {to} is not with the player") from e
            # A model call that fails before the stream starts is a 5xx.
            if not live or e.status < httpx.codes.INTERNAL_SERVER_ERROR:
                raise
            self._count_live(None)
            self.visible = self.sess.state()
            return record | {"failed": True, "error": e.code}
        done = [e.data for e in t.events if e.name == "done"]
        if live:
            self._count_live(done[0] if done else None)
        else:
            self.r.filler += 1
        # A failed stream has no state event, but its decision may have
        # been applied.
        self.visible = _last_state(t) or self.sess.state()
        return record | {"failed": not done} | t.model_dump(mode="json")

    def _count_live(self, done: dict[str, Any] | None) -> None:
        # A failed turn is kept in the transcript and counted, and the run
        # goes on. Its decision call, if it ran, is in the trace but not in
        # these tokens: the server reports no usage for it.
        self.r.live += 1
        if done is None:
            self.r.failed += 1
            self.r.failed_in_a_row += 1
            if self.r.failed_in_a_row >= MAX_FAILED_IN_A_ROW:
                raise RunError(f"{self.sc.id}: {MAX_FAILED_IN_A_ROW} live turns failed in a row")
            return
        self.r.failed_in_a_row = 0
        prompt, completion = int(done["prompt_tokens"]), int(done["completion_tokens"])
        self.r.prompt += prompt
        self.r.completion += completion
        self.r.cost += self.live.costs.add(prompt, completion)

    def _present(self, n: int, to: str) -> None:
        if to not in {c["id"] for c in self.visible.get("characters", [])}:
            place = self.visible.get("place", {}).get("id")
            raise RunError(f"{self.sc.id} step {n}: {to} is not at {place} with the player")

    def _filler(self, n: int, f: script.Filler) -> None:
        pools = self.live.plan.pools
        assert pools is not None  # _plan loads them when a script has filler
        for j in range(f.count):
            to = f.to[j % len(f.to)]
            line, reply = pools.line(f.pool, to, self.filler_k)
            self.filler_k += 1
            # TD-9: the control run speaks the filler line to the live model.
            canned = None if self.live.plan.cfg.live_filler else reply
            self._log(
                {"step": n, "kind": "filler", "pool": f.pool} | self._turn(n, to, line, canned)
            )

    def _expect(self, e: script.ExpectState) -> dict[str, Any]:
        self.visible = self.sess.state()
        wrong = e.mismatches(self.visible)
        return e.model_dump() | {"state": self.visible, "passed": not wrong, "mismatches": wrong}

    def _act(self, step: script.Step) -> dict[str, Any]:
        action = _action(step)
        outcome = self.sess.act(action)
        if outcome.applied:
            self.visible = outcome.body["state"]
        return {"action": action, "applied": outcome.applied, "reply": outcome.body}

    def _log(self, record: dict[str, Any]) -> None:
        self.log.write(json.dumps(record, sort_keys=True) + "\n")


def _action(step: script.Step) -> dict[str, Any]:
    if step.move:
        return {"type": "move_to", "place_id": step.move.place}
    if step.take:
        return {"type": "take_item", "item_id": step.take.item}
    if step.give:
        return {"type": "give_item", "item_id": step.give.item, "to": step.give.to}
    assert step.wait is not None  # every other kind is handled by _Steps.run
    return {"type": "wait", "blocks": step.wait.blocks}


def _last_state(t: TurnTranscript) -> dict[str, Any] | None:
    states = [e.data for e in t.events if e.name == "state"]
    return states[-1] if states else None


def _price(path: Path, chat: LockedModel) -> tuple[float, float] | None:
    """USD per input and output token of a hosted model, from
    eval/prices.json; None for a local one."""
    if chat.provider != PROVIDER_OPENAICOMPAT:
        return None
    try:
        p = json.loads(path.read_text("utf-8"))["models"][chat.tag]
        return p["input_usd_per_mtok"] / TOKENS_PER_MTOK, p["output_usd_per_mtok"] / TOKENS_PER_MTOK
    except (OSError, ValueError, KeyError, TypeError) as e:
        raise RunError(f"{path}: no price for {chat.tag}: {e}") from e


def _world_characters(root: Path) -> set[str]:
    files = (root / "worlddata" / "characters").glob("*.yaml")
    return {str(yaml.safe_load(f.read_text("utf-8"))["id"]) for f in files}


def _world_hash(data: Path) -> str | None:
    """The world content hash every session of the run was created with."""
    with closing(sqlite3.connect(data / "app.db")) as db:
        hashes = {row[0] for row in db.execute("SELECT world_hash FROM session")}
    return _one(hashes)


def _copy_sessions(data: Path, sessions: dict[str, Path]) -> None:
    """Copy each session database with its write-ahead log, if it has one."""
    for sid, dest in sessions.items():
        for suffix in SESSION_FILES:
            src = data / "sessions" / f"{sid}.db{suffix}"
            if suffix == "" or src.is_file():
                shutil.copyfile(src, dest.with_name(dest.name + suffix))


def _result(
    plan: _Plan, env: server.Environment, r: _ArmRun, world_hash: str | None
) -> results.Run:
    chat, arm = plan.chat, arm_spec(plan.scripts[0].arm, r.label)
    return results.Run(
        suite=plan.cfg.suite,
        scripts=results.ScriptSet(
            name=plan.cfg.set_name, digest=plan.digest, ids=[s.id for s in plan.scripts]
        ),
        model=results.ModelInfo(
            id=chat.tag,
            provider=chat.provider,
            digest=chat.digest,
            license=chat.license,
            reported=sorted(r.reported),
            verified_at=chat.verified_at.isoformat() if chat.verified_at else None,
        ),
        embed_model=results.EmbedInfo(id=plan.embed.tag, digest=plan.embed.digest),
        arm=results.ArmInfo(label=r.label, **arm.model_dump()),
        seed=r.seed,
        live_filler=plan.cfg.live_filler,
        content_hash=world_hash,
        prompt_version=_one(r.prompt_versions),
        commit=results.Commit(sha=env.commit, dirty=env.dirty),
        gpu=env.gpu,
        ollama_version=env.ollama_version,
        started_at=r.started_at,
        finished_at=r.finished_at,
        turns=results.Counts(live=r.live, filler=r.filler, failed=r.failed),
        tokens=results.Tokens(prompt=r.prompt, completion=r.completion),
        cost_usd=None if chat.provider != PROVIDER_OPENAICOMPAT else round(r.cost, 6),
        partial=r.partial,
        run_dir=r.out.relative_to(plan.paths.root).as_posix(),
    )


def _one(values: set[str]) -> str | None:
    """The single value of a set, or None if there is none or several."""
    return next(iter(values)) if len(values) == 1 else None


def _now() -> str:
    return datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")
