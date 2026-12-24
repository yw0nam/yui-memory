# Configuration

Set values in a YAML file, in environment variables, or in both. An environment variable that is not empty wins over the file. The server refuses to start on an unknown YAML key.

## Server

| YAML key | Environment variable | Default | Meaning |
|---|---|---|---|
| `addr` | `YUI_MEMORY_ADDR` | `:8090` | Listen address |
| `vault_root` | `YUI_MEMORY_VAULT_ROOT` | required | Directory that holds one vault per character |
| `data_dir` | `YUI_MEMORY_DATA_DIR` | required | Directory for the index (`index.db`) |
| `api_keys` | `YUI_MEMORY_API_KEYS_JSON` | required | API keys and the character each one opens |

`YUI_MEMORY_CONFIG` holds the path of the YAML file when you do not pass `--config`.

## API keys

Each key opens one character. A character name uses lowercase letters, digits, `_` and `-`, and starts with a letter or digit.

```yaml
api_keys:
  - key: "<alice-api-key>"
    character: alice
  - key: "<bob-api-key>"
    character: bob
    cross_read:
      - character: alice
        allowed_tags: ["shared"]
```

Here `bob` can also read `alice`'s notes that carry the tag `shared`, and cannot change them. Without `allowed_tags`, the tag does not matter. Only notes with the `normal` [recall policy](memory.md#recall-policy) are shared. This includes `core/PINNED.md`, which recall can return, so set `allowed_tags` to limit a rule. Recall includes another character's notes only when the request sets `include_cross_read: true`.

The environment variable takes the same list as JSON and replaces the whole list in the file:

```bash
YUI_MEMORY_API_KEYS_JSON='[{"key":"<api-key>","character":"alice"}]'
```

## Recall

| YAML key | Environment variable | Default | Meaning |
|---|---|---|---|
| `recall.remind_window` | `YUI_MEMORY_REMIND_WINDOW` | `24h` | How long before its due time an open promise starts to appear |
| `recall.prospective_overdue_grace` | `YUI_MEMORY_PROSPECTIVE_OVERDUE_GRACE` | `168h` | How long an overdue open promise keeps appearing |
| `recall.default_timezone` | `YUI_MEMORY_DEFAULT_TIMEZONE` | `UTC` | IANA time zone for dates written without an offset |

Durations accept Go syntax (`36h`, `90m`) or whole days (`7d`).

## Vector search (optional)

Works with any embedding server that has an OpenAI-compatible `/v1/embeddings` route. It is off until you set `embed.base_url` and a `dim` above 0.

| YAML key | Environment variable | Meaning |
|---|---|---|
| `embed.base_url` | `YUI_MEMORY_EMBED_BASE_URL` | Server URL, with or without `/v1` |
| `embed.api_key` | `YUI_MEMORY_EMBED_API_KEY` | API key |
| `embed.model` | `YUI_MEMORY_EMBED_MODEL` | Model name |
| `embed.dim` | `YUI_MEMORY_EMBED_DIM` | Vector size of the model; `0` turns vector search off |

## Reranking (optional)

Works with any server that has a Cohere-compatible `/v1/rerank` route. It is off until you set `rerank.base_url`.

| YAML key | Environment variable | Meaning |
|---|---|---|
| `rerank.base_url` | `YUI_MEMORY_RERANK_BASE_URL` | Server URL, with or without `/v1` |
| `rerank.api_key` | `YUI_MEMORY_RERANK_API_KEY` | API key |
| `rerank.model` | `YUI_MEMORY_RERANK_MODEL` | Model name |

If the embedding or rerank server fails, recall continues without it and marks the response `degraded`.
