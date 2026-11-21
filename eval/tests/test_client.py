import json
import threading
from collections.abc import Iterator
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any, ClassVar

import pytest

from lorekeep_eval.client import ApiError, Client, Event, TurnTranscript

SESSION = {"session_id": "s1", "token": "t1", "state": {}}
STREAM = [
    (
        "decision",
        {
            "applied": [{"type": "end_conversation"}],
            "rejected": [{"action": {"type": "fly_to"}, "code": "UNKNOWN_ACTION"}],
        },
    ),
    ("speech.delta", {"text": "The tide "}),
    ("speech.delta", {"text": "turns."}),
    ("state", {"minute": 720}),
    (
        "done",
        {"turn_id": "x", "prompt_tokens": 40, "completion_tokens": 5, "ttft_ms": 1, "total_ms": 2},
    ),
]


class FakeApi(BaseHTTPRequestHandler):
    """Answers like the server: a session, then one turn stream per request."""

    turn_status: ClassVar[int] = 200
    seen: ClassVar[list[dict[str, Any]]] = []

    def do_POST(self) -> None:
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        FakeApi.seen.append(
            {"path": self.path, "auth": self.headers["Authorization"], "body": body}
        )
        if self.path == "/v1/sessions":
            self._reply(201, "application/json", json.dumps(SESSION))
        elif self.turn_status != 200:
            error = {
                "error": {"code": "CHARACTER_NOT_PRESENT", "message": "That character is not here."}
            }
            self._reply(self.turn_status, "application/json", json.dumps(error))
        else:
            frames = "".join(
                f"event: {name}\ndata: {json.dumps(data)}\n\n" for name, data in STREAM
            )
            self._reply(200, "text/event-stream", frames)

    def _reply(self, status: int, content_type: str, text: str) -> None:
        raw = text.encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, format: str, *args: object) -> None:
        """Keep the test output free of request logs."""


@pytest.fixture
def base_url() -> Iterator[str]:
    FakeApi.turn_status, FakeApi.seen = 200, []
    server = ThreadingHTTPServer(("127.0.0.1", 0), FakeApi)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    yield f"http://127.0.0.1:{server.server_address[1]}"
    server.shutdown()
    server.server_close()


def test_turn_sends_the_bearer_token_and_the_request_body(base_url: str) -> None:
    with Client(base_url) as client:
        client.create_session().turn("maren", "Hello.", turn_id="turn-1")

    turn = FakeApi.seen[1]
    assert turn["path"] == "/v1/sessions/s1/turns"
    assert turn["auth"] == "Bearer t1"
    assert turn["body"] == {"turn_id": "turn-1", "character_id": "maren", "text": "Hello."}


def test_turn_keeps_events_in_order_and_times_them(base_url: str) -> None:
    with Client(base_url) as client:
        transcript = client.create_session().turn("maren", "Hello.")

    assert [e.name for e in transcript.events] == [name for name, _ in STREAM]
    assert transcript.events[1].data == {"text": "The tide "}
    assert transcript.ttft_ms is not None and transcript.done_ms is not None
    assert 0 <= transcript.ttft_ms <= transcript.done_ms


def test_transcript_counts_proposals_rejections_and_tokens(base_url: str) -> None:
    with Client(base_url) as client:
        transcript = client.create_session().turn("maren", "Hello.")

    assert (transcript.proposals, transcript.rejections) == (2, 1)
    assert (transcript.prompt_tokens, transcript.completion_tokens) == (40, 5)


def test_unreadable_decision_is_a_rejection_without_a_proposal() -> None:
    decision = Event(
        name="decision", data={"applied": [], "rejected": [{"code": "SCHEMA_INVALID"}]}
    )
    transcript = TurnTranscript(turn_id="x", events=[decision], ttft_ms=None, done_ms=None)

    assert (transcript.proposals, transcript.rejections) == (0, 1)


def test_turn_refused_before_the_stream_raises_its_error_code(base_url: str) -> None:
    FakeApi.turn_status = 409
    with Client(base_url) as client, pytest.raises(ApiError) as err:
        client.create_session().turn("orrin", "Hello.")

    assert (err.value.status, err.value.code) == (409, "CHARACTER_NOT_PRESENT")
