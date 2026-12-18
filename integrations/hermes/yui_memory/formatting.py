from __future__ import annotations

import logging
import re
from datetime import datetime, timezone as dt_timezone
from typing import Any
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

_LOGGER = logging.getLogger(__name__)
_CLOSED_STATUSES = frozenset({"completed", "cancelled"})
_ISO_FRAC_RE = re.compile(r"^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})\.(\d+)([+-]\d{2}:\d{2})$")


def resolve_timezone(name: str | None) -> ZoneInfo:
    raw = (name or "").strip()
    if not raw or raw.upper() == "UTC":
        return ZoneInfo("UTC")
    try:
        return ZoneInfo(raw)
    except (ZoneInfoNotFoundError, KeyError, ValueError, OSError):
        _LOGGER.warning("invalid timezone %r; falling back to UTC", raw)
        return ZoneInfo("UTC")


def _parse_iso_aware(raw: Any) -> datetime | None:
    if not isinstance(raw, str):
        return None
    text = raw.strip()
    if not text:
        return None
    if text.endswith("Z") or text.endswith("z"):
        text = text[:-1] + "+00:00"
    match = _ISO_FRAC_RE.match(text)
    if match:
        prefix, frac, offset = match.groups()
        frac_us = (frac + "000000")[:6]
        text = f"{prefix}.{frac_us}{offset}"
    try:
        parsed = datetime.fromisoformat(text)
    except ValueError:
        return None
    if parsed.tzinfo is None or parsed.utcoffset() is None:
        return None
    return parsed.astimezone(dt_timezone.utc)


def _format_duration_unit(abs_seconds: int) -> str:
    if abs_seconds < 3600:
        return f"{abs_seconds // 60}min"
    if abs_seconds < 86400:
        return f"{abs_seconds // 3600}h"
    return f"{abs_seconds // 86400}d"


def _format_date(dt: datetime, tz: ZoneInfo) -> str:
    return dt.astimezone(tz).strftime("%Y-%m-%d")


def _format_occurred(occurred: datetime, now_utc: datetime, tz: ZoneInfo) -> str:
    date_str = _format_date(occurred, tz)
    delta_s = int((now_utc - occurred).total_seconds())
    if delta_s < 0:
        return date_str
    if delta_s < 60:
        return f"{date_str} (just now)"
    return f"{date_str} ({_format_duration_unit(delta_s)} ago)"


def _format_due(due: datetime, status: str, now_utc: datetime, tz: ZoneInfo) -> str:
    date_str = _format_date(due, tz)
    norm_status = status.strip().lower()
    if norm_status in _CLOSED_STATUSES:
        return f"{norm_status}, {date_str}"
    delta_s = int((due - now_utc).total_seconds())
    if abs(delta_s) < 60:
        return f"due {date_str} (due now)"
    if delta_s > 0:
        return f"due {date_str} (in {_format_duration_unit(delta_s)})"
    return f"**overdue {_format_duration_unit(-delta_s)}** (due {date_str})"


def format_recall_items(
    data: dict[str, Any],
    *,
    now: datetime,
    tz: ZoneInfo,
) -> str:
    now_utc = (
        now.astimezone(dt_timezone.utc)
        if now.tzinfo is not None and now.utcoffset() is not None
        else now.replace(tzinfo=dt_timezone.utc)
    )
    parts: list[str] = []
    for item in data.get("items") or []:
        if not isinstance(item, dict):
            continue
        title = str(item.get("title") or "")
        body = str(item.get("body") or "")
        meta_parts: list[str] = []
        occurred = _parse_iso_aware(item.get("occurred_at"))
        if occurred is not None:
            meta_parts.append(_format_occurred(occurred, now_utc, tz))
        due = _parse_iso_aware(item.get("due_at"))
        if due is not None:
            meta_parts.append(
                _format_due(due, str(item.get("status") or ""), now_utc, tz)
            )
        meta = "; ".join(meta_parts)
        if title:
            header = f"## {title} [{meta}]" if meta else f"## {title}"
            parts.append(f"{header}\n{body}" if body else header)
        elif body:
            parts.append(f"[{meta}]\n{body}" if meta else body)
    return "\n\n".join(parts)
