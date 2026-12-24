from typing import Any


def _str(description: str) -> dict[str, Any]:
    return {"type": "string", "description": description}


def _bool(description: str) -> dict[str, Any]:
    return {"type": "boolean", "description": description}


def _int(description: str) -> dict[str, Any]:
    return {"type": "integer", "description": description}


def _strs(description: str) -> dict[str, Any]:
    return {"type": "array", "items": {"type": "string"}, "description": description}


def _tool(name: str, description: str, properties: dict[str, Any], required: list[str]) -> dict[str, Any]:
    return {
        "name": name,
        "description": description,
        "parameters": {"type": "object", "properties": properties, "required": required},
    }


TOOL_SCHEMAS = [
    _tool(
        "memory_recall",
        "Recall what long-term memory holds about a subject, best match first. Use it before answering from memory, and before memory_write to find a note that already holds the subject.",
        {
            "query": _str("The subject in natural language, with the names and words the note would use."),
            "scope": _str("private when you talk with the user alone, group when others are present. When omitted, notes with a scoped recall_policy stay hidden."),
            "explicit": _bool("true when the user asks about the subject directly. With scope private, this also finds scoped_explicit notes."),
            "include_cross_read": _bool("true to add notes that other characters share with you."),
            "max_tokens": _int("Token budget for the returned notes. Default 1200."),
            "categories": _strs("Only these categories: core, episodic, semantic, procedural, prospective. Default: all of them."),
            "confirm_ask_first": _strs("Ids of redacted results to open. Ask the user first and pass the ids they agreed to."),
        },
        ["query"],
    ),
    _tool(
        "memory_list",
        "Browse notes by category, path or status, such as every open promise. Returns paths and metadata; memory_read gives the text.",
        {
            "category": _str("One category: core, episodic, semantic, procedural, prospective or dreams. Default: all but dreams."),
            "glob": _str("Path pattern such as episodic/2026/**. A pattern without a slash matches the file name."),
            "status": _str("Only notes with this status: open, completed, cancelled or snoozed."),
            "include_invalid": _bool("true to include superseded and forgotten notes."),
            "scope": _str("private (default), or group to leave out scoped and ask_first notes."),
            "sort": _str("updated_desc (default), path_asc or occurred_desc."),
            "limit": _int("Notes per page. Default 50, at most 100."),
            "cursor": _str("next_cursor from the previous page. Keep the same sort."),
        },
        [],
    ),
    _tool(
        "memory_grep",
        "Find exact words in the text of notes, such as a name or a quoted promise. Returns paths and line numbers for memory_read. To search by meaning, use memory_recall.",
        {
            "query": _str("The text to find, or a pattern when regex is true."),
            "regex": _bool("true to treat query as an RE2 regular expression."),
            "case_sensitive": _bool("Default false."),
            "category": _str("One category: core, episodic, semantic, procedural, prospective or dreams. Default: all but dreams."),
            "glob": _str("Path pattern such as episodic/2026/**. A pattern without a slash matches the file name."),
            "include_invalid": _bool("true to include superseded and forgotten notes."),
            "scope": _str("private (default), or group to leave out scoped notes. ask_first notes are never searched."),
            "context_lines": _int("Lines to show around each match, 0 to 3. Default 0."),
            "max_matches": _int("Default 20, at most 100."),
        },
        ["query"],
    ),
    _tool(
        "memory_read",
        "Read one note in full, with the notes that link to it. Pass exactly one of id or path, taken from a recall, list or grep result.",
        {
            "id": _str("Note id."),
            "path": _str("Note path, such as semantic/user.md."),
            "start_line": _int("First line to return, counted from 1."),
            "end_line": _int("Last line to return, inclusive. Default: 400 lines from start_line."),
            "confirm": _bool("true once the user agrees to open an ask_first note. Until then its text comes back empty."),
            "character": _str("Another character who shares notes with you. Default: your own notes."),
        },
        [],
    ),
    _tool(
        "memory_write",
        "Save one new memory as its own note. Recall the subject first. When a known fact has changed, pass the old note's id in supersedes, and the old note stays as history. When the fact is the same and only its wording or status changes, use memory_update. The memory is saved once the result has an id.",
        {
            "category": _str("episodic: a dated moment. semantic: a lasting fact, preference, person or relationship. procedural: a rule, routine or way to comfort. prospective: a promise, anniversary or follow-up."),
            "slug": _str("File name. Leave it out to name the file after the title; a slug already in use returns a conflict."),
            "title": _str("Short title that names the subject."),
            "body": _str("One fact in one to three sentences that stand alone: names, absolute dates, in the language you speak with the user."),
            "tags": _strs("Labels for the note."),
            "triggers": _strs("For procedural and prospective notes: words that bring the note up when a message contains one."),
            "supersedes": _strs("Ids of the notes this one replaces."),
            "recall_policy": _str("normal (default); scoped_implicit: private talk only; scoped_explicit: private talk, and only when asked about directly; ask_first: the text stays hidden until the user agrees."),
            "occurred_at": _str("For episodic notes: when it happened. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00."),
            "due_at": _str("For prospective notes: when it is due. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00."),
            "status": _str("For prospective notes: open (default), completed, cancelled or snoozed."),
            "affect_resolved": _bool("For episodic notes: whether the feelings of the moment are settled."),
            "resolution_note": _str("How those feelings were settled."),
        },
        ["category", "title", "body"],
    ),
    _tool(
        "memory_update",
        "Edit a note in place: better wording, or a new status when a promise is kept or cancelled. The previous text is lost, so when the fact itself changed, use memory_write with supersedes.",
        {
            "id": _str("Note id."),
            "mode": _str("replace (default) puts body in place of the text; append adds body at the end."),
            "body": _str("New text."),
            "title": _str("New title."),
            "tags": _strs("New list of tags; replaces the old list."),
            "triggers": _strs("New list of trigger words; replaces the old list."),
            "recall_policy": _str("Omit to keep the current one. normal; scoped_implicit: private talk only; scoped_explicit: private talk, and only when asked about directly; ask_first: the text stays hidden until the user agrees."),
            "status": _str("open, completed, cancelled or snoozed."),
            "due_at": _str("New due time. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00."),
            "affect_resolved": _bool("Whether the feelings of the moment are settled."),
            "resolution_note": _str("How those feelings were settled."),
        },
        ["id"],
    ),
    _tool(
        "memory_forget",
        "Take a memory that was never true out of recall; its file stays. When a fact has changed, use memory_write with supersedes.",
        {
            "id": _str("Note id."),
            "hard_delete": _bool("true erases the file for good. Set it only when the user asks to erase the memory."),
        },
        ["id"],
    ),
]
