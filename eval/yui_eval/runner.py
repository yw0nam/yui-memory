import argparse
import json
import os
from pathlib import Path
import re
import sys
import time
from typing import Any, Sequence
import urllib.error
import urllib.parse
import urllib.request

import yaml

from yui_eval import metrics

SEED_CATEGORIES = (
    "core",
    "episodic",
    "semantic",
    "procedural",
    "prospective",
)
ULID_PATTERN = re.compile(r"^[0-9A-HJKMNP-TV-Z]{26}$", re.IGNORECASE)

REQUIRED_PROBE_FIELDS = (
    "id",
    "skill",
    "query",
    "scope",
    "explicit",
    "expected_substrings",
    "forbidden_substrings",
    "top_k",
)


def load_probes(path: str | Path) -> list[dict[str, Any]]:
    raw = yaml.safe_load(Path(path).read_text(encoding="utf-8"))
    if not isinstance(raw, list) or not raw:
        raise ValueError("probe fixture must be a non-empty YAML list")
    probes: list[dict[str, Any]] = []
    seen_ids: set[str] = set()
    for index, entry in enumerate(raw):
        if not isinstance(entry, dict):
            raise ValueError(f"probe at index {index} must be a mapping")
        missing = [field for field in REQUIRED_PROBE_FIELDS if field not in entry]
        if missing:
            raise ValueError(
                f"probe at index {index} missing required fields: {', '.join(missing)}"
            )
        probe_id = entry["id"]
        if not isinstance(probe_id, str) or not probe_id:
            raise ValueError(f"probe at index {index} has invalid id")
        if probe_id in seen_ids:
            raise ValueError(f"duplicate probe id: {probe_id}")
        seen_ids.add(probe_id)
        if entry["skill"] not in metrics.SKILLS:
            raise ValueError(
                f"probe {probe_id} has invalid skill: {entry['skill']!r}"
            )
        if not isinstance(entry["query"], str) or not entry["query"]:
            raise ValueError(f"probe {probe_id} has invalid query")
        if entry["scope"] not in {"private", "group"}:
            raise ValueError(
                f"probe {probe_id} has invalid scope: {entry['scope']!r}"
            )
        if not isinstance(entry["explicit"], bool):
            raise ValueError(f"probe {probe_id} explicit must be a boolean")
        now_value = entry.get("now")
        if now_value is not None and (not isinstance(now_value, str) or not now_value.strip()):
            raise ValueError(f"probe {probe_id} now must be a non-empty ISO string")
        top_k = entry["top_k"]
        if isinstance(top_k, bool) or not isinstance(top_k, int) or top_k <= 0:
            raise ValueError(f"probe {probe_id} top_k must be a positive integer")
        for field in ("expected_substrings", "forbidden_substrings"):
            values = entry[field]
            if not isinstance(values, list) or not all(
                isinstance(value, str) for value in values
            ):
                raise ValueError(
                    f"probe {probe_id} {field} must be a list of strings"
                )
        seed_notes = entry.get("seed_notes", [])
        if seed_notes is None:
            seed_notes = []
        if not isinstance(seed_notes, list) or not all(
            isinstance(note, dict) for note in seed_notes
        ):
            raise ValueError(f"probe {probe_id} seed_notes must be a list of mappings")
        seen_refs: set[str] = set()
        for note_index, note in enumerate(seed_notes):
            if note.get("category") not in SEED_CATEGORIES:
                raise ValueError(
                    f"probe {probe_id} seed note {note_index} has invalid category"
                )
            ref = note.get("ref")
            if ref is not None:
                if not isinstance(ref, str) or not ref:
                    raise ValueError(
                        f"probe {probe_id} seed note {note_index} has invalid ref"
                    )
                if ref in seen_refs:
                    raise ValueError(
                        f"probe {probe_id} has duplicate seed note ref: {ref}"
                    )
            if "supersedes" in note:
                supersedes = note["supersedes"]
                if not isinstance(supersedes, list) or not all(
                    isinstance(target, str) for target in supersedes
                ):
                    raise ValueError(
                        f"probe {probe_id} seed note {note_index} supersedes "
                        "must be a list of strings"
                    )
                for target in supersedes:
                    if target not in seen_refs and not ULID_PATTERN.fullmatch(target):
                        raise ValueError(
                            f"probe {probe_id} seed note {note_index} supersedes "
                            f"unknown target: {target}"
                        )
            if ref is not None:
                seen_refs.add(ref)
        probe = dict(entry)
        probe["seed_notes"] = seed_notes
        probes.append(probe)
    return probes


class EvalClient:
    def __init__(self, base_url: str, api_key: str, timeout: float = 10.0):
        self.base_url = base_url.rstrip("/")
        self.api_key = api_key
        self.timeout = timeout

    def _request(
        self,
        method: str,
        path: str,
        payload: dict[str, Any] | None = None,
    ) -> dict[str, Any]:
        data = (
            json.dumps(payload).encode("utf-8") if payload is not None else None
        )
        request = urllib.request.Request(
            self.base_url + path,
            data=data,
            headers={
                "Content-Type": "application/json",
                "X-API-Key": self.api_key,
            },
            method=method,
        )
        try:
            with urllib.request.urlopen(request, timeout=self.timeout) as response:
                body = response.read().decode("utf-8")
        except urllib.error.HTTPError as exc:
            raise RuntimeError(
                f"{method} {path} failed with HTTP {exc.code}"
            ) from exc
        except (urllib.error.URLError, TimeoutError) as exc:
            raise RuntimeError(f"{method} {path} failed: {exc}") from exc
        return json.loads(body) if body else {}

    def seed_note(self, note: dict[str, Any]) -> dict[str, Any]:
        return self._request("POST", "/v1/notes", note)

    def recall(
        self, query: str, scope: str, explicit: bool, now: str | None = None
    ) -> dict[str, Any]:
        payload: dict[str, Any] = {
            "query": query,
            "scope": scope,
            "explicit": explicit,
        }
        if now:
            payload["now"] = now
        return self._request("POST", "/v1/recall", payload)

    def delete_note(self, note_id: str) -> dict[str, Any]:
        quoted = urllib.parse.quote(str(note_id), safe="")
        return self._request(
            "DELETE", f"/v1/notes/{quoted}?hard_delete=true"
        )


def run_suite(
    probes: Sequence[dict[str, Any]],
    base_url: str,
    api_key: str,
    *,
    max_p95_ms: float = metrics.DEFAULT_MAX_P95_MS,
    timeout: float = 10.0,
) -> dict[str, Any]:
    client = EvalClient(base_url, api_key, timeout=timeout)
    results: list[dict[str, Any]] = []
    for probe in probes:
        refs: dict[str, str] = {}
        created_ids: list[str] = []
        try:
            for raw_note in probe.get("seed_notes", []):
                note = dict(raw_note)
                ref = note.pop("ref", None)
                supersedes = note.get("supersedes")
                if isinstance(supersedes, list):
                    note["supersedes"] = [
                        refs.get(target, target) for target in supersedes
                    ]
                created = client.seed_note(note)
                if "id" in created:
                    created_ids.append(str(created["id"]))
                if ref is not None:
                    if "id" not in created:
                        raise RuntimeError(
                            f"seeding note for ref {ref!r} returned no id"
                        )
                    refs[ref] = str(created["id"])
            started = time.perf_counter()
            response = client.recall(
                probe["query"],
                probe["scope"],
                probe["explicit"],
                now=probe.get("now"),
            )
            latency_ms = (time.perf_counter() - started) * 1000.0
            items = response.get("items") or []
            score = metrics.score_items(probe, items)
            results.append(
                {
                    "id": probe["id"],
                    "skill": probe["skill"],
                    "strict": score["strict"],
                    "lenient": score["lenient"],
                    "stale": score["stale"],
                    "latency_ms": latency_ms,
                }
            )
        finally:
            for note_id in created_ids:
                client.delete_note(note_id)
    return metrics.aggregate(results, max_p95_ms=max_p95_ms)


def _format_summary(summary: dict[str, Any]) -> str:
    lines = [
        f"probes: {summary['probes']}",
        f"strict_recall_at_k: {summary['strict_recall_at_k']:.3f}",
        f"lenient_recall_at_k: {summary['lenient_recall_at_k']:.3f}",
        f"stale_fact_violations: {summary['stale_fact_violations']}",
        f"p50_ms: {summary['p50_ms']:.3f}",
        f"p95_ms: {summary['p95_ms']:.3f}",
        f"p99_ms: {summary['p99_ms']:.3f}",
        "per_skill:",
    ]
    for skill, stats in summary["per_skill"].items():
        lines.append(
            "  "
            f"{skill}: strict={stats['strict_recall_at_k']:.3f} "
            f"lenient={stats['lenient_recall_at_k']:.3f} "
            f"stale={stats['stale_fact_violations']} "
            f"p95={stats['p95_ms']:.3f}ms"
        )
    lines.append(
        "pass_lines: "
        f"passed={summary['pass_lines']['passed']} "
        f"p95_ok={summary['pass_lines']['p95_ok']} "
        f"stale_ok={summary['pass_lines']['stale_fact_violations_ok']}"
    )
    return "\n".join(lines)


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Run yui-memory eval probes")
    parser.add_argument("--fixtures", required=True, help="probe YAML fixture path")
    parser.add_argument(
        "--base-url",
        default=os.environ.get("YUI_MEMORY_BASE_URL", "http://127.0.0.1:8090"),
    )
    parser.add_argument(
        "--api-key",
        default=os.environ.get("YUI_MEMORY_API_KEY", ""),
    )
    parser.add_argument(
        "--max-p95-ms",
        type=float,
        default=metrics.DEFAULT_MAX_P95_MS,
    )
    parser.add_argument("--timeout", type=float, default=10.0)
    parser.add_argument("--json", action="store_true", dest="json_output")
    args = parser.parse_args(argv)
    if not args.api_key or not args.api_key.strip():
        print(
            "error: api key is required (--api-key or YUI_MEMORY_API_KEY)",
            file=sys.stderr,
        )
        return 2
    try:
        probes = load_probes(args.fixtures)
        summary = run_suite(
            probes,
            args.base_url,
            args.api_key,
            max_p95_ms=args.max_p95_ms,
            timeout=args.timeout,
        )
    except (RuntimeError, ValueError, OSError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    if args.json_output:
        print(json.dumps(summary, ensure_ascii=False, indent=2, sort_keys=True))
    else:
        print(_format_summary(summary))
    return 0 if summary["pass_lines"]["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
