from collections import defaultdict
import math
from typing import Any, Iterable, Sequence
import unicodedata

SKILLS = (
    "extraction",
    "multi_session",
    "temporal",
    "knowledge_update",
    "abstention",
)

DEFAULT_MAX_P95_MS = 1000.0


def _item_text(item: dict[str, Any]) -> str:
    return "\n".join(
        [
            str(item.get("title") or ""),
            str(item.get("body") or ""),
        ]
    )


def _normalize(text: str) -> str:
    return unicodedata.normalize("NFKC", text).casefold()


def score_items(probe: dict[str, Any], items: Sequence[dict[str, Any]]) -> dict[str, bool]:
    """Score one probe against the first top_k recalled items."""
    ranked = list(items)[: probe["top_k"]]
    haystack = _normalize("\n".join(_item_text(item) for item in ranked))
    expected = [_normalize(needle) for needle in probe["expected_substrings"]]
    forbidden = [_normalize(needle) for needle in probe["forbidden_substrings"]]
    stale = any(needle and needle in haystack for needle in forbidden)
    if expected:
        strict = all(needle in haystack for needle in expected) and not stale
        lenient = any(needle in haystack for needle in expected) and not stale
    else:
        strict = not stale
        lenient = not stale
    return {"strict": strict, "lenient": lenient, "stale": stale}


def percentile(values: Sequence[float], p: float) -> float:
    ordered = sorted(float(value) for value in values)
    if not ordered:
        return 0.0
    if len(ordered) == 1:
        return ordered[0]
    rank = (p / 100.0) * (len(ordered) - 1)
    lower = math.floor(rank)
    upper = math.ceil(rank)
    if lower == upper:
        return ordered[lower]
    weight = rank - lower
    return ordered[lower] * (1.0 - weight) + ordered[upper] * weight


def compute_percentiles(latencies_ms: Iterable[float]) -> dict[str, float]:
    values = list(latencies_ms)
    return {
        "p50_ms": percentile(values, 50.0),
        "p95_ms": percentile(values, 95.0),
        "p99_ms": percentile(values, 99.0),
    }


def _ratio(flags: Iterable[bool]) -> float:
    items = list(flags)
    if not items:
        return 0.0
    return sum(1 for flag in items if flag) / len(items)


def _summarize_group(results: Sequence[dict[str, Any]]) -> dict[str, Any]:
    latencies = [float(result["latency_ms"]) for result in results]
    summary: dict[str, Any] = {
        "probes": len(results),
        "strict_recall_at_k": _ratio(result["strict"] for result in results),
        "lenient_recall_at_k": _ratio(result["lenient"] for result in results),
        "stale_fact_violations": sum(
            1 for result in results if result["stale"]
        ),
    }
    summary.update(compute_percentiles(latencies))
    return summary


def aggregate(
    results: Sequence[dict[str, Any]],
    *,
    max_p95_ms: float = DEFAULT_MAX_P95_MS,
) -> dict[str, Any]:
    summary = _summarize_group(results)
    grouped: dict[str, list[dict[str, Any]]] = defaultdict(list)
    for result in results:
        grouped[str(result["skill"])].append(result)
    per_skill = {
        skill: _summarize_group(grouped[skill])
        for skill in sorted(grouped)
    }
    p95_ok = summary["p95_ms"] <= max_p95_ms
    stale_ok = summary["stale_fact_violations"] == 0
    summary["per_skill"] = per_skill
    summary["pass_lines"] = {
        "max_p95_ms": max_p95_ms,
        "p95_ok": p95_ok,
        "stale_fact_violations_ok": stale_ok,
        "passed": p95_ok and stale_ok,
    }
    summary["results"] = list(results)
    return summary
