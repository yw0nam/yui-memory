import json
import socket
import threading
import time
import urllib.parse
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

from yui_memory import YuiMemoryClient, YuiMemoryError, YuiMemoryProvider, register


RECALL_RESPONSE = {
    "items": [
        {
            "id": "01JSRECALL0000000000000001",
            "rel_path": "semantic/user.md",
            "category": "semantic",
            "title": "User",
            "body": "Likes tea.",
            "source_character": "",
            "recall_policy": "normal",
            "redacted": False,
            "lane": "pinned",
            "score": 1.0,
            "token_count": 3,
            "tags": [],
            "occurred_at": None,
            "due_at": None,
            "status": "",
        }
    ],
    "total_tokens": 12,
    "sanitized_query": "what do I like?",
    "degraded": False,
    "latency_ms": 4,
}

NOTE_RESPONSE = {
    "id": "note-1",
    "rel_path": "semantic/user.md",
    "character": "alice",
    "category": "semantic",
    "frontmatter": {"id": "note-1", "title": "User"},
    "body": "Likes tea.",
    "wikilinks": [],
    "content_hash": "hash-1",
    "mod_time": "2026-12-17T00:00:00Z",
    "size_bytes": 10,
}

LIST_RESPONSE = {
    "items": [
        {
            "id": "note-1",
            "rel_path": "semantic/user.md",
            "category": "semantic",
            "title": "User",
            "tags": [],
            "status": "",
            "recall_policy": "normal",
            "updated_at": "2026-12-17T00:00:00Z",
        }
    ],
    "next_cursor": "",
    "total": 1,
}

GREP_RESPONSE = {
    "matches": [
        {"rel_path": "semantic/user.md", "line": 1, "text": "Likes tea."}
    ],
    "scanned_files": 1,
    "truncated": False,
}


def _default_responder(record):
    method = record["method"]
    path_only = record["path"].split("?", 1)[0]
    if method == "POST" and path_only == "/v1/recall":
        return {"body": RECALL_RESPONSE}
    if method == "PUT" and path_only.startswith("/v1/watermarks/"):
        body = record["body"] or {}
        return {
            "body": {
                "source": path_only.rsplit("/", 1)[-1],
                "cursor": body.get("cursor", ""),
                "last_turn_id": body.get("last_turn_id", ""),
                "updated_at": "2026-12-17T00:00:00Z",
            }
        }
    if method == "GET" and path_only == "/v1/notes":
        return {"body": LIST_RESPONSE}
    if method == "GET" and path_only == "/v1/notes/by-path":
        return {"body": NOTE_RESPONSE}
    if method == "POST" and path_only == "/v1/grep":
        return {"body": GREP_RESPONSE}
    if method == "GET" and path_only.startswith("/v1/notes/"):
        return {"body": NOTE_RESPONSE}
    if method == "POST" and path_only == "/v1/notes":
        return {"status": 201, "body": NOTE_RESPONSE}
    if method == "PATCH" and path_only.startswith("/v1/notes/"):
        return {"body": NOTE_RESPONSE}
    return {"status": 404, "body": {"error": {"code": "not_found", "message": "not found"}}}


class _Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"

    def log_message(self, format, *args):
        return

    def _handle(self):
        server = self.server
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length).decode("utf-8") if length else ""
        body = json.loads(raw) if raw else None
        record = {
            "method": self.command,
            "path": self.path,
            "headers": {k.lower(): v for k, v in self.headers.items()},
            "body": body,
            "raw": raw,
        }
        with server.lock:
            server.requests.append(record)
        spec = server.responder(record)
        if spec.get("delay"):
            time.sleep(spec["delay"])
        if "raw" in spec:
            payload = spec["raw"].encode("utf-8")
        else:
            payload = json.dumps(spec.get("body", {})).encode("utf-8")
        try:
            self.send_response(spec.get("status", 200))
            self.send_header("Content-Type", "application/json")
            for header, value in (spec.get("headers") or {}).items():
                self.send_header(header, value)
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
        except (BrokenPipeError, ConnectionResetError):
            pass

    do_GET = _handle
    do_POST = _handle
    do_PUT = _handle
    do_PATCH = _handle
    do_DELETE = _handle


class _Server(ThreadingHTTPServer):
    daemon_threads = True
    block_on_close = False


class FakeMemoryServer:
    def __init__(self):
        self.httpd = _Server(("127.0.0.1", 0), _Handler)
        self.httpd.requests = []
        self.httpd.lock = threading.Lock()
        self.httpd.responder = _default_responder
        self.thread = threading.Thread(target=self.httpd.serve_forever, daemon=True)

    @property
    def base_url(self):
        host, port = self.httpd.server_address
        return f"http://{host}:{port}"

    @property
    def requests(self):
        with self.httpd.lock:
            return list(self.httpd.requests)

    def start(self):
        self.thread.start()

    def stop(self):
        self.httpd.shutdown()
        self.httpd.server_close()
        self.thread.join(timeout=1)

    def set_responder(self, responder):
        self.httpd.responder = responder


class RawHttpServer:
    def __init__(self, response: bytes):
        self.response = response
        self.sock = socket.socket()
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.sock.bind(("127.0.0.1", 0))
        self.sock.listen(1)
        host, port = self.sock.getsockname()
        self.base_url = f"http://{host}:{port}"
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()

    def _serve(self):
        try:
            conn, _ = self.sock.accept()
        except OSError:
            return
        try:
            conn.recv(4096)
            conn.sendall(self.response)
            try:
                conn.shutdown(socket.SHUT_WR)
            except OSError:
                pass
        except OSError:
            pass
        finally:
            conn.close()

    def stop(self):
        self.sock.close()
        self.thread.join(timeout=1)


@pytest.fixture
def memory_server():
    server = FakeMemoryServer()
    server.start()
    yield server
    server.stop()


def wait_for(predicate, timeout=2.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.01)
    raise AssertionError("timed out waiting for condition")


def closed_port_url():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    return f"http://127.0.0.1:{port}"


def test_register_registers_provider_without_hermes(memory_server):
    class FakeContext:
        def __init__(self):
            self.config = {"base_url": memory_server.base_url, "api_key": "secret-key"}
            self.providers = []

        def register_memory_provider(self, provider):
            self.providers.append(provider)

    ctx = FakeContext()
    returned = register(ctx)
    assert len(ctx.providers) == 1
    assert isinstance(ctx.providers[0], YuiMemoryProvider)
    assert returned is ctx.providers[0]
    assert ctx.providers[0].initialize("session-1") is True
    assert ctx.providers[0].system_prompt_block() == ""
    assert ctx.providers[0].shutdown() is None


def test_lifecycle_hook_order_and_wire_contracts(memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    assert provider.initialize("session-1") is True
    assert provider.system_prompt_block() == ""

    context = provider.prefetch("what do I like?")
    assert context == "## User\nLikes tea."
    assert provider.recall_status() == {
        "ok": True,
        "items": 1,
        "total_tokens": 12,
        "degraded": False,
        "latency_ms": 4,
        "error": None,
    }

    before = datetime.now(timezone.utc)
    provider.sync_turn("hi", "hello", last_turn_id="turn-7")
    after = datetime.now(timezone.utc)
    wait_for(lambda: any(r["path"] == "/v1/watermarks/hermes" for r in memory_server.requests))
    provider.on_session_switch("session-2")
    assert provider.shutdown() is None

    requests = memory_server.requests
    assert [(r["method"], r["path"]) for r in requests] == [
        ("POST", "/v1/recall"),
        ("PUT", "/v1/watermarks/hermes"),
    ]
    assert requests[0]["headers"]["x-api-key"] == "secret-key"
    assert requests[0]["headers"]["content-type"] == "application/json"
    assert requests[0]["raw"] == '{"query":"what do I like?"}'
    assert requests[1]["headers"]["x-api-key"] == "secret-key"
    assert requests[1]["headers"]["content-type"] == "application/json"
    watermark = requests[1]["body"]
    assert set(watermark) == {"cursor", "last_turn_id"}
    assert watermark["last_turn_id"] == "turn-7"
    cursor = datetime.fromisoformat(watermark["cursor"])
    assert cursor.tzinfo is not None
    assert cursor.utcoffset() == timedelta(0)
    assert before <= cursor <= after


def test_queue_prefetch_runs_in_background_and_caches_result(memory_server):
    memory_server.set_responder(
        lambda record: {"body": RECALL_RESPONSE, "delay": 0.25}
    )
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    started = time.monotonic()
    assert provider.queue_prefetch("what do I like?") is None
    assert time.monotonic() - started < 0.1
    wait_for(lambda: provider.recall_status()["ok"] is True)

    assert provider.prefetch("what do I like?") == "## User\nLikes tea."
    requests = memory_server.requests
    assert len(requests) == 1
    assert requests[0]["raw"] == '{"query":"what do I like?"}'
    provider.shutdown()


def test_on_session_switch_clears_prefetch_cache(memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    provider.queue_prefetch("what do I like?")
    wait_for(lambda: provider.recall_status()["ok"] is True)
    assert len(memory_server.requests) == 1

    provider.on_session_switch("session-2")
    assert provider.prefetch("what do I like?") == "## User\nLikes tea."
    assert len(memory_server.requests) == 2
    provider.shutdown()


def test_hook_methods_accept_hermes_keyword_arguments(memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    assert provider.prefetch("hello", session_id="session-1") == "## User\nLikes tea."
    assert provider.queue_prefetch("next", session_id="session-1") is None
    wait_for(lambda: len(memory_server.requests) == 2)
    provider.on_session_switch("session-2", reset=False, session_id="session-1")
    assert provider.shutdown() is None


def test_background_watermark_writes_are_serialized_and_ordered(memory_server):
    lock = threading.Lock()
    state = {"active": 0, "max_active": 0, "completed": 0}

    def responder(record):
        if record["method"] == "PUT" and record["path"].startswith("/v1/watermarks/"):
            with lock:
                state["active"] += 1
                state["max_active"] = max(state["max_active"], state["active"])
            time.sleep(0.15)
            with lock:
                state["active"] -= 1
                state["completed"] += 1
            body = record["body"] or {}
            return {
                "body": {
                    "source": "hermes",
                    "cursor": body.get("cursor", ""),
                    "last_turn_id": body.get("last_turn_id", ""),
                    "updated_at": "2026-12-17T00:00:00Z",
                }
            }
        return _default_responder(record)

    memory_server.set_responder(responder)
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    provider.sync_turn("u1", "a1", cursor="2026-01-02T00:00:00+00:00", last_turn_id="turn-1")
    provider.sync_turn("u2", "a2", cursor="2026-01-01T00:00:00+00:00", last_turn_id="turn-2")
    wait_for(lambda: state["completed"] == 2)

    assert state["max_active"] == 1
    assert [r["body"]["last_turn_id"] for r in memory_server.requests] == ["turn-1", "turn-2"]
    provider.shutdown()


def test_shutdown_guards_new_background_work(memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")
    provider.shutdown()

    assert provider.sync_turn("hi", "hello", last_turn_id="turn-1") is None
    assert provider.queue_prefetch("what do I like?") is None
    time.sleep(0.2)
    assert memory_server.requests == []

    assert provider.initialize("session-2") is True
    provider.sync_turn("hi", "hello", last_turn_id="turn-2")
    wait_for(lambda: len(memory_server.requests) == 1)
    assert provider.shutdown() is None


@pytest.mark.parametrize(
    ("mode", "expected_error"),
    [
        ("http_500", "http_500"),
        ("connection_refused", "connection_error"),
        ("timeout", "timeout"),
    ],
)
def test_prefetch_fail_open_on_errors_and_timeout(mode, expected_error, memory_server):
    if mode == "http_500":
        memory_server.set_responder(
            lambda record: {
                "status": 500,
                "body": {"error": {"code": "internal", "message": "boom"}},
            }
        )
        provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
        started = time.monotonic()
        assert provider.prefetch("q") == ""
        assert time.monotonic() - started < 1.0
    elif mode == "timeout":
        memory_server.set_responder(
            lambda record: {"body": RECALL_RESPONSE, "delay": 1.2}
        )
        provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
        started = time.monotonic()
        assert provider.prefetch("q") == ""
        elapsed = time.monotonic() - started
        assert elapsed < 1.1
    else:
        provider = YuiMemoryProvider(base_url=closed_port_url(), api_key="secret-key")
        assert provider.prefetch("q") == ""

    status = provider.recall_status()
    assert status["ok"] is False
    assert status["error"] == expected_error
    assert provider.shutdown() is None


def test_sync_turn_is_nonblocking_and_fail_open(memory_server):
    memory_server.set_responder(
        lambda record: {"status": 500, "body": {"error": {"code": "internal", "message": "boom"}}}
    )
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    started = time.monotonic()
    assert provider.sync_turn("hi", "hello", last_turn_id="turn-1") is None
    assert time.monotonic() - started < 0.1
    wait_for(lambda: len(memory_server.requests) == 1)

    refused = YuiMemoryProvider(base_url=closed_port_url(), api_key="secret-key")
    refused.initialize("session-1")
    started = time.monotonic()
    assert refused.sync_turn("hi", "hello", last_turn_id="turn-2") is None
    assert time.monotonic() - started < 0.1
    provider.shutdown()
    refused.shutdown()


def test_tool_wrappers_map_to_rest_contract(memory_server):
    delete_calls = []

    def responder(record):
        if record["method"] == "DELETE":
            delete_calls.append(record["path"])
            return {
                "body": {
                    "id": "note-1",
                    "rel_path": "semantic/user.md",
                    "hard_deleted": len(delete_calls) == 2,
                }
            }
        return _default_responder(record)

    memory_server.set_responder(responder)
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    schemas = provider.get_tool_schemas()
    assert [schema["name"] for schema in schemas] == [
        "memory_recall",
        "memory_list",
        "memory_grep",
        "memory_read",
        "memory_write",
        "memory_update",
        "memory_forget",
    ]
    assert all(schema["parameters"]["type"] == "object" for schema in schemas)

    recall = provider.handle_tool_call(
        "memory_recall",
        {"query": "hello", "scope": "private", "max_tokens": 512},
    )
    assert json.loads(recall) == RECALL_RESPONSE
    read = provider.handle_tool_call(
        "memory_read",
        {"id": "note-1", "confirm": True, "character": "alice"},
    )
    assert json.loads(read) == NOTE_RESPONSE
    write = provider.handle_tool_call(
        "memory_write",
        {
            "category": "semantic",
            "title": "T",
            "body": "B",
            "tags": ["x"],
            "supersedes": ["old"],
        },
    )
    assert json.loads(write) == NOTE_RESPONSE
    update = provider.handle_tool_call(
        "memory_update",
        {"id": "note-1", "mode": "append", "body": "more"},
    )
    assert json.loads(update) == NOTE_RESPONSE
    soft_forget = provider.handle_tool_call("memory_forget", {"id": "note-1"})
    assert json.loads(soft_forget) == {
        "id": "note-1",
        "rel_path": "semantic/user.md",
        "hard_deleted": False,
    }
    hard_forget = provider.handle_tool_call(
        "memory_forget", {"id": "note-1", "hard_delete": True}
    )
    assert json.loads(hard_forget) == {
        "id": "note-1",
        "rel_path": "semantic/user.md",
        "hard_deleted": True,
    }

    requests = memory_server.requests
    assert [(r["method"], r["path"]) for r in requests] == [
        ("POST", "/v1/recall"),
        ("GET", "/v1/notes/note-1?confirm=true&character=alice"),
        ("POST", "/v1/notes"),
        ("PATCH", "/v1/notes/note-1"),
        ("DELETE", "/v1/notes/note-1?hard_delete=false"),
        ("DELETE", "/v1/notes/note-1?hard_delete=true"),
    ]
    assert requests[0]["raw"] == '{"query":"hello","scope":"private","max_tokens":512}'
    assert requests[1]["raw"] == ""
    assert requests[2]["body"] == {
        "category": "semantic",
        "title": "T",
        "body": "B",
        "tags": ["x"],
        "supersedes": ["old"],
    }
    assert requests[3]["body"] == {"mode": "append", "body": "more"}
    assert all(r["headers"]["x-api-key"] == "secret-key" for r in requests)
    provider.shutdown()


def test_tool_wrappers_return_structured_errors(memory_server):
    memory_server.set_responder(
        lambda record: {
            "status": 500,
            "body": {"error": {"code": "internal", "message": "boom"}},
        }
    )
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    result = provider.handle_tool_call("memory_recall", {"query": "hello"})
    assert json.loads(result) == {
        "error": {"code": "http_500", "message": "internal: boom"}
    }
    unknown = provider.handle_tool_call("nope", {})
    assert json.loads(unknown) == {
        "error": {"code": "unknown_tool", "message": "unknown tool: nope"}
    }
    provider.shutdown()


@pytest.mark.parametrize(
    ("tool_name", "arguments"),
    [
        ("memory_update", {"id": None}),
        ("memory_forget", {"id": 42}),
    ],
)
def test_tool_wrappers_reject_invalid_id(tool_name, arguments, memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    result = provider.handle_tool_call(tool_name, arguments)
    assert json.loads(result) == {
        "error": {
            "code": "invalid_input",
            "message": "id must be a non-empty string",
        }
    }
    assert memory_server.requests == []
    provider.shutdown()


def test_client_wraps_invalid_json_response_as_invalid_response(memory_server):
    memory_server.set_responder(lambda record: {"raw": "not json"})
    client = YuiMemoryClient(base_url=memory_server.base_url, api_key="secret-key")
    with pytest.raises(YuiMemoryError) as exc:
        client.recall({"query": "q"})
    assert exc.value.code == "invalid_response"
    assert str(exc.value).startswith("invalid JSON response:")

    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")
    assert provider.prefetch("q") == ""
    assert provider.recall_status()["error"] == "invalid_response"
    tool_error = json.loads(provider.handle_tool_call("memory_recall", {"query": "q"}))
    assert tool_error["error"]["code"] == "invalid_response"
    assert tool_error["error"]["message"].startswith("invalid JSON response:")
    provider.shutdown()


@pytest.mark.parametrize("mode", ["bad_status", "incomplete_read"])
def test_client_wraps_http_exceptions_as_invalid_response(mode):
    if mode == "bad_status":
        response = b"NOT HTTP\r\n\r\n"
    else:
        response = (
            b"HTTP/1.0 200 OK\r\n"
            b"Content-Type: application/json\r\n"
            b"Content-Length: 100\r\n\r\n"
            b'{"items":'
        )
    server = RawHttpServer(response)
    try:
        client = YuiMemoryClient(base_url=server.base_url, api_key="secret-key")
        with pytest.raises(YuiMemoryError) as exc:
            client.recall({"query": "q"})
        assert exc.value.code == "invalid_response"
    finally:
        server.stop()


@pytest.mark.parametrize(
    "base_url",
    ["ftp://127.0.0.1:8080", "file:///tmp/vault", "not-a-url"],
)
def test_client_rejects_non_http_scheme(base_url):
    with pytest.raises(ValueError, match="http:// or https://"):
        YuiMemoryClient(base_url, "secret-key")


def test_client_does_not_follow_redirects_with_api_key(memory_server):
    target = FakeMemoryServer()
    target.start()
    try:
        memory_server.set_responder(
            lambda record: {
                "status": 302,
                "headers": {"Location": f"{target.base_url}/v1/recall"},
                "body": {},
            }
        )
        client = YuiMemoryClient(base_url=memory_server.base_url, api_key="secret-key")
        with pytest.raises(YuiMemoryError) as exc:
            client.recall({"query": "q"})
        assert exc.value.code == "http_302"
        assert target.requests == []
    finally:
        target.stop()


def test_provider_hermes_memory_provider_contract(memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    assert provider.name == "yui_memory"
    assert provider.is_available() is True
    assert provider.initialize("session-1") is True

    provider.prefetch("what do I like?")
    status = provider.recall_status()
    assert status["ok"] is True
    assert status["items"] == 1
    assert status.provider_label == "yui-memory"
    assert status.count == 1
    assert status.glyph == "\U0001f9e0"
    provider.shutdown()


def test_browse_tools_map_to_rest_contract(memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    listed = provider.handle_tool_call(
        "memory_list",
        {
            "category": "semantic",
            "glob": "**/*.md",
            "status": "draft",
            "include_invalid": True,
            "scope": "private",
            "sort": "path_asc",
            "limit": 10,
            "cursor": "abc",
        },
    )
    assert json.loads(listed) == LIST_RESPONSE

    grepped = provider.handle_tool_call(
        "memory_grep",
        {
            "query": "tea",
            "regex": True,
            "case_sensitive": False,
            "category": "semantic",
            "glob": "*.md",
            "include_invalid": True,
            "scope": "private",
            "context_lines": 1,
            "max_matches": 5,
        },
    )
    assert json.loads(grepped) == GREP_RESPONSE

    read_path = provider.handle_tool_call(
        "memory_read",
        {
            "path": "semantic/user.md",
            "start_line": 2,
            "end_line": 4,
            "confirm": True,
            "character": "bob",
        },
    )
    assert json.loads(read_path) == NOTE_RESPONSE

    read_id = provider.handle_tool_call(
        "memory_read",
        {"id": "note-1", "start_line": 1, "end_line": 2},
    )
    assert json.loads(read_id) == NOTE_RESPONSE

    requests = memory_server.requests
    assert requests[0]["method"] == "GET"
    list_url = urllib.parse.urlsplit(requests[0]["path"])
    assert list_url.path == "/v1/notes"
    assert urllib.parse.parse_qs(list_url.query) == {
        "category": ["semantic"],
        "glob": ["**/*.md"],
        "status": ["draft"],
        "include_invalid": ["true"],
        "scope": ["private"],
        "sort": ["path_asc"],
        "limit": ["10"],
        "cursor": ["abc"],
    }
    assert requests[1]["method"] == "POST"
    assert urllib.parse.urlsplit(requests[1]["path"]).path == "/v1/grep"
    assert requests[1]["body"] == {
        "query": "tea",
        "regex": True,
        "case_sensitive": False,
        "category": "semantic",
        "glob": "*.md",
        "include_invalid": True,
        "scope": "private",
        "context_lines": 1,
        "max_matches": 5,
    }
    assert requests[1]["headers"]["content-type"] == "application/json"
    assert requests[2]["method"] == "GET"
    path_url = urllib.parse.urlsplit(requests[2]["path"])
    assert path_url.path == "/v1/notes/by-path"
    assert urllib.parse.parse_qs(path_url.query) == {
        "path": ["semantic/user.md"],
        "start_line": ["2"],
        "end_line": ["4"],
        "confirm": ["true"],
        "character": ["bob"],
    }
    assert requests[3]["path"] == "/v1/notes/note-1?start_line=1&end_line=2"
    assert all(r["headers"]["x-api-key"] == "secret-key" for r in requests)
    provider.shutdown()


def test_client_browse_methods_validate_and_encode(memory_server):
    client = YuiMemoryClient(base_url=memory_server.base_url, api_key="secret-key")
    with pytest.raises(ValueError):
        client.read()
    with pytest.raises(ValueError):
        client.read("note-1", path="semantic/user.md")
    with pytest.raises(ValueError):
        client.read("   ")
    with pytest.raises(ValueError):
        client.read(path="")

    client.read("note-1", confirm=True, character="bob")
    client.read(path="semantic/user.md", start_line=1, end_line=2)
    client.list_notes({"category": "semantic", "glob": None, "include_invalid": False})
    client.grep({"query": "tea"})

    requests = memory_server.requests
    assert requests[0]["path"] == "/v1/notes/note-1?confirm=true&character=bob"
    assert requests[1]["path"] == "/v1/notes/by-path?path=semantic%2Fuser.md&start_line=1&end_line=2"
    assert requests[2]["path"] == "/v1/notes?category=semantic&include_invalid=false"
    assert requests[3]["method"] == "POST"
    assert requests[3]["path"] == "/v1/grep"
    assert requests[3]["body"] == {"query": "tea"}


@pytest.mark.parametrize(
    ("arguments", "message"),
    [
        ({}, "query must be a non-empty string"),
        ({"query": "   "}, "query must be a non-empty string"),
        ({"query": 42}, "query must be a non-empty string"),
    ],
)
def test_memory_grep_rejects_invalid_query(arguments, message, memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    result = provider.handle_tool_call("memory_grep", arguments)
    assert json.loads(result) == {
        "error": {"code": "invalid_input", "message": message}
    }
    assert memory_server.requests == []
    provider.shutdown()


@pytest.mark.parametrize(
    "arguments",
    [
        {},
        {"id": "note-1", "path": "semantic/user.md"},
        {"id": "   "},
        {"path": ""},
    ],
)
def test_memory_read_requires_exactly_one_of_id_or_path(arguments, memory_server):
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="secret-key")
    provider.initialize("session-1")

    result = provider.handle_tool_call("memory_read", arguments)
    error = json.loads(result)["error"]
    assert error["code"] == "invalid_input"
    assert "id or path" in error["message"]
    assert memory_server.requests == []
    provider.shutdown()


def test_tool_schemas_describe_browse_tools():
    provider = YuiMemoryProvider(base_url="http://127.0.0.1:1", api_key="secret-key")
    schemas = provider.get_tool_schemas()
    assert [schema["name"] for schema in schemas] == [
        "memory_recall",
        "memory_list",
        "memory_grep",
        "memory_read",
        "memory_write",
        "memory_update",
        "memory_forget",
    ]
    by_name = {schema["name"]: schema for schema in schemas}
    for schema in schemas:
        parameters = schema["parameters"]
        assert parameters["type"] == "object"
        assert "oneOf" not in parameters
        assert "anyOf" not in parameters

    recall = by_name["memory_recall"]
    assert recall["description"].startswith(
        'Ranked semantic search over long-term memories ("what do I know about X").'
    )

    listed = by_name["memory_list"]
    assert listed["description"] == (
        "Browse note paths and metadata without content. "
        "Typical flow: memory_list/memory_grep -> memory_read."
    )
    assert listed["parameters"]["required"] == []
    assert listed["parameters"]["properties"] == {
        "category": {"type": "string"},
        "glob": {"type": "string"},
        "status": {"type": "string"},
        "include_invalid": {"type": "boolean"},
        "scope": {"type": "string"},
        "sort": {"type": "string"},
        "limit": {"type": "integer"},
        "cursor": {"type": "string"},
    }

    grepped = by_name["memory_grep"]
    assert grepped["description"] == (
        "Exact substring or RE2 regex search across note bodies, returning 1-based "
        "line numbers. Searches bodies only."
    )
    assert grepped["parameters"]["required"] == ["query"]
    assert grepped["parameters"]["properties"] == {
        "query": {"type": "string"},
        "regex": {"type": "boolean"},
        "case_sensitive": {"type": "boolean"},
        "category": {"type": "string"},
        "glob": {"type": "string"},
        "include_invalid": {"type": "boolean"},
        "scope": {"type": "string"},
        "context_lines": {"type": "integer"},
        "max_matches": {"type": "integer"},
    }

    read = by_name["memory_read"]
    assert read["description"] == (
        "Read one memory note by id or path, optionally a 1-based line range, "
        "with incoming backlinks. Provide either id or path."
    )
    assert read["parameters"]["required"] == []
    assert read["parameters"]["properties"] == {
        "id": {"type": "string"},
        "path": {"type": "string"},
        "start_line": {"type": "integer"},
        "end_line": {"type": "integer"},
        "confirm": {"type": "boolean"},
        "character": {"type": "string"},
    }

    assert by_name["memory_write"]["parameters"]["required"] == [
        "category",
        "title",
        "body",
    ]
    assert by_name["memory_update"]["parameters"]["required"] == ["id"]
    assert by_name["memory_forget"]["parameters"]["required"] == ["id"]
    provider.shutdown()


def test_register_reads_hermes_config_without_env(memory_server, monkeypatch) -> None:
    import sys
    import types

    monkeypatch.delenv("YUI_MEMORY_URL", raising=False)
    monkeypatch.delenv("YUI_MEMORY_BASE_URL", raising=False)
    monkeypatch.delenv("YUI_MEMORY_API_KEY", raising=False)
    monkeypatch.delenv("YUI_MEMORY_TIMEOUT_MS", raising=False)

    fake_cfg = {
        "memory": {
            "yui_memory": {
                "base_url": memory_server.base_url,
                "api_key": "cfg-key",
                "timeout_ms": 650,
            }
        }
    }

    def fake_load_config() -> dict:
        return fake_cfg

    def fake_cfg_get(cfg, *keys, default=None):
        if not isinstance(cfg, dict):
            return default
        node = cfg
        for key in keys:
            if not isinstance(node, dict) or key not in node:
                return default
            node = node[key]
        return node

    pkg = types.ModuleType("hermes_cli")
    mod = types.ModuleType("hermes_cli.config")
    mod.load_config = fake_load_config
    mod.cfg_get = fake_cfg_get
    pkg.config = mod
    monkeypatch.setitem(sys.modules, "hermes_cli", pkg)
    monkeypatch.setitem(sys.modules, "hermes_cli.config", mod)

    registered = []

    class Ctx:
        def register_memory_provider(self, provider):
            registered.append(provider)

    provider = register(Ctx())
    try:
        assert registered == [provider]
        result = json.loads(provider.handle_tool_call("memory_list", {}))
        assert "items" in result
        assert memory_server.requests[-1]["headers"]["x-api-key"] == "cfg-key"
    finally:
        provider.shutdown()


def _install_secret_scope(monkeypatch, get_secret) -> None:
    import sys
    import types

    pkg = types.ModuleType("agent")
    mod = types.ModuleType("agent.secret_scope")
    mod.get_secret = get_secret
    pkg.secret_scope = mod
    monkeypatch.setitem(sys.modules, "agent", pkg)
    monkeypatch.setitem(sys.modules, "agent.secret_scope", mod)


def test_api_key_comes_from_profile_scope_bound_at_initialize(memory_server, monkeypatch) -> None:
    monkeypatch.setenv("YUI_MEMORY_API_KEY", "other-profile-key")
    scope: dict[str, str] | None = None

    def get_secret(name, default=None):
        if scope is None:
            raise RuntimeError("no profile secret scope active")
        return scope.get(name, default)

    _install_secret_scope(monkeypatch, get_secret)
    provider = YuiMemoryProvider(base_url=memory_server.base_url)
    try:
        scope = {"YUI_MEMORY_API_KEY": "alice-key"}
        provider.initialize("session-1")
        provider.prefetch("tea")
        assert memory_server.requests[-1]["headers"]["x-api-key"] == "alice-key"
    finally:
        provider.shutdown()


def test_string_timeout_is_accepted(memory_server) -> None:
    provider = YuiMemoryProvider(base_url=memory_server.base_url, api_key="alice-key", timeout_ms="800")
    try:
        assert "items" in json.loads(provider.handle_tool_call("memory_list", {}))
    finally:
        provider.shutdown()


def test_register_ships_memory_and_reflection_skills(memory_server) -> None:
    skills = {}

    class Ctx:
        config = {"base_url": memory_server.base_url, "api_key": "alice-key"}

        def register_memory_provider(self, provider):
            pass

        def register_skill(self, name, path, description=""):
            skills[name] = (path.read_text(encoding="utf-8").splitlines()[1], bool(description))

    register(Ctx()).shutdown()
    assert skills == {"memory": ("name: memory", True), "reflection": ("name: reflection", True)}


def _load_golden_format_cases() -> list[dict]:
    from pathlib import Path

    golden_path = (
        Path(__file__).resolve().parents[2]
        / "testdata"
        / "recall_format_golden.json"
    )
    return json.loads(golden_path.read_text(encoding="utf-8"))["cases"]


@pytest.mark.parametrize(
    "case", _load_golden_format_cases(), ids=lambda c: c["name"]
)
def test_prefetch_matches_shared_golden_time_vectors(memory_server, case) -> None:
    from datetime import datetime

    fixed_now = datetime.fromisoformat(case["now"].replace("Z", "+00:00"))
    memory_server.set_responder(lambda record: {"body": case["data"]})
    provider = YuiMemoryProvider(
        base_url=memory_server.base_url,
        api_key="secret-key",
        timezone=case["timezone"],
        clock=lambda: fixed_now,
    )
    provider.initialize("session-golden")
    try:
        assert provider.prefetch("q") == case["expected"]
    finally:
        provider.shutdown()


def test_queue_prefetch_caches_structured_data_and_formats_at_consume_time(
    memory_server,
) -> None:
    import time
    from datetime import datetime, timezone

    current_time = [datetime(2026, 12, 18, 12, 0, 0, tzinfo=timezone.utc)]
    memory_server.set_responder(
        lambda record: {
            "body": {
                "items": [
                    {
                        "title": "Team Sync",
                        "body": "Review milestones.",
                        "occurred_at": "2026-12-18T10:00:00Z",
                        "due_at": "2026-12-18T15:00:00Z",
                        "status": "open",
                    }
                ],
                "total_tokens": 18,
                "degraded": False,
                "latency_ms": 5,
            }
        }
    )
    provider = YuiMemoryProvider(
        base_url=memory_server.base_url,
        api_key="secret-key",
        timezone="UTC",
        clock=lambda: current_time[0],
    )
    provider.initialize("session-cache")
    try:
        provider.queue_prefetch("team sync")
        deadline = time.monotonic() + 2.0
        while not memory_server.requests and time.monotonic() < deadline:
            time.sleep(0.01)
        # Allow background worker to store the structured payload.
        time.sleep(0.05)

        # Advance wall clock by 2 hours before consuming the prefetched result.
        current_time[0] = datetime(2026, 12, 18, 14, 0, 0, tzinfo=timezone.utc)
        rendered = provider.prefetch("team sync")

        assert len(memory_server.requests) == 1
        assert (
            rendered
            == "## Team Sync [2026-12-18 (4h ago); due 2026-12-18 (in 1h)]\nReview milestones."
        )
        status = provider.recall_status()
        assert status["ok"] is True
        assert status["items"] == 1
    finally:
        provider.shutdown()


def _parse_plugin_yaml(text: str) -> dict:
    root: dict = {}
    stack: list[tuple[int, dict]] = [(-1, root)]
    for raw in text.splitlines():
        if not raw.strip() or raw.lstrip().startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        key, _, value = raw.strip().partition(":")
        while stack[-1][0] >= indent:
            stack.pop()
        parent = stack[-1][1]
        if value.strip() == "":
            child: dict = {}
            parent[key] = child
            stack.append((indent, child))
        else:
            parent[key] = _plugin_yaml_scalar(value.strip())
    return root


def _plugin_yaml_scalar(value: str):
    if value == '""':
        return ""
    if value.startswith('"') and value.endswith('"'):
        return value[1:-1]
    try:
        return int(value)
    except ValueError:
        return value


def test_plugin_yaml_declares_provider_config_schema() -> None:
    from pathlib import Path

    manifest = _parse_plugin_yaml(
        (Path(__file__).resolve().parents[1] / "plugin.yaml").read_text(
            encoding="utf-8"
        )
    )
    assert manifest["kind"] == "exclusive"
    assert manifest["entrypoint"] == "yui_memory:register"
    assert manifest["config"] == {
        "base_url": {"env": "YUI_MEMORY_URL"},
        "api_key": {"env": "YUI_MEMORY_API_KEY"},
        "timeout_ms": {"env": "YUI_MEMORY_TIMEOUT_MS", "default": 800},
        "timezone": {"env": "YUI_MEMORY_TIMEZONE", "default": "UTC"},
        "system_prompt": {"env": "YUI_MEMORY_SYSTEM_PROMPT", "default": ""},
    }


def test_invalid_timezone_falls_back_to_utc(memory_server) -> None:
    from datetime import datetime, timezone

    fixed_now = datetime(2026, 12, 18, 12, 0, 0, tzinfo=timezone.utc)
    memory_server.set_responder(
        lambda record: {
            "body": {
                "items": [
                    {
                        "title": "Note",
                        "body": "Body",
                        "occurred_at": "2026-12-17T12:00:00Z",
                    }
                ]
            }
        }
    )
    provider = YuiMemoryProvider(
        base_url=memory_server.base_url,
        api_key="secret-key",
        timezone="Mars/Olympus",
        clock=lambda: fixed_now,
    )
    provider.initialize("session-tz")
    try:
        assert provider.prefetch("q") == "## Note [2026-12-17 (1d ago)]\nBody"
    finally:
        provider.shutdown()
