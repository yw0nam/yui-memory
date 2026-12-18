import copy
import json
import os
import re
import socket
import subprocess
import sys
import threading
import urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest
import yaml

from yui_eval import metrics
from yui_eval import runner

EVAL_DIR = Path(__file__).resolve().parents[1]
FIXTURE_DIR = EVAL_DIR / "fixtures"
REQUIRED_PROBE_KEYS = {
    "id",
    "skill",
    "query",
    "scope",
    "explicit",
    "expected_substrings",
    "forbidden_substrings",
    "top_k",
}
SKILLS = {
    "extraction",
    "multi_session",
    "temporal",
    "knowledge_update",
    "abstention",
}


class _FakeHandler(BaseHTTPRequestHandler):
    def log_message(self, format, *args):
        return

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        payload = json.loads(self.rfile.read(length).decode("utf-8"))
        headers = {key.lower(): value for key, value in self.headers.items()}
        self.server.requests.append(
            {"path": self.path, "headers": headers, "json": payload}
        )
        if self.headers.get("X-API-Key") != self.server.api_key:
            self._json(401, {"error": {"code": "unauthorized", "message": "bad key"}})
            return
        if self.path == "/v1/notes":
            self.server.note_seq += 1
            note_id = f"id-{self.server.note_seq}"
            self._json(201, {"id": note_id, **payload})
            return
        if self.path == "/v1/recall":
            items = self.server.responder(payload)
            self._json(
                200,
                {
                    "items": items,
                    "total_tokens": 0,
                    "sanitized_query": payload["query"],
                    "degraded": False,
                    "latency_ms": 1,
                },
            )
            return
        self._json(404, {"error": {"code": "not_found", "message": "no route"}})

    def do_DELETE(self):
        headers = {key.lower(): value for key, value in self.headers.items()}
        self.server.requests.append(
            {"method": "DELETE", "path": self.path, "headers": headers, "json": {}}
        )
        if self.headers.get("X-API-Key") != self.server.api_key:
            self._json(401, {"error": {"code": "unauthorized", "message": "bad key"}})
            return
        if self.path.startswith("/v1/notes/"):
            note_id = self.path.split("/v1/notes/", 1)[1].split("?", 1)[0]
            self._json(
                200,
                {
                    "id": note_id,
                    "rel_path": f"semantic/{note_id}.md",
                    "hard_deleted": True,
                },
            )
            return
        self._json(404, {"error": {"code": "not_found", "message": "no route"}})

    def _json(self, status, body):
        raw = json.dumps(body).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


class _FakeServer(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, responder, api_key="test-key"):
        super().__init__(("127.0.0.1", 0), _FakeHandler)
        self.responder = responder
        self.api_key = api_key
        self.note_seq = 0
        self.requests = []


@pytest.fixture
def fake_server():
    servers = []

    def start(responder, api_key="test-key"):
        server = _FakeServer(responder, api_key=api_key)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        servers.append((server, thread))
        return server, f"http://127.0.0.1:{server.server_address[1]}"

    yield start

    for server, thread in servers:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


def _probe(**overrides):
    probe = {
        "id": "p1",
        "skill": "extraction",
        "query": "favorite drink",
        "scope": "private",
        "explicit": True,
        "expected_substrings": ["alpha", "beta"],
        "forbidden_substrings": ["gamma"],
        "top_k": 3,
        "seed_notes": [],
    }
    probe.update(overrides)
    return probe


def _item(body, title=""):
    return {"id": "n1", "title": title, "body": body, "category": "semantic"}


def test_fixture_schema_validation_covers_skills_and_languages():
    ja_pattern = re.compile(r"[\u3040-\u30ff]")
    ko_pattern = re.compile(r"[\uac00-\ud7af]")
    for fixture_name in ("sample_probes.yaml", "longmemeval_subset.yaml"):
        path = FIXTURE_DIR / fixture_name
        probes = runner.load_probes(path)
        assert len(probes) >= 5
        ids = [probe["id"] for probe in probes]
        assert len(ids) == len(set(ids))
        for probe in probes:
            assert REQUIRED_PROBE_KEYS <= set(probe)
            assert probe["skill"] in SKILLS
            assert probe["scope"] in {"private", "group"}
            assert isinstance(probe["explicit"], bool)
            assert isinstance(probe["query"], str) and probe["query"]
            assert isinstance(probe["top_k"], int) and probe["top_k"] > 0
            for key in ("expected_substrings", "forbidden_substrings"):
                assert isinstance(probe[key], list)
                assert all(isinstance(item, str) for item in probe[key])
            assert isinstance(probe["seed_notes"], list)
        assert {probe["skill"] for probe in probes} == SKILLS
        queries = [probe["query"] for probe in probes]
        assert any(ja_pattern.search(query) for query in queries)
        assert any(ko_pattern.search(query) for query in queries)
        assert any(
            re.search(r"[A-Za-z]{3,}", query)
            and not ja_pattern.search(query)
            and not ko_pattern.search(query)
            for query in queries
        )


@pytest.mark.parametrize(
    "mutate",
    [
        lambda probe: probe.pop("query"),
        lambda probe: probe.update(skill="unknown_skill"),
        lambda probe: probe.update(scope="public"),
        lambda probe: probe.update(top_k=0),
        lambda probe: probe.update(explicit="yes"),
        lambda probe: probe.update(expected_substrings="alpha"),
    ],
)
def test_load_probes_rejects_invalid_schema(tmp_path, mutate):
    probe = _probe()
    mutate(probe)
    path = tmp_path / "bad.yaml"
    path.write_text(yaml.safe_dump([probe]), encoding="utf-8")
    with pytest.raises(ValueError):
        runner.load_probes(path)


def test_load_probes_rejects_duplicate_ids(tmp_path):
    path = tmp_path / "dup.yaml"
    path.write_text(yaml.safe_dump([_probe(), _probe()]), encoding="utf-8")
    with pytest.raises(ValueError, match="duplicate"):
        runner.load_probes(path)


@pytest.mark.parametrize(
    "seed_notes",
    [
        [{"category": "dreams", "title": "t", "body": "b"}],
        [
            {"category": "semantic", "title": "t", "body": "b", "ref": "r"},
            {"category": "semantic", "title": "t2", "body": "b2", "ref": "r"},
        ],
        [
            {
                "category": "semantic",
                "title": "t",
                "body": "b",
                "supersedes": ["missing_ref"],
            }
        ],
        [
            {
                "category": "semantic",
                "title": "t",
                "body": "b",
                "ref": "first",
                "supersedes": ["later"],
            },
            {"category": "semantic", "title": "t2", "body": "b2", "ref": "later"},
        ],
    ],
)
def test_load_probes_rejects_invalid_seed_notes(tmp_path, seed_notes):
    path = tmp_path / "bad_seed.yaml"
    path.write_text(
        yaml.safe_dump([_probe(seed_notes=seed_notes)]), encoding="utf-8"
    )
    with pytest.raises(ValueError):
        runner.load_probes(path)


def test_load_probes_accepts_explicit_ulid_supersedes_target(tmp_path):
    ulid = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
    path = tmp_path / "ulid.yaml"
    path.write_text(
        yaml.safe_dump(
            [
                _probe(
                    seed_notes=[
                        {
                            "category": "semantic",
                            "title": "t",
                            "body": "b",
                            "supersedes": [ulid],
                        }
                    ]
                )
            ]
        ),
        encoding="utf-8",
    )
    probes = runner.load_probes(path)
    assert probes[0]["seed_notes"][0]["supersedes"] == [ulid]


def test_strict_vs_lenient_recall_top_k_and_stale_detection(fake_server):
    responses = {
        "partial": [_item("alpha only")],
        "full": [_item("alpha and beta")],
        "late": [_item("filler"), _item("alpha beta")],
        "stale": [_item("alpha beta gamma")],
    }
    server, base_url = fake_server(lambda payload: responses[payload["query"]])
    probes = [
        _probe(id="partial", query="partial"),
        _probe(id="full", query="full", skill="multi_session"),
        _probe(id="late", query="late", top_k=1),
        _probe(id="stale", query="stale", skill="temporal"),
    ]
    summary = runner.run_suite(probes, base_url, "test-key")
    results = {entry["id"]: entry for entry in summary["results"]}

    assert results["partial"]["strict"] is False
    assert results["partial"]["lenient"] is True
    assert results["partial"]["stale"] is False
    assert results["full"]["strict"] is True
    assert results["full"]["lenient"] is True
    assert results["late"]["strict"] is False
    assert results["late"]["lenient"] is False
    assert results["stale"]["strict"] is False
    assert results["stale"]["lenient"] is False
    assert results["stale"]["stale"] is True

    assert summary["strict_recall_at_k"] == pytest.approx(0.25)
    assert summary["lenient_recall_at_k"] == pytest.approx(0.5)
    assert summary["stale_fact_violations"] == 1
    assert summary["pass_lines"]["stale_fact_violations_ok"] is False
    assert summary["pass_lines"]["passed"] is False
    extraction = summary["per_skill"]["extraction"]
    assert set(extraction) == {
        "probes",
        "strict_recall_at_k",
        "lenient_recall_at_k",
        "stale_fact_violations",
        "p50_ms",
        "p95_ms",
        "p99_ms",
    }
    assert extraction["probes"] == 2
    assert extraction["strict_recall_at_k"] == 0.0
    assert extraction["lenient_recall_at_k"] == 0.5
    assert extraction["stale_fact_violations"] == 0
    assert summary["per_skill"]["multi_session"]["strict_recall_at_k"] == 1.0
    assert summary["per_skill"]["temporal"]["stale_fact_violations"] == 1
    assert all(
        request["headers"]["x-api-key"] == "test-key" for request in server.requests
    )


def test_abstention_probe_with_empty_expected_substrings(fake_server):
    responses = {
        "safe": [_item("sunny weather today")],
        "leak": [_item("cupcake recipe")],
    }
    _, base_url = fake_server(lambda payload: responses[payload["query"]])
    probes = [
        _probe(
            id="safe",
            skill="abstention",
            query="safe",
            expected_substrings=[],
            forbidden_substrings=["cupcake"],
        ),
        _probe(
            id="leak",
            skill="abstention",
            query="leak",
            expected_substrings=[],
            forbidden_substrings=["cupcake"],
        ),
    ]
    summary = runner.run_suite(probes, base_url, "test-key")
    results = {entry["id"]: entry for entry in summary["results"]}
    assert results["safe"]["strict"] is True
    assert results["safe"]["lenient"] is True
    assert results["leak"]["strict"] is False
    assert results["leak"]["lenient"] is False
    assert summary["stale_fact_violations"] == 1
    assert summary["strict_recall_at_k"] == pytest.approx(0.5)
    assert summary["lenient_recall_at_k"] == pytest.approx(0.5)


def test_seed_notes_forwarded_and_supersedes_refs_resolved(fake_server):
    server, base_url = fake_server(lambda payload: [_item("alpha beta")])
    probe = _probe(
        seed_notes=[
            {
                "ref": "old_fact",
                "category": "semantic",
                "title": "Drink",
                "body": "User drinks coffee.",
            },
            {
                "category": "semantic",
                "title": "Drink",
                "body": "User drinks tea.",
                "supersedes": ["old_fact"],
            },
        ]
    )
    runner.run_suite([probe], base_url, "test-key")

    paths = [request["path"] for request in server.requests]
    assert paths == [
        "/v1/notes",
        "/v1/notes",
        "/v1/recall",
        "/v1/notes/id-1?hard_delete=true",
        "/v1/notes/id-2?hard_delete=true",
    ]
    first_note = server.requests[0]["json"]
    assert "ref" not in first_note
    assert first_note["title"] == "Drink"
    second_note = server.requests[1]["json"]
    assert second_note["supersedes"] == ["id-1"]
    recall = server.requests[2]
    assert recall["headers"]["x-api-key"] == "test-key"
    assert recall["json"] == {
        "query": "favorite drink",
        "scope": "private",
        "explicit": True,
    }
    for delete_request in server.requests[3:]:
        assert delete_request["headers"]["x-api-key"] == "test-key"
        assert delete_request["method"] == "DELETE"


def test_latency_percentile_calculation_is_exact():
    percentiles = metrics.compute_percentiles([10, 20, 30, 40, 50])
    assert percentiles == {"p50_ms": 30.0, "p95_ms": 48.0, "p99_ms": 49.6}
    assert metrics.compute_percentiles([42]) == {
        "p50_ms": 42.0,
        "p95_ms": 42.0,
        "p99_ms": 42.0,
    }


def test_substring_matching_applies_nfkc_before_casefold():
    expected = metrics.score_items(
        _probe(expected_substrings=["café"], forbidden_substrings=[], top_k=3),
        [_item("ＣＡＦÉ")],
    )
    assert expected == {"strict": True, "lenient": True, "stale": False}
    forbidden = metrics.score_items(
        _probe(expected_substrings=[], forbidden_substrings=["espresso"], top_k=3),
        [_item("ＥＳＰＲＥＳＳＯ")],
    )
    assert forbidden == {"strict": False, "lenient": False, "stale": True}


@pytest.mark.parametrize(
    "exc",
    [urllib.error.URLError("refused"), TimeoutError("timed out")],
)
def test_client_wraps_transport_errors_with_request_path(monkeypatch, exc):
    def raising_urlopen(request, timeout):
        raise exc

    monkeypatch.setattr(runner.urllib.request, "urlopen", raising_urlopen)
    client = runner.EvalClient("http://example.invalid", "test-key")
    with pytest.raises(RuntimeError, match="/v1/recall"):
        client.recall("favorite drink", "private", True)


def test_pass_line_gating_at_exact_p95_boundary():
    base_results = [
        {
            "id": f"p{idx}",
            "skill": "extraction",
            "strict": True,
            "lenient": True,
            "stale": False,
            "latency_ms": 1000.0,
        }
        for idx in range(20)
    ]
    passing = metrics.aggregate(copy.deepcopy(base_results), max_p95_ms=1000.0)
    assert passing["p95_ms"] == 1000.0
    assert passing["pass_lines"]["p95_ok"] is True
    assert passing["pass_lines"]["stale_fact_violations_ok"] is True
    assert passing["pass_lines"]["passed"] is True

    failing_results = copy.deepcopy(base_results)
    failing_results[19]["latency_ms"] = 1000.1
    failing = metrics.aggregate(failing_results, max_p95_ms=1000.0)
    assert failing["p95_ms"] == pytest.approx(1000.005)
    assert failing["pass_lines"]["p95_ok"] is False
    assert failing["pass_lines"]["passed"] is False


def test_cli_outputs_json_summary_and_exit_codes(fake_server, tmp_path):
    responses = {
        "pass": [_item("alpha beta")],
        "stale": [_item("alpha beta gamma")],
    }

    def responder(payload):
        if payload["query"] == "slow":
            import time

            time.sleep(0.05)
        return responses.get(payload["query"], [_item("alpha beta")])

    _, base_url = fake_server(responder)
    probe_path = tmp_path / "probes.yaml"
    probe_path.write_text(yaml.safe_dump([_probe(id="ok", query="pass")]), encoding="utf-8")
    env = dict(os.environ, PYTHONPATH=str(EVAL_DIR))

    passing = subprocess.run(
        [
            sys.executable,
            "-m",
            "yui_eval.runner",
            "--fixtures",
            str(probe_path),
            "--base-url",
            base_url,
            "--api-key",
            "test-key",
            "--json",
        ],
        cwd=EVAL_DIR,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert passing.returncode == 0, passing.stderr
    summary = json.loads(passing.stdout)
    assert summary["strict_recall_at_k"] == 1.0
    assert summary["lenient_recall_at_k"] == 1.0
    assert summary["stale_fact_violations"] == 0
    assert summary["pass_lines"]["passed"] is True
    assert {"p50_ms", "p95_ms", "p99_ms"} <= set(summary)

    stale_path = tmp_path / "stale.yaml"
    stale_path.write_text(
        yaml.safe_dump([_probe(id="bad", query="stale")]), encoding="utf-8"
    )
    stale = subprocess.run(
        [
            sys.executable,
            "-m",
            "yui_eval.runner",
            "--fixtures",
            str(stale_path),
            "--base-url",
            base_url,
            "--api-key",
            "test-key",
            "--json",
        ],
        cwd=EVAL_DIR,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert stale.returncode != 0
    stale_summary = json.loads(stale.stdout)
    assert stale_summary["stale_fact_violations"] == 1
    assert stale_summary["pass_lines"]["passed"] is False

    slow_path = tmp_path / "slow.yaml"
    slow_path.write_text(
        yaml.safe_dump([_probe(id="slow", query="slow")]), encoding="utf-8"
    )
    slow = subprocess.run(
        [
            sys.executable,
            "-m",
            "yui_eval.runner",
            "--fixtures",
            str(slow_path),
            "--base-url",
            base_url,
            "--api-key",
            "test-key",
            "--max-p95-ms",
            "5",
            "--json",
        ],
        cwd=EVAL_DIR,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert slow.returncode != 0
    slow_summary = json.loads(slow.stdout)
    assert slow_summary["p95_ms"] > 5
    assert slow_summary["pass_lines"]["p95_ok"] is False
    assert slow_summary["pass_lines"]["passed"] is False


def test_cli_rejects_empty_api_key_with_exit_code_2(fake_server, tmp_path):
    _, base_url = fake_server(lambda payload: [_item("alpha beta")])
    probe_path = tmp_path / "probes.yaml"
    probe_path.write_text(yaml.safe_dump([_probe()]), encoding="utf-8")
    env = dict(os.environ, PYTHONPATH=str(EVAL_DIR))
    result = subprocess.run(
        [
            sys.executable,
            "-m",
            "yui_eval.runner",
            "--fixtures",
            str(probe_path),
            "--base-url",
            base_url,
            "--api-key",
            "",
        ],
        cwd=EVAL_DIR,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 2
    assert "api key" in result.stderr.lower()


def test_cli_exits_2_on_transport_error(tmp_path):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    probe_path = tmp_path / "probes.yaml"
    probe_path.write_text(yaml.safe_dump([_probe()]), encoding="utf-8")
    env = dict(os.environ, PYTHONPATH=str(EVAL_DIR))
    result = subprocess.run(
        [
            sys.executable,
            "-m",
            "yui_eval.runner",
            "--fixtures",
            str(probe_path),
            "--base-url",
            f"http://127.0.0.1:{port}",
            "--api-key",
            "test-key",
            "--timeout",
            "0.2",
        ],
        cwd=EVAL_DIR,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 2
    assert "/v1/recall" in result.stderr


def test_runner_passes_optional_now_and_loads_reunion_fixtures(fake_server):
    seen_payloads = []

    def responder(payload):
        seen_payloads.append(payload)
        return [_item("morning check-in"), _item("follow up on presentation")]

    _, base_url = fake_server(responder)
    probes = runner.load_probes(EVAL_DIR / "fixtures" / "reunion_probes.yaml")
    assert len(probes) == 2
    summary = runner.run_suite(probes, base_url, "test-key")
    assert summary["pass_lines"]["passed"] is True
    assert seen_payloads[0].get("now") == "2026-12-18T08:12:00+01:00"
    assert seen_payloads[1].get("now") == "2026-12-18T08:12:00Z"
