<h1 align="center">yui-memory</h1>

<p align="center">
  <strong>Long-term memory for AI companions, kept as Markdown you can open in Obsidian.</strong>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#connect-your-agent">Connect your agent</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="https://github.com/yw0nam/yui-memory/releases">Releases</a> ·
  <a href="LICENSE">MIT</a>
</p>

yui-memory remembers what a companion character and its user share: events, preferences, promises and habits. Before each reply, the agent plugin asks the server for the memories that matter and adds them to the prompt. It works with Hermes Agent, OpenClaw and any MCP client.

| | |
|---|---|
| **Your files, your memories** | Every memory is a Markdown note in a folder per character. Read, edit or delete it in Obsidian; the server picks up the change. |
| **Recall that fits the moment** | Keyword search for Korean, Japanese, Chinese and English, links between notes, trigger words, and promises that come due. Vector search and reranking are optional. |
| **Facts can change** | A new note supersedes the old one. The old fact leaves recall but stays readable as history. |
| **One character, one vault** | An API key opens one character's memories. Reading another character's notes needs an explicit rule. |
| **Small to run** | One Go binary and SQLite. The index can be rebuilt from the notes at any time. |

## Quick start

Run the server with Docker. It stores notes in `./local-vault`:

```bash
mkdir -p local-vault local-data
docker run --rm -p 127.0.0.1:8090:8090 --user "$(id -u):$(id -g)" \
  -e YUI_MEMORY_VAULT_ROOT=/vault -e YUI_MEMORY_DATA_DIR=/data \
  -e YUI_MEMORY_API_KEYS_JSON='[{"key":"<api-key>","character":"alice"}]' \
  -v "$PWD/local-vault:/vault" -v "$PWD/local-data:/data" \
  ghcr.io/yw0nam/yui-memory:latest
```

In another terminal, save a memory and recall it:

```bash
curl -s http://127.0.0.1:8090/v1/notes \
  -H 'X-API-Key: <api-key>' -H 'Content-Type: application/json' \
  -d '{"category":"semantic","title":"Favorite tea","body":"Bob likes green tea."}'

curl -s http://127.0.0.1:8090/v1/recall \
  -H 'X-API-Key: <api-key>' -H 'Content-Type: application/json' \
  -d '{"query":"green tea"}'
```

Replace `<api-key>` with a long random string of your own. For Docker Compose, Kubernetes or a build from source, see [Installation](docs/guide/installation.md).

## Connect your agent

| Agent | How it connects | Guide |
|---|---|---|
| Hermes Agent | Memory provider plugin and two skills | [Hermes Agent](docs/guide/hermes.md) |
| OpenClaw | Memory slot plugin | [OpenClaw](docs/guide/openclaw.md) |
| Any MCP client | Streamable HTTP at `/mcp` | [API and MCP](docs/guide/api.md) |

If the memory server is slow or down, both plugins skip recall and the agent still replies.

## Documentation

| Guide | What it covers |
|---|---|
| [Installation](docs/guide/installation.md) | Docker, Compose, Kubernetes, build from source, commands |
| [Configuration](docs/guide/configuration.md) | Every setting, its environment variable and its default |
| [How memory works](docs/guide/memory.md) | The vault, the note categories, recall, changing and deleting memories |
| [Hermes Agent](docs/guide/hermes.md) | Plugin install, settings, skills, daily reflection |
| [OpenClaw](docs/guide/openclaw.md) | Plugin build and install, one key per agent |
| [API and MCP](docs/guide/api.md) | Authentication, REST routes, MCP tools |
| [Glossary](GLOSSARY.md) | The exact meaning of each term |
| [Architecture decisions](docs/adr/) | Why it is built this way |

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before you open a pull request. Report security problems privately, as [SECURITY.md](.github/SECURITY.md) describes.

## License

MIT. See [LICENSE](LICENSE).
