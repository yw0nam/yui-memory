import copy
import json
import logging
import os
import threading
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone as dt_timezone
from pathlib import Path
from typing import Any, Callable

from .client import DEFAULT_TIMEOUT_MS, YuiMemoryClient, YuiMemoryError
from .formatting import format_recall_items, resolve_timezone
from .schemas import TOOL_SCHEMAS

try:
    from agent.memory_provider import MemoryProvider as _BaseProvider
except ImportError:
    _BaseProvider = object  # type: ignore[assignment,misc]

__all__ = ["YuiMemoryClient", "YuiMemoryError", "YuiMemoryProvider", "register"]

# resolve() finds the skills when an install links the plugin's files one by one.
_SKILLS_DIR = Path(__file__).resolve().parent / "skills"

_EMPTY_STATUS = {
    "ok": False, "items": 0, "total_tokens": 0, "degraded": False,
    "latency_ms": 0, "error": None,
}


def _get_secret(name: str, default: str = "") -> str:
    try:
        from agent.secret_scope import get_secret
    except ImportError:
        get_secret = os.environ.get
    return get_secret(name, default) or default


def _setting(name: str, default: str = "") -> str:
    try:
        return _get_secret(name, default)
    except RuntimeError:
        # Hermes also constructs providers outside a profile scope, where get_secret raises.
        return default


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
        timeout_ms: int | str | None = None,
        system_prompt: str = "",
        timezone: str | None = None,
        clock: Callable[[], datetime] | None = None,
    ):
        resolved_url = base_url or _setting("YUI_MEMORY_URL") or _setting("YUI_MEMORY_BASE_URL")
        if not resolved_url:
            raise ValueError("yui-memory base_url is required")
        self._key_from_scope = api_key is None
        resolved_key = _setting("YUI_MEMORY_API_KEY") if api_key is None else api_key
        if timeout_ms is None:
            timeout_ms = _setting("YUI_MEMORY_TIMEOUT_MS", str(DEFAULT_TIMEOUT_MS))
        resolved_tz = timezone if timezone is not None else _setting("YUI_MEMORY_TIMEZONE", "UTC")
        self._client = YuiMemoryClient(resolved_url, resolved_key, int(timeout_ms))
        self._system_prompt = system_prompt or _setting("YUI_MEMORY_SYSTEM_PROMPT")
        self._tz = resolve_timezone(resolved_tz)
        self._clock = clock or (lambda: datetime.now(dt_timezone.utc))
        self._lock = threading.Lock()
        self._queued_query: str | None = None
        self._queued_data: dict[str, Any] | None = None
        self._cache_generation = 0
        self._executor: ThreadPoolExecutor | None = ThreadPoolExecutor(max_workers=1)
        self._closed = False
        self._status = dict(_EMPTY_STATUS)

    def initialize(self, session_id: str | None = None, **kwargs: Any) -> bool:
        if self._key_from_scope:
            self._client.api_key = _get_secret("YUI_MEMORY_API_KEY")
        with self._lock:
            if self._executor is None:
                self._executor = ThreadPoolExecutor(max_workers=1)
            self._closed = False
        return True

    def system_prompt_block(self) -> str:
        return self._system_prompt

    def _format_recall(self, data: dict[str, Any]) -> str:
        return format_recall_items(data, now=self._clock(), tz=self._tz)

    def _recall(self, query: str) -> tuple[dict[str, Any] | None, str | None]:
        try:
            data = self._client.recall({"query": query})
        except YuiMemoryError as exc:
            return None, exc.code
        except Exception:
            return None, "internal_error"
        return data if isinstance(data, dict) else {}, None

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
            if self._queued_query == query and self._queued_data is not None:
                cached = self._queued_data
                self._queued_query = None
                self._queued_data = None
                return self._format_recall(cached)
        data, error = self._recall(query)
        with self._lock:
            if error is None and data is not None:
                self._record_recall(data)
            else:
                self._record_error(error or "internal_error")
        if error is not None or data is None:
            return ""
        return self._format_recall(data)

    def _queue_worker(self, query: str, generation: int) -> None:
        data, error = self._recall(query)
        with self._lock:
            if error is None and data is not None:
                if generation == self._cache_generation:
                    self._queued_query, self._queued_data = query, data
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
                "cursor": str(cursor) if cursor is not None else datetime.now(dt_timezone.utc).isoformat(),
                "last_turn_id": last_turn_id if last_turn_id is not None else (turn_id or ""),
            }
            self._executor.submit(self._send_watermark, payload)
        return None

    def get_tool_schemas(self) -> list[dict[str, Any]]:
        return copy.deepcopy(TOOL_SCHEMAS)

    def handle_tool_call(self, name: str, arguments: dict[str, Any] | None = None, **kwargs: Any) -> str:
        args = dict(arguments or {})
        try:
            if name == "memory_recall":
                result = self._client.recall(args)
            elif name == "memory_list":
                result = self._client.list_notes(args)
            elif name == "memory_grep":
                query = args.get("query")
                if not isinstance(query, str) or not query.strip():
                    raise ValueError("query must be a non-empty string")
                result = self._client.grep(args)
            elif name == "memory_read":
                result = self._client.read(
                    args.pop("id", None),
                    path=args.pop("path", None),
                    confirm=bool(args.pop("confirm", False)),
                    character=args.pop("character", None),
                    start_line=args.pop("start_line", None),
                    end_line=args.pop("end_line", None),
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
            self._queued_data = None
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
            self._queued_data = None
            executor = self._executor
            self._executor = None
        if executor is not None:
            executor.shutdown(wait=False, cancel_futures=True)
        return None


def _read_hermes_config() -> dict[str, Any]:
    try:
        from hermes_cli.config import cfg_get, load_config
        cfg = cfg_get(load_config(), "memory", "yui_memory")
        if isinstance(cfg, dict):
            return dict(cfg)
    except Exception as exc:
        logging.getLogger(__name__).debug("hermes config lookup skipped: %s", exc)
    return {}


def _register_skills(ctx: Any) -> None:
    register_skill = getattr(ctx, "register_skill", None)
    if register_skill is None:
        return
    for path in sorted(_SKILLS_DIR.glob("*/SKILL.md")):
        header = path.read_text(encoding="utf-8").split("---", 2)[1]
        description = header.split("description:", 1)[1].strip().strip('"')
        register_skill(path.parent.name, path, description=description)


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
        timezone=config.get("timezone"),
    )
    register_fn = getattr(ctx, "register_memory_provider", None) or getattr(ctx, "register_provider", None)
    if register_fn is None:
        raise AttributeError("plugin context has no register_memory_provider")
    register_fn(provider)
    _register_skills(ctx)
    return provider
