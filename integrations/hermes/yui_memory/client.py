import http.client
import json
import socket
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

DEFAULT_TIMEOUT_MS = 800


class YuiMemoryError(Exception):
    def __init__(self, code: str, message: str):
        super().__init__(message)
        self.code = code
        self.message = message


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _http_error_message(exc: urllib.error.HTTPError) -> str:
    try:
        payload = json.loads(exc.read().decode("utf-8"))
        error = payload.get("error", {})
        return f"{error.get('code', 'error')}: {error.get('message', str(exc))}"
    except Exception:
        return str(exc)


class YuiMemoryClient:
    def __init__(self, base_url: str, api_key: str, timeout_ms: int = DEFAULT_TIMEOUT_MS):
        if not base_url:
            raise ValueError("yui-memory base_url is required")
        parsed = urllib.parse.urlparse(base_url)
        if parsed.scheme not in ("http", "https") or not parsed.netloc:
            raise ValueError("yui-memory base_url must be an http:// or https:// URL")
        self.base_url = base_url.rstrip("/")
        self.api_key = api_key
        self.timeout_ms = timeout_ms
        self._opener = urllib.request.build_opener(_NoRedirectHandler())

    def _request(
        self,
        method: str,
        path: str,
        body: dict[str, Any] | None = None,
        query: list[tuple[str, str]] | None = None,
    ) -> Any:
        url = self.base_url + path
        if query:
            url += "?" + urllib.parse.urlencode(query)
        headers = {"X-API-Key": self.api_key, "Accept": "application/json"}
        data = None
        if body is not None:
            headers["Content-Type"] = "application/json"
            data = json.dumps(body, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        request = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with self._opener.open(request, timeout=self.timeout_ms / 1000.0) as response:
                raw = response.read()
        except urllib.error.HTTPError as exc:
            raise YuiMemoryError(f"http_{exc.code}", _http_error_message(exc)) from exc
        except (TimeoutError, socket.timeout) as exc:
            raise YuiMemoryError("timeout", str(exc)) from exc
        except urllib.error.URLError as exc:
            reason = exc.reason
            if isinstance(reason, (TimeoutError, socket.timeout)):
                raise YuiMemoryError("timeout", str(exc)) from exc
            if isinstance(reason, http.client.HTTPException):
                raise YuiMemoryError("invalid_response", str(exc)) from exc
            raise YuiMemoryError("connection_error", str(exc)) from exc
        except http.client.HTTPException as exc:
            raise YuiMemoryError("invalid_response", str(exc)) from exc
        except OSError as exc:
            raise YuiMemoryError("connection_error", str(exc)) from exc
        if not raw:
            return {}
        try:
            return json.loads(raw.decode("utf-8"))
        except (json.JSONDecodeError, UnicodeDecodeError) as exc:
            raise YuiMemoryError("invalid_response", f"invalid JSON response: {exc}") from exc

    def recall(self, payload: dict[str, Any]) -> Any:
        return self._request("POST", "/v1/recall", payload)

    def list_notes(self, params: dict[str, Any] | None = None) -> Any:
        query: list[tuple[str, str]] = []
        for key, value in (params or {}).items():
            if value is None:
                continue
            if isinstance(value, bool):
                query.append((key, "true" if value else "false"))
            else:
                query.append((key, str(value)))
        return self._request("GET", "/v1/notes", query=query or None)

    def grep(self, payload: dict[str, Any]) -> Any:
        return self._request("POST", "/v1/grep", payload)

    def read(
        self,
        note_id: str | None = None,
        *,
        path: str | None = None,
        confirm: bool = False,
        character: str | None = None,
        start_line: int | None = None,
        end_line: int | None = None,
    ) -> Any:
        has_id = isinstance(note_id, str) and bool(note_id.strip())
        has_path = isinstance(path, str) and bool(path.strip())
        if has_id == has_path:
            raise ValueError("provide exactly one of id or path as a non-empty string")
        query: list[tuple[str, str]] = []
        if has_path:
            query.append(("path", path))
        if confirm:
            query.append(("confirm", "true"))
        if character:
            query.append(("character", character))
        if start_line is not None:
            query.append(("start_line", str(start_line)))
        if end_line is not None:
            query.append(("end_line", str(end_line)))
        if has_path:
            endpoint = "/v1/notes/by-path"
        else:
            endpoint = f"/v1/notes/{urllib.parse.quote(note_id, safe='')}"
        return self._request("GET", endpoint, query=query or None)

    def write(self, payload: dict[str, Any]) -> Any:
        return self._request("POST", "/v1/notes", payload)

    def update(self, note_id: str, payload: dict[str, Any]) -> Any:
        path = f"/v1/notes/{urllib.parse.quote(note_id, safe='')}"
        return self._request("PATCH", path, payload)

    def forget(self, note_id: str, hard_delete: bool = False) -> Any:
        path = f"/v1/notes/{urllib.parse.quote(note_id, safe='')}"
        flag = "true" if hard_delete else "false"
        return self._request("DELETE", path, query=[("hard_delete", flag)])

    def put_watermark(self, source: str, payload: dict[str, Any]) -> Any:
        path = f"/v1/watermarks/{urllib.parse.quote(source, safe='')}"
        return self._request("PUT", path, payload)
