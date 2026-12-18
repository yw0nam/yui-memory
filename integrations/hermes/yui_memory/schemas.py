from typing import Any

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


TOOL_SCHEMAS = [
    _tool(
        "memory_recall",
        'Ranked semantic search over long-term memories ("what do I know about X").',
        {
            "query": _STR, "scope": _STR, "explicit": _BOOL, "include_cross_read": _BOOL,
            "max_tokens": _INT, "categories": _STRS, "confirm_ask_first": _STRS,
        },
        ["query"],
    ),
    _tool(
        "memory_list",
        "Browse note paths and metadata without content. Typical flow: memory_list/memory_grep -> memory_read.",
        {
            "category": _STR, "glob": _STR, "status": _STR, "include_invalid": _BOOL,
            "scope": _STR, "sort": _STR, "limit": _INT, "cursor": _STR,
        },
        [],
    ),
    _tool(
        "memory_grep",
        "Exact substring or RE2 regex search across note bodies, returning 1-based line numbers. Searches bodies only.",
        {
            "query": _STR, "regex": _BOOL, "case_sensitive": _BOOL, "category": _STR,
            "glob": _STR, "include_invalid": _BOOL, "scope": _STR,
            "context_lines": _INT, "max_matches": _INT,
        },
        ["query"],
    ),
    _tool(
        "memory_read",
        "Read one memory note by id or path, optionally a 1-based line range, with incoming backlinks. Provide either id or path.",
        {
            "id": _STR, "path": _STR, "start_line": _INT, "end_line": _INT,
            "confirm": _BOOL, "character": _STR,
        },
        [],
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
