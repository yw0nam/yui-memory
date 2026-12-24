# API and MCP

The plugins use the REST API. Any other agent can use MCP or REST directly.

## Authentication

Send the key in one of these headers. The key decides which character you reach:

```text
X-API-Key: <api-key>
Authorization: Bearer <api-key>
```

`GET /livez` and `GET /readyz` need no key.

## MCP

Point a Streamable HTTP MCP client at `http://127.0.0.1:8090/mcp` with one of the headers above.

| Tool | What it does |
|---|---|
| `memory_recall` | Finds the memories that matter for a question, best first |
| `memory_list` | Lists notes without their text |
| `memory_grep` | Searches note text for an exact string or a regular expression |
| `memory_read` | Reads one note by id or path, with the notes that link to it |
| `memory_write` | Writes a new note |
| `memory_update` | Changes a note |
| `memory_forget` | Takes a note out of recall, or erases it with `hard_delete` |

## REST

| Route | What it does |
|---|---|
| `POST /v1/recall` | Recall |
| `GET /v1/notes` | List notes |
| `POST /v1/notes` | Create a note |
| `GET /v1/notes/{id}` | Read a note by id |
| `GET /v1/notes/by-path` | Read a note by path |
| `PATCH /v1/notes/{id}` | Change a note |
| `DELETE /v1/notes/{id}` | Forget a note; add `?hard_delete=true` to erase it |
| `POST /v1/grep` | Search note text |
| `POST /v1/dream` | Write the stale and duplicate report for the character |
| `POST /v1/index/rebuild` | Rebuild the character's index |
| `GET`, `PUT /v1/watermarks/{source}` | Read or save how far a client has processed the conversation |

The API cannot create, change or delete `core/SOUL.md`. It answers `403` with the code `soul_read_only`.
