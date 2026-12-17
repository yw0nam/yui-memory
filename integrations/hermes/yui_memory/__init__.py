import copy
import json
import logging
import os
import threading
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from typing import Any

from .client import DEFAULT_TIMEOUT_MS, YuiMemoryClient, YuiMemoryError

try:
    from agent.memory_provider import MemoryProvider as _BaseProvider
except ImportError:
    _BaseProvider = object  # type: ignore[assignment,misc]

__all__ = ["YuiMemoryClient", "YuiMemoryError", "YuiMemoryProvider", "register"]

_STR = {"type": "string"}
_BOOL = {"type": "boolean"}
_INT = {"type": "integer"}
_STRS = {"type": "array", "items": _STR}


def _tool(name: str, description: str, properties: dict[str, Any], required: list[str]) -> dict[str, Any]:
    return {
        "name": name,
        "description": description,
        "parameters": {"type": "object", "properties": properties, "required": required},
    }


_TOOL_SCHEMAS = [
    _tool(
        "memory_recall",
        "Recall relevant long-term memories for the current turn.",
        {
            "query": _STR, "scope": _STR, "explicit": _BOOL, "include_cross_read": _BOOL,
            "max_tokens": _INT, "categories": _STRS, "confirm_ask_first": _STRS,
        },
        ["query"],
    ),
    _tool(
        "memory_read",
        "Read one memory note by id.",
        {"id": _STR, "confirm": _BOOL, "character": _STR},
        ["id"],
    ),
    _tool(
        "memory_write",
        "Create a memory note.",
        {
            "category": _STR, "slug": _STR, "title": _STR, "body": _STR, "tags": _STRS,
            "triggers": _STRS, "supersedes": _STRS, "recall_policy": _STR,
            "occurred_at": _STR, "due_at": _STR, "status": _STR,
            "affect_resolved": _BOOL, "resolution_note": _STR,
        },
        ["category", "title", "body"],
    ),
    _tool(
        "memory_update",
        "Update a memory note.",
        {
            "id": _STR, "mode": _STR, "body": _STR, "title": _STR, "tags": _STRS,
            "triggers": _STRS, "recall_policy": _STR, "status": _STR, "due_at": _STR,
            "affect_resolved": _BOOL, "resolution_note": _STR,
        },
        ["id"],
    ),
    _tool(
        "memory_forget",
        "Forget a memory note (soft invalidation by default).",
        {"id": _STR, "hard_delete": _BOOL},
        ["id"],
    ),
]

_EMPTY_STATUS = {
    "ok": False, "items": 0, "total_tokens": 0, "degraded": False,
    "latency_ms": 0, "error": None,
}


def _require_id(args: dict[str, Any]) -> str:
    note_id = args.pop("id", None)
    if not isinstance(note_id, str) or not note_id.strip():
        raise ValueError("id must be a non-empty string")
    return note_id


class _RecallStatus(dict):
    provider_label = "yui-memory"
    glyph = "\U0001f9e0"

    @property
    def count(self) -> int:
        return int(self.get("items") or 0)


class YuiMemoryProvider(_BaseProvider):
    @property
    def name(self) -> str:
        return "yui_memory"

    def is_available(self) -> bool:
        # No network check by design; configuration errors surface during construction.
        return True

    def __init__(
        self,
        base_url: str | None = None,
        api_key: str | None = None,
        timeout_ms: int | None = None,
        system_prompt: str = "",
    ):
        resolved_url = base_url or os.environ.get("YUI_MEMORY_URL") or os.environ.get("YUI_MEMORY_BASE_URL")
        if not resolved_url:
            raise ValueError("yui-memory base_url is required")
        resolved_key = api_key if api_key is not None else os.environ.get("YUI_MEMORY_API_KEY", "")
        if timeout_ms is None:
            timeout_ms = int(os.environ.get("YUI_MEMORY_TIMEOUT_MS", str(DEFAULT_TIMEOUT_MS)))
        self._client = YuiMemoryClient(resolved_url, resolved_key, timeout_ms)
        self._system_prompt = system_prompt or os.environ.get("YUI_MEMORY_SYSTEM_PROMPT", "")
        self._lock = threading.Lock()
        self._queued_query: str | None = None
        self._queued_text: str | None = None
        self._cache_generation = 0
        self._executor: ThreadPoolExecutor | None = ThreadPoolExecutor(max_workers=1)
        self._closed = False
        self._status = dict(_EMPTY_STATUS)

    def initialize(self, session_id: str | None = None, **kwargs: Any) -> bool:
        with self._lock:
            if self._executor is None:
                self._executor = ThreadPoolExecutor(max_workers=1)
            self._closed = False
        return True

    def system_prompt_block(self) -> str:
        return self._system_prompt

    @staticmethod
    def _format_recall(data: dict[str, Any]) -> str:
        parts = []
        for item in data.get("items") or []:
            if not isinstance(item, dict):
                continue
            title, body = str(item.get("title") or ""), str(item.get("body") or "")
            if title and body:
                parts.append(f"## {title}\n{body}")
            elif title:
                parts.append(f"## {title}")
            elif body:
                parts.append(body)
        return "\n\n".join(parts)

    def _recall(self, query: str) -> tuple[str, dict[str, Any] | None, str | None]:
        try:
            data = self._client.recall({"query": query})
        except YuiMemoryError as exc:
            return "", None, exc.code
        except Exception:
            return "", None, "internal_error"
        return self._format_recall(data), data if isinstance(data, dict) else {}, None

    def _record_recall(self, data: dict[str, Any]) -> None:
        items = data.get("items") if isinstance(data.get("items"), list) else []
        self._status = {
            "ok": True,
            "items": len(items),
            "total_tokens": int(data.get("total_tokens", 0)),
            "degraded": bool(data.get("degraded", False)),
            "latency_ms": int(data.get("latency_ms", 0)),
            "error": None,
        }

    def _record_error(self, code: str) -> None:
        self._status = {**self._status, "ok": False, "error": code}

    def prefetch(self, query: str, **kwargs: Any) -> str:
        with self._lock:
            if self._queued_query == query and self._queued_text is not None:
                text = self._queued_text
                self._queued_query = None
                self._queued_text = None
                return text
        text, data, error = self._recall(query)
        with self._lock:
            if error is None and data is not None:
                self._record_recall(data)
            else:
                self._record_error(error or "internal_error")
        return text

    def _queue_worker(self, query: str, generation: int) -> None:
        text, data, error = self._recall(query)
        with self._lock:
            if error is None and data is not None:
                if generation == self._cache_generation:
                    self._queued_query, self._queued_text = query, text
                self._record_recall(data)
            else:
                self._record_error(error or "internal_error")

    def queue_prefetch(self, query: str, **kwargs: Any) -> None:
        with self._lock:
            if self._closed or self._executor is None:
                return None
            generation = self._cache_generation
            self._executor.submit(self._queue_worker, query, generation)
        return None

    def _send_watermark(self, payload: dict[str, str]) -> None:
        try:
            self._client.put_watermark("hermes", payload)
        except Exception:
            return

    def sync_turn(
        self,
        user_content: str = "",
        assistant_content: str = "",
        *,
        cursor: str | None = None,
        last_turn_id: str | None = None,
        turn_id: str | None = None,
        **kwargs: Any,
    ) -> None:
        with self._lock:
            if self._closed or self._executor is None:
                return None
            payload = {
                "cursor": str(cursor) if cursor is not None else datetime.now(timezone.utc).isoformat(),
                "last_turn_id": last_turn_id if last_turn_id is not None else (turn_id or ""),
            }
            self._executor.submit(self._send_watermark, payload)
        return None

    def get_tool_schemas(self) -> list[dict[str, Any]]:
        return copy.deepcopy(_TOOL_SCHEMAS)

    def handle_tool_call(self, name: str, arguments: dict[str, Any] | None = None, **kwargs: Any) -> str:
        args = dict(arguments or {})
        try:
            if name == "memory_recall":
                result = self._client.recall(args)
            elif name == "memory_read":
                note_id = _require_id(args)
                result = self._client.read(
                    note_id,
                    confirm=bool(args.pop("confirm", False)),
                    character=args.pop("character", None),
                )
            elif name == "memory_write":
                result = self._client.write(args)
            elif name == "memory_update":
                note_id = _require_id(args)
                result = self._client.update(note_id, args)
            elif name == "memory_forget":
                note_id = _require_id(args)
                result = self._client.forget(note_id, hard_delete=bool(args.pop("hard_delete", False)))
            else:
                return json.dumps({"error": {"code": "unknown_tool", "message": f"unknown tool: {name}"}})
        except YuiMemoryError as exc:
            return json.dumps({"error": {"code": exc.code, "message": exc.message}})
        except (KeyError, TypeError, ValueError) as exc:
            return json.dumps({"error": {"code": "invalid_input", "message": str(exc)}})
        return json.dumps(result, ensure_ascii=False)

    def on_session_switch(self, new_session_id: str, *, reset: bool = False, **kwargs: Any) -> None:
        with self._lock:
            self._cache_generation += 1
            self._queued_query = None
            self._queued_text = None
            if reset:
                self._status = dict(_EMPTY_STATUS)

    def recall_status(self) -> dict[str, Any]:
        with self._lock:
            return _RecallStatus(self._status)

    def shutdown(self) -> None:
        with self._lock:
            self._closed = True
            self._cache_generation += 1
            self._queued_query = None
            self._queued_text = None
            executor = self._executor
            self._executor = None
        if executor is not None:
            executor.shutdown(wait=False, cancel_futures=True)
        return None


def _read_hermes_config() -> dict[str, Any]:
    try:
        from hermes_cli.config import cfg_get
        cfg = cfg_get("memory.yui_memory")
        if isinstance(cfg, dict):
            return dict(cfg)
    except Exception as exc:
        logging.getLogger(__name__).debug("hermes config lookup skipped: %s", exc)
    return {}


def register(ctx: Any) -> YuiMemoryProvider:
    config: dict[str, Any] = _read_hermes_config()
    for attr in ("config", "plugin_config", "pluginConfig"):
        value = getattr(ctx, attr, None)
        if isinstance(value, dict):
            config.update(value)
    api_key = config.get("api_key") if "api_key" in config else config.get("apiKey")
    provider = YuiMemoryProvider(
        base_url=config.get("base_url") or config.get("baseUrl"),
        api_key=api_key,
        timeout_ms=config.get("timeout_ms") or config.get("timeoutMs"),
        system_prompt=config.get("system_prompt") or config.get("systemPrompt") or "",
    )
    register_fn = getattr(ctx, "register_memory_provider", None) or getattr(ctx, "register_provider", None)
    if register_fn is None:
        raise AttributeError("plugin context has no register_memory_provider")
    register_fn(provider)
    return provider
