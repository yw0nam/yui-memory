# yui-memory

Backend-agnostic, Obsidian-compatible companion long-term memory server written in Go for YUI backend agents (Hermes Agent and OpenClaw).

## Architecture

- **Canonical Store**: Per-character Obsidian-compatible Markdown Vault (`<VAULT_ROOT>/<character>/`) organized into five cognitive categories (`core`, `episodic`, `semantic`, `procedural`, `prospective`) plus offline consolidation audit notes (`dreams/`).
- **Disposable Index**: Rebuildable SQLite sidecar (`<DATA_DIR>/index.db`) with `FTS5` (`trigram` tokenizer for CJK+Latin), `modernc.org/sqlite/vec` (zero-CGO vector search), hub-dampened `[[wikilink]]` graph expansion, and deterministic trigger matching.
- **Interfaces**: HTTP REST (`/v1/*`), Streamable HTTP MCP (`/mcp`, 5 tools), thin Hermes (`integrations/hermes/`) and OpenClaw (`integrations/openclaw/`) plugins, Docker & k3s Helm chart (`charts/yui-memory/`).

## Documentation

- Engineering rules and layout: [`AGENTS.md`](AGENTS.md), [`CONTRIBUTING.md`](CONTRIBUTING.md)
- Domain vocabulary: [`GLOSSARY.md`](GLOSSARY.md)
- Architectural decisions: [`docs/adr/`](docs/adr/)
- Testing rules and confirmed seams: [`docs/agent-guide/testing.md`](docs/agent-guide/testing.md)
