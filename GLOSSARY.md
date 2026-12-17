# Glossary

Shared domain terms for `yui-memory`. Use these exact terms in code, APIs, frontmatter, tests, and docs; avoid the listed synonyms.

## Core concepts

| Term | Meaning | Avoid |
|---|---|---|
| **Character** | Isolated companion persona identity (e.g. `alice`, `bob`, `charlie`). Maps 1:1 to a vault directory `<VAULT_ROOT>/<character>/`. | `agent_id`, `bank`, `tenant`, `namespace` |
| **Vault** | The canonical, human-editable Obsidian-compatible Markdown directory for one character (`<VAULT_ROOT>/<character>/`). Single source of truth for memories. | `knowledge_base`, `repo` |
| **Index** | The disposable SQLite sidecar (`<DATA_DIR>/index.db`) holding FTS5, `sqlite-vec` embeddings, wikilink edges, and trigger lookup tables. Always rebuildable from the Vault. | `primary_db`, `store` |
| **Note** | One Markdown file with YAML frontmatter inside a character Vault, identified stably across renames by its ULID `id`. | `chunk`, `record`, `fact` (when referring to the file) |
| **Category** | One of the five cognitive directories (`core`, `episodic`, `semantic`, `procedural`, `prospective`) plus the audit directory `dreams`, derived from the note's directory path. | `lane`, `bucket`, `kind` |
| **Recall** | The read-time pipeline that sanitizes a query, runs deterministic lanes (`PINNED`, `procedural` triggers, due `prospective`), hybrid seeds (`FTS5` + `vec0`), hub-dampened wikilink expansion, optional reranking, `recall_policy` filtering, and token budget packing. | `search` (when referring to the full turn-injection pipeline) |
| **Recall Policy** | Per-note gating level (`normal`, `scoped_implicit`, `scoped_explicit`, `ask_first`) controlling when and how a recalled note may surface. | `reconsider`, `visibility` |
| **Supersede** | Non-destructive update where a new note lists prior note IDs in `supersedes` and atomically stamps `invalid_at` on the prior notes, preserving history as past chapters. | `overwrite`, `replace_in_place` |
| **Soft Invalidation** | Setting `invalid_at` on a note so it drops out of active recall while remaining readable for historical queries. Default delete behavior. | `archive` (when referring to `invalid_at`), `tombstone` |
| **Hard Delete** | Explicit erasure (`hard_delete=true`) removing the Vault file and purging its rows from `index.db` (`secure_delete=ON` + `wal_checkpoint(TRUNCATE)`). | `soft_delete`, `invalidate` |
| **Hub Dampening** | Inverse-degree weighting plus a hard bridge stop-rule preventing high-degree hub nodes (such as `semantic/user.md` or `semantic/relationship.md`) from flooding 2-hop wikilink graph expansion. | `graph_pruning` |
| **Trigger** | A deterministic, CJK-safe substring pattern in `procedural` or `prospective` frontmatter that guarantees surfacing when matched in the sanitized query (Lorebook pattern). | `keyword_rule`, `regex_hook` |
| **Dream** | Offline consolidation pass (`/v1/dream`) advancing character watermarks (`.yui-state.json`), resolving duplicate/stale notes, and writing a human-reviewable summary to `dreams/YYYY-MM-DD.md` (never auto-injected into turn prompts). | `batch_sync`, `compaction` |
| **Cross-Read Policy** | Explicit server configuration granting a character read-only access to allowed notes of another character; cross-read results always carry `source_character` and strip `scoped_*`/`ask_first` notes. | `shared_write`, `federation` |
| **Principal** | Authenticated caller identity derived from `X-API-Key` (or `Authorization: Bearer`), binding the caller to its owning `Character` and `CrossReadPolicy`. | `user`, `role` |

## Vault categories

- `core/SOUL.md`: Immutable Working Self (read-only via API → `403 Forbidden`, human-edited only).
- `core/PINNED.md`: Always-injected compact core summary bounded by a token cap.
- `episodic/YYYY/MM/YYYY-MM-DD_<slug>.md`: Dated autobiographical events with `occurred_at`, optional `affect_pad`, `affect_resolved`, and `resolution_note`.
- `semantic/user.md`, `semantic/relationship.md`, `semantic/entities/<slug>.md`: Single-owner durable facts, user model, relationship chapter, and entity notes with `valid_at`/`invalid_at`/`supersedes`.
- `procedural/<slug>.md`: Behavioral rules, comfort patterns, routines, and deterministic `triggers`.
- `prospective/<slug>.md`: Promises, anniversaries, and future check-ins with `due_at`, `triggers`, and `status` (`open|completed|cancelled|snoozed`).
- `dreams/YYYY-MM-DD.md`: Offline consolidation audit log (excluded from default recall).
