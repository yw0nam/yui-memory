# yui-memory

Backend-agnostic, Obsidian-compatible companion long-term memory server written in Go for YUI backend agents (Hermes Agent and OpenClaw).

## Architecture

- **Canonical Store**: Per-character Obsidian-compatible Markdown Vault (`<VAULT_ROOT>/<character>/`) organized into five cognitive categories (`core`, `episodic`, `semantic`, `procedural`, `prospective`) plus offline consolidation audit notes (`dreams/`).
- **Disposable Index**: Rebuildable SQLite sidecar (`<DATA_DIR>/index.db`) with `FTS5` (`trigram` tokenizer for CJK+Latin), `modernc.org/sqlite/vec` (zero-CGO vector search), hub-dampened `[[wikilink]]` graph expansion, and deterministic trigger matching.
- **Interfaces**: HTTP REST (`/v1/*`), Streamable HTTP MCP (`/mcp`, 7 tools: `memory_recall`, `memory_list`, `memory_grep`, `memory_read`, `memory_write`, `memory_update`, `memory_forget`), thin Hermes (`integrations/hermes/`) and OpenClaw (`integrations/openclaw/`) plugins, Docker & k3s Helm chart (`charts/yui-memory/`).

## Quickstart

### 1. Run the server

Build and start the binary (Go 1.26+):

```bash
make build
./bin/yui-memory serve --config config.yaml
```

`serve` is the default command and runs the HTTP REST API, Streamable HTTP MCP endpoint, startup index rebuild, and Vault watcher. `reindex` rebuilds the SQLite Index from the Vault, and `dream` runs offline consolidation for every configured Character. Every command accepts `--config <path>` (or `YUI_MEMORY_CONFIG`).

Minimal `config.yaml`:

```yaml
addr: ":8090"
vault_root: /var/lib/yui-memory/vault
data_dir: /var/lib/yui-memory/data
api_keys:
  - key: "<api-key>"
    character: alice
```

- Each `api_keys` entry binds one key to one Character; the optional `cross_read` list grants read-only cross-Character access (`character` plus optional `allowed_tags`).
- Optional `embed` (`base_url`, `api_key`, `model`, `dim`; `dim: 0` disables vector search), `rerank` (`base_url`, `api_key`, `model`), and `recall` (`remind_window`, default `24h`; `prospective_overdue_grace`, default `168h`; `default_timezone`, default `UTC`) blocks.
- Environment overrides: `YUI_MEMORY_ADDR`, `YUI_MEMORY_VAULT_ROOT`, `YUI_MEMORY_DATA_DIR`, `YUI_MEMORY_API_KEYS_JSON`, `YUI_MEMORY_EMBED_BASE_URL`, `YUI_MEMORY_EMBED_API_KEY`, `YUI_MEMORY_EMBED_MODEL`, `YUI_MEMORY_EMBED_DIM`, `YUI_MEMORY_RERANK_BASE_URL`, `YUI_MEMORY_RERANK_API_KEY`, `YUI_MEMORY_RERANK_MODEL`, `YUI_MEMORY_REMIND_WINDOW`, `YUI_MEMORY_PROSPECTIVE_OVERDUE_GRACE`, and `YUI_MEMORY_DEFAULT_TIMEZONE`.

Check readiness (unauthenticated):

```bash
curl -s http://127.0.0.1:8090/readyz   # {"status":"ok"}
```

`GET /livez` returns the same body. Every `/v1/*` route and `/mcp` require `X-API-Key: <api-key>` or `Authorization: Bearer <api-key>`.

The backend agent profile owns the Character's `core/SOUL.md`; API attempts to create, update, or delete it return `403 soul_read_only`, and it is excluded from recall indexing. `core/PINNED.md` holds compact always-recalled facts.

Docker:

Save the `config.yaml` above in the current directory first. The container needs to write only to `/vault` and `/data`. It runs as uid 65532 by default, which cannot write to directories you own, so pass your own uid; the notes then stay editable in Obsidian. Create the directories first, because Docker creates a missing one as root.

- Compose builds the image and mounts `./config.yaml`, `./local-vault` and `./local-data`:

  ```bash
  mkdir -p local-vault local-data
  YUI_MEMORY_USER="$(id -u):$(id -g)" docker compose up --build
  ```

- Or run the image of the latest release. The two variables point the `config.yaml` above at the mounted directories:

  ```bash
  mkdir -p local-vault local-data
  docker run --rm -p 127.0.0.1:8090:8090 --user "$(id -u):$(id -g)" \
    -e YUI_MEMORY_VAULT_ROOT=/vault -e YUI_MEMORY_DATA_DIR=/data \
    -v "$PWD/local-vault:/vault" -v "$PWD/local-data:/data" \
    -v "$PWD/config.yaml:/etc/yui-memory/config.yaml:ro" \
    ghcr.io/yw0nam/yui-memory:latest --config /etc/yui-memory/config.yaml
  ```

Kubernetes / k3s: install the chart in [`charts/yui-memory/`](charts/yui-memory/README.md) with a private values file; API keys come from the chart-managed Secret.

### 2. Connect Hermes Agent (`integrations/hermes/`)

Copy the plugin into the profile's `plugins/` directory (`~/.hermes/plugins/` for the default profile):

```bash
mkdir -p ~/.hermes/plugins/yui_memory
cp -r integrations/hermes/yui_memory/. integrations/hermes/plugin.yaml ~/.hermes/plugins/yui_memory/
```

Select it as `memory.provider` and configure `memory.yui_memory`. A memory provider needs no `plugins.enabled` entry:

```yaml
memory:
  provider: yui_memory
  yui_memory:
    base_url: "http://127.0.0.1:8090"
    api_key: "<api-key>"
    timeout_ms: 800
    timezone: "UTC"
```

`timeout_ms` defaults to `800`; `timezone` defaults to `UTC` and invalid names fall back to `UTC`. The provider also reads `YUI_MEMORY_URL` (or `YUI_MEMORY_BASE_URL`), `YUI_MEMORY_API_KEY`, `YUI_MEMORY_TIMEOUT_MS`, `YUI_MEMORY_TIMEZONE`, and optional `YUI_MEMORY_SYSTEM_PROMPT`.

Hermes permits one external `MemoryProvider` per profile. When customizing `platform_toolsets.yui`, keep `hermes-cli` (the default) or include `memory` so the memory provider stays enabled.

The plugin ships two read-only skills, so profiles need no copy of their own:

- `yui_memory:memory`: when and how the agent writes, finds, corrects and erases memories.
- `yui_memory:reflection`: a review of the YUI conversation since the last run. Schedule it as a daily Hermes cron job with the prompt `Load the yui_memory:reflection skill with skill_view and follow it.`

### 3. Connect OpenClaw (`integrations/openclaw/`)

Build the plugin locally first (`dist/` is not checked in), then install it:

```bash
cd integrations/openclaw
pnpm install && pnpm run build
```

After installing the plugin, select it as the memory slot and configure it under the `yui-memory` plugin config:

```yaml
plugins:
  slots:
    memory: "yui-memory"
```

```yaml
baseUrl: "http://127.0.0.1:8090"
apiKey: "<api-key>"
timeoutMs: 800
timezone: "UTC"
```

For a multi-character gateway, use a per-agent `apiKeys` map instead of one `apiKey`:

```yaml
apiKeys:
  alice: "<alice-api-key>"
  bob: "<bob-api-key>"
```

The plugin also accepts `YUI_MEMORY_URL` (or `YUI_MEMORY_BASE_URL`), `YUI_MEMORY_API_KEY`, and `YUI_MEMORY_TIMEZONE` environment fallbacks. `timeoutMs` defaults to `800`; `timezone` defaults to `UTC`.

When using OpenClaw's `minimal` tool profile, append the seven yui-memory tools to `tools.alsoAllow`:

```yaml
tools:
  alsoAllow:
    - memory_recall
    - memory_list
    - memory_grep
    - memory_read
    - memory_write
    - memory_update
    - memory_forget
```

### 4. Connect any MCP client (`/mcp`)

Point a Streamable HTTP MCP client at `http://127.0.0.1:8090/mcp` and send `X-API-Key: <api-key>` or `Authorization: Bearer <api-key>`. The server exposes seven tools: `memory_recall`, `memory_list`, `memory_grep`, `memory_read`, `memory_write`, `memory_update`, and `memory_forget`.

## License

MIT. See [`LICENSE`](LICENSE).

## Documentation

- Engineering rules and layout: [`AGENTS.md`](AGENTS.md), [`CONTRIBUTING.md`](CONTRIBUTING.md)
- Domain vocabulary: [`GLOSSARY.md`](GLOSSARY.md)
- Architectural decisions: [`docs/adr/`](docs/adr/)
- Testing rules and confirmed seams: [`docs/agent-guide/testing.md`](docs/agent-guide/testing.md)
