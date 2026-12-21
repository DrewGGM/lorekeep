"""Client of the lorekeep HTTP API: sessions and streamed turns.

Latency is measured here, on the client side, from sending the request
(evaluation plan section 1, principle 6).
"""

import json
import time
import uuid
from collections.abc import Iterator
from types import TracebackType
from typing import Any, Self

import httpx
from pydantic import BaseModel, ConfigDict

# The server will cut a turn at 12 s (architecture section 6, T-035); this
# only catches a server that stopped answering.
TIMEOUT_S = 30.0
NS_PER_MS = 1_000_000


class ApiError(Exception):
    """A request the server answered with an error envelope."""

    def __init__(self, status: int, code: str) -> None:
        super().__init__(f"HTTP {status} {code}")
        self.status = status
        self.code = code


class Event(BaseModel):
    """One server-sent event: its name and its JSON data."""

    model_config = ConfigDict(frozen=True)

    name: str
    data: dict[str, Any]


class _Decision(BaseModel):
    applied: list[dict[str, Any]]
    rejected: list[dict[str, Any]]


class _Done(BaseModel):
    prompt_tokens: int
    completion_tokens: int


class _Created(BaseModel):
    session_id: str
    token: str


class TurnTranscript(BaseModel):
    """Every event of one turn in arrival order, with the client-side time
    from the request to the first speech.delta and to done (None if the
    stream never carried one)."""

    model_config = ConfigDict(frozen=True)

    turn_id: str
    events: list[Event]
    ttft_ms: float | None
    done_ms: float | None

    def _only(self, name: str) -> dict[str, Any]:
        found = [e.data for e in self.events if e.name == name]
        if len(found) != 1:
            raise ValueError(f"turn {self.turn_id}: {len(found)} {name} events, want 1")
        return found[0]

    @property
    def proposals(self) -> int:
        """Actions the model proposed, applied or rejected. A decision that
        could not be read is a rejection without an action and proposed
        nothing, as the trace counts it."""
        d = _Decision.model_validate(self._only("decision"))
        return len(d.applied) + sum(1 for r in d.rejected if "action" in r)

    @property
    def rejections(self) -> int:
        """Proposals the engine refused."""
        return len(_Decision.model_validate(self._only("decision")).rejected)

    @property
    def prompt_tokens(self) -> int:
        """Prompt tokens of both model calls, as done reports them."""
        return _Done.model_validate(self._only("done")).prompt_tokens

    @property
    def completion_tokens(self) -> int:
        """Completion tokens of both model calls, as done reports them."""
        return _Done.model_validate(self._only("done")).completion_tokens


class ActionOutcome(BaseModel):
    """A player action the engine applied, or refused with its code."""

    model_config = ConfigDict(frozen=True)

    applied: bool
    body: dict[str, Any]


class Session:
    """A session on the server, addressed with its bearer token."""

    def __init__(self, http: httpx.Client, session_id: str, token: str) -> None:
        self._http = http
        self.session_id = session_id
        self._token = token

    def turn(
        self,
        character_id: str,
        text: str,
        turn_id: str | None = None,
        filler_reply: str | None = None,
    ) -> TurnTranscript:
        """Speak text to character_id and read the whole event stream. With
        filler_reply the turn is a filler turn (eval mode only)."""
        turn_id = turn_id or str(uuid.uuid4())
        body: dict[str, Any] = {"turn_id": turn_id, "character_id": character_id, "text": text}
        if filler_reply is not None:
            body["eval"] = {"filler_reply": filler_reply}
        headers = self._auth()
        events: list[Event] = []
        marks: dict[str, float] = {}
        start = time.perf_counter_ns()
        path = f"/v1/sessions/{self.session_id}/turns"
        with self._http.stream("POST", path, json=body, headers=headers) as rep:
            if rep.status_code != httpx.codes.OK:
                rep.read()
                raise _api_error(rep)
            for ev in _parse_sse(rep.iter_lines()):
                if ev.name not in marks:
                    marks[ev.name] = (time.perf_counter_ns() - start) / NS_PER_MS
                events.append(ev)
        return TurnTranscript(
            turn_id=turn_id,
            events=events,
            ttft_ms=marks.get("speech.delta"),
            done_ms=marks.get("done"),
        )

    def act(self, action: dict[str, Any]) -> ActionOutcome:
        """Run a player action. A refusal by the engine is an outcome, not
        an error: it carries the engine's code."""
        headers = self._auth() | {"Idempotency-Key": str(uuid.uuid4())}
        rep = self._http.post(
            f"/v1/sessions/{self.session_id}/actions", json=action, headers=headers
        )
        if rep.status_code == httpx.codes.OK:
            return ActionOutcome(applied=True, body=rep.json())
        if rep.status_code == httpx.codes.CONFLICT and _code(rep) == "ACTION_REJECTED":
            return ActionOutcome(applied=False, body=rep.json())
        raise _api_error(rep)

    def state(self) -> dict[str, Any]:
        """What the player sees now."""
        return self._get_json("state")

    def advance_clock(self, minutes: int) -> dict[str, Any]:
        """Advance the game clock (eval mode only); the state after it."""
        path = f"/v1/sessions/{self.session_id}/debug/clock"
        rep = self._http.post(path, json={"minutes": minutes}, headers=self._auth())
        if rep.status_code != httpx.codes.OK:
            raise _api_error(rep)
        body: dict[str, Any] = rep.json()
        return body

    def trace(self) -> list[dict[str, Any]]:
        """The session's trace rows, in turn order (eval mode only)."""
        rows: list[dict[str, Any]] = self._get_json("debug/trace")["turns"]
        return rows

    def _get_json(self, sub: str) -> dict[str, Any]:
        rep = self._http.get(f"/v1/sessions/{self.session_id}/{sub}", headers=self._auth())
        if rep.status_code != httpx.codes.OK:
            raise _api_error(rep)
        body: dict[str, Any] = rep.json()
        return body

    def _auth(self) -> dict[str, str]:
        return {"Authorization": f"Bearer {self._token}"}


class Client:
    """Talks to one lorekeep server. Use it as a context manager."""

    def __init__(self, base_url: str) -> None:
        self._http = httpx.Client(base_url=base_url, timeout=TIMEOUT_S)

    def __enter__(self) -> Self:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        self._http.close()

    def create_session(self, switches: dict[str, Any] | None = None) -> Session:
        """Create a session and keep the token the server shows only once.
        switches are the evaluation switches, `arm` and `seed`."""
        rep = self._http.post("/v1/sessions", json=switches or {})
        if rep.status_code != httpx.codes.CREATED:
            raise _api_error(rep)
        created = _Created.model_validate_json(rep.content)
        return Session(self._http, created.session_id, created.token)


def _api_error(rep: httpx.Response) -> ApiError:
    return ApiError(rep.status_code, _code(rep))


def _code(rep: httpx.Response) -> str:
    try:
        return str(rep.json()["error"]["code"])
    except (ValueError, KeyError, TypeError):
        return "UNREADABLE_ERROR"


def _parse_sse(lines: Iterator[str]) -> Iterator[Event]:
    """Yield each event of a server-sent event stream as it completes."""
    name, data = "", list[str]()
    for line in lines:
        if line == "":
            if data:
                yield Event(name=name, data=json.loads("\n".join(data)))
            name, data = "", list[str]()
        elif line.startswith("event:"):
            name = line.removeprefix("event:").strip()
        elif line.startswith("data:"):
            data.append(line.removeprefix("data:").strip())
