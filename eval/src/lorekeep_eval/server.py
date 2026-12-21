"""Builds the lorekeep binary and runs it in eval mode for the harness,
with the models eval/models.lock.json pins and checked against them."""

import os
import socket
import subprocess
import time
from collections.abc import Iterator, Mapping
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import date
from pathlib import Path

import httpx
from pydantic import BaseModel, ConfigDict, field_validator

HEALTH_POLL_S = 0.05
STOP_TIMEOUT_S = 10.0
PROVIDER_FAKE = "fake"
PROVIDER_OLLAMA = "ollama"
PROVIDER_OPENAICOMPAT = "openaicompat"
DEFAULT_OLLAMA_URL = "http://127.0.0.1:11434"
FAKE_HEALTH_TIMEOUT_S = 15.0
# Serve embeds the whole lore before it listens when the data folder has
# no world index, and a cold embedding model loads first.
LIVE_HEALTH_TIMEOUT_S = 300.0
# FF-18: a hosted row verified longer ago than this warns, then fails.
HOSTED_WARN_DAYS = 30
HOSTED_FAIL_DAYS = 60
# Loading the 8B model from disk takes seconds; the first turn must not.
LOAD_TIMEOUT_S = 300.0


class PinError(Exception):
    """A model the run would use is not the one the lock file pins."""


class ServerError(Exception):
    """The server could not be built or found, or did not become healthy."""


class LockedModel(BaseModel):
    """One entry of eval/models.lock.json."""

    model_config = ConfigDict(extra="forbid", frozen=True)

    tag: str
    # An embedding row's provider is not read: the server embeds with
    # Ollama unless the chat provider is the fake one.
    provider: str = PROVIDER_OLLAMA
    digest: str | None = None
    license: str | None = None
    chars_per_token: float | None = None
    # A hosted row has no digest; FF-18 counts days from its last check on
    # the provider's page.
    verified_at: date | None = None

    @field_validator("provider")
    @classmethod
    def _known(cls, v: str) -> str:
        if v not in (PROVIDER_FAKE, PROVIDER_OLLAMA, PROVIDER_OPENAICOMPAT):
            raise ValueError(f"provider {v!r}: want fake, ollama or openaicompat")
        return v


class Lock(BaseModel):
    """eval/models.lock.json: the chat models and the one embedding model."""

    model_config = ConfigDict(extra="forbid", frozen=True)

    models: list[LockedModel]
    embed_models: list[LockedModel]

    def chat(self, tag: str) -> LockedModel:
        for m in self.models:
            if m.tag == tag:
                return m
        raise PinError(f"model {tag} is not in the lock file")

    def embed(self) -> LockedModel:
        if len(self.embed_models) != 1:
            raise PinError("lock file: want exactly one embedding model")
        return self.embed_models[0]


@dataclass(frozen=True)
class Environment:
    """What a result records about where it ran."""

    commit: str
    dirty: bool
    gpu: str | None
    ollama_version: str | None


def load_lock(path: Path) -> Lock:
    try:
        return Lock.model_validate_json(path.read_bytes())
    except (OSError, ValueError) as e:
        raise PinError(f"{path}: {e}") from e


def ollama_url(chat: LockedModel) -> str:
    """Where the local models are served. The ollama provider talks to
    LOREKEEP_LLM_BASE_URL; openaicompat embeds with the default Ollama."""
    if chat.provider == PROVIDER_OLLAMA:
        return os.environ.get("LOREKEEP_LLM_BASE_URL") or DEFAULT_OLLAMA_URL
    return DEFAULT_OLLAMA_URL


def _local(chat: LockedModel, embed: LockedModel) -> list[LockedModel]:
    """The models of the run that Ollama serves, as cmd/lorekeep picks
    them: none with the fake provider, the embedding model with
    openaicompat, both with ollama."""
    if chat.provider == PROVIDER_FAKE:
        return []
    return [chat, embed] if chat.provider == PROVIDER_OLLAMA else [embed]


def check_models(chat: LockedModel, embed: LockedModel, today: date) -> None:
    """Abort unless every model the run uses is the one the lock pins:
    the local digests against Ollama's /api/tags (TH-16), the hosted row by
    the age of its check (FF-18). The fake provider pins nothing."""
    local = _local(chat, embed)
    if not local:
        return
    if chat.provider == PROVIDER_OPENAICOMPAT:
        _check_hosted(chat, today)
    rep = httpx.get(f"{ollama_url(chat)}/api/tags")
    rep.raise_for_status()
    pulled = {m["name"]: m["digest"] for m in rep.json()["models"]}
    for m in local:
        if m.digest is None:
            raise PinError(f"lock file: {m.tag} has no digest")
        if m.tag not in pulled:
            raise PinError(f"{m.tag} is not pulled in Ollama")
        if pulled[m.tag] != m.digest:
            raise PinError(f"{m.tag}: Ollama has digest {pulled[m.tag]}, lock says {m.digest}")


def _check_hosted(m: LockedModel, today: date) -> None:
    if m.verified_at is None:
        raise PinError(f"lock file: hosted {m.tag} has no verified_at")
    age = (today - m.verified_at).days
    if age < 0:
        raise PinError(f"lock file: hosted {m.tag} verified_at {m.verified_at} is in the future")
    if age > HOSTED_FAIL_DAYS:
        raise PinError(f"{m.tag} was last verified {age} days ago, more than {HOSTED_FAIL_DAYS}")
    if age > HOSTED_WARN_DAYS:
        print(f"warning: {m.tag} was last verified {age} days ago; check the provider's page")


def environment(root: Path, chat: LockedModel) -> Environment:
    """The commit, the GPU and the Ollama version a run is measured on."""
    sha = _git(root, "rev-parse", "HEAD")
    # Result files of earlier runs are not changes to what is measured.
    dirty = _git(root, "status", "--porcelain", "--", ".", ":(exclude)eval/results") != ""
    version = None
    if chat.provider != PROVIDER_FAKE:
        version = str(httpx.get(f"{ollama_url(chat)}/api/version").json()["version"])
    return Environment(commit=sha, dirty=dirty, gpu=_gpu(), ollama_version=version)


@contextmanager
def loaded(chat: LockedModel, embed: LockedModel) -> Iterator[None]:
    """Hold the run's local chat model in memory before the first turn, or
    the decision cap of the first live turns would time out while Ollama
    loads it; and free the GPU of every local model of the run afterwards,
    since other work shares it."""
    url = ollama_url(chat)
    try:
        if chat.provider == PROVIDER_OLLAMA:
            # An empty prompt loads the model and generates nothing.
            body = {"model": chat.tag}
            httpx.post(f"{url}/api/generate", json=body, timeout=LOAD_TIMEOUT_S).raise_for_status()
        yield
    finally:
        for m in _local(chat, embed):
            # Raising here would hide the error that ended the run.
            try:
                unload: dict[str, object] = {"model": m.tag, "keep_alive": 0}
                httpx.post(f"{url}/api/generate", json=unload).raise_for_status()
            except httpx.HTTPError as e:
                print(f"warning: could not unload {m.tag}: {e}")


def model_env(chat: LockedModel, embed: LockedModel) -> dict[str, str]:
    """The server's configuration for chat and embed."""
    return {
        "LOREKEEP_PROVIDER": chat.provider,
        "LOREKEEP_MODEL": chat.tag,
        "LOREKEEP_EMBED_MODEL": embed.tag,
    }


def health_timeout(chat: LockedModel) -> float:
    return FAKE_HEALTH_TIMEOUT_S if chat.provider == PROVIDER_FAKE else LIVE_HEALTH_TIMEOUT_S


def repo_root() -> Path:
    """The lorekeep repository the command runs in."""
    for d in [Path.cwd(), *Path.cwd().parents]:
        if (d / "go.mod").is_file():
            return d
    raise ServerError("run lorekeep-eval inside the lorekeep repository")


def build(root: Path) -> Path:
    """Build bin/lorekeep from the working tree and return its path."""
    binary = root / "bin" / ("lorekeep.exe" if os.name == "nt" else "lorekeep")
    subprocess.run(["go", "build", "-o", str(binary), "./cmd/lorekeep"], cwd=root, check=True)
    return binary


@contextmanager
def serve(
    binary: Path, data_dir: Path, env: Mapping[str, str], health_timeout_s: float
) -> Iterator[str]:
    """Run binary, as build left it in the repository's bin/, in eval mode
    on a free loopback port with env added to the environment, and yield
    its base URL once /v1/health answers. Serve builds the world index first
    when the data folder has none, so health_timeout_s has to cover
    embedding the lore."""
    root = binary.parents[1]
    addr = f"127.0.0.1:{_free_port()}"
    full = (
        os.environ
        | dict(env)
        | {
            "LOREKEEP_MODE": "eval",
            "LOREKEEP_DATA_DIR": str(data_dir),
            "LOREKEEP_ADDR": addr,
        }
    )
    proc = subprocess.Popen([binary, "serve"], cwd=root, env=full)
    try:
        url = f"http://{addr}"
        _wait_healthy(proc, url, health_timeout_s)
        yield url
    finally:
        proc.terminate()
        proc.wait(timeout=STOP_TIMEOUT_S)


def _free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port: int = s.getsockname()[1]
        return port


def _wait_healthy(proc: subprocess.Popen[bytes], url: str, timeout_s: float) -> None:
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise ServerError(f"server exited with code {proc.returncode}")
        try:
            if httpx.get(f"{url}/v1/health").status_code == httpx.codes.OK:
                return
        except httpx.TransportError:
            pass
        time.sleep(HEALTH_POLL_S)
    raise ServerError(f"server not healthy after {timeout_s} s")


def _git(root: Path, *args: str) -> str:
    out = subprocess.run(["git", *args], cwd=root, check=True, capture_output=True, text=True)
    return out.stdout.strip()


def _gpu() -> str | None:
    try:
        out = subprocess.run(
            ["nvidia-smi", "--query-gpu=name", "--format=csv,noheader"],
            check=True,
            capture_output=True,
            text=True,
        )
    except (OSError, subprocess.CalledProcessError):
        return None
    names = out.stdout.strip().splitlines()
    return names[0] if names else None
