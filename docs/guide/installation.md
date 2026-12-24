# Installation

The server needs two directories it can write to: the **vault** (your notes) and the **data directory** (the rebuildable index). Back up the vault.

The quickest start is the `docker run` command in the [README](../../README.md#quick-start). This page covers the other ways.

## Config file

The Compose and source installs below read a `config.yaml` in the current directory:

```yaml
vault_root: ./local-vault
data_dir: ./local-data
api_keys:
  - key: "<api-key>"
    character: alice
```

[Configuration](configuration.md) lists every setting.

## Docker Compose

From a clone of this repository, with `config.yaml` in its root:

```bash
mkdir -p local-vault local-data
YUI_MEMORY_USER="$(id -u):$(id -g)" docker compose up --build
```

Compose builds the image from source and replaces the two paths in `config.yaml` with its own mounts of `./local-vault` and `./local-data`.

**File permissions.** The container runs as uid 65532 by default, which cannot write to directories you own. Pass your own uid, as above, and you can also edit the notes. Create the directories first, because Docker creates a missing one as root.

## Kubernetes

Install the [Helm chart](../../charts/yui-memory/README.md) with a private values file. The chart keeps API keys in a Secret.

## Build from source

Requires Go 1.26 or later:

```bash
make build
./bin/yui-memory serve --config config.yaml
```

## Check that it runs

```bash
curl -s http://127.0.0.1:8090/readyz   # {"status":"ok"}
```

## Commands

| Command | What it does |
|---|---|
| `yui-memory serve` | Starts the server, watches the vault for edits, and runs `dream` when it starts and once a day. This is the default command. |
| `yui-memory reindex` | Rebuilds the index from the vault. `serve` also does this when it starts. |
| `yui-memory dream` | Counts stale and duplicate notes for every character and writes the report to `dreams/YYYY-MM-DD.md`. It changes no other note. |
| `yui-memory --version` | Prints the version. |

`serve`, `reindex` and `dream` accept `--config <path>`, or read the path from `YUI_MEMORY_CONFIG`.
