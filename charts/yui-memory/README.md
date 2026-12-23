# yui-memory Helm chart

Deploys the `yui-memory` server onto k3s or any Kubernetes cluster with a single replica.

The chart enforces a single-writer topology:

- `replicaCount: 1` and `strategy.type: Recreate` (schema-validated).
- Two `ReadWriteOnce` PersistentVolumeClaims: `vault` mounted at `/vault` (canonical Markdown Vault) and `data` mounted at `/data` (disposable SQLite index and runtime state).
- Non-secret configuration lives in the `ConfigMap` (`config.yaml` plus `YUI_MEMORY_*` env vars).
- API keys live only in the `Secret` (`YUI_MEMORY_API_KEYS_JSON`, optional `YUI_MEMORY_EMBED_API_KEY` and `YUI_MEMORY_RERANK_API_KEY`).
- The container runs as UID/GID `65532` with `runAsNonRoot: true`, `readOnlyRootFilesystem: true`, and `allowPrivilegeEscalation: false`.
- Probes hit `/livez` (liveness) and `/readyz` (readiness).

## Install

Provide the API key bindings as JSON in the secret values. Prefer a private values file outside version control over command-line flags:

```bash
helm upgrade --install yui-memory charts/yui-memory \
  --namespace yui-memory --create-namespace \
  -f /path/to/private-values.yaml
```

Example private values fragment:

```yaml
secret:
  apiKeysJson: '[{"key":"<api-key>","character":"alice"}]'
  # Optional provider keys:
  # embedApiKey: "<embed-api-key>"
  # rerankApiKey: "<rerank-api-key>"
```

## Key values

| Key | Default | Description |
|---|---|---|
| `nameOverride` | `""` | Optional chart name override. |
| `fullnameOverride` | `""` | Optional release fullname override. |
| `replicaCount` | `1` | Fixed at `1`; the schema rejects any other value. |
| `strategy.type` | `Recreate` | Fixed at `Recreate`; the schema rejects rolling updates. |
| `image.repository` | `ghcr.io/yw0nam/yui-memory` | Server image repository. |
| `image.tag` | `""` | Server image tag; empty uses the chart `appVersion`. |
| `service.port` | `8090` | Service and container HTTP port. |
| `config.addr` | `":8090"` | Server listen address in the ConfigMap. |
| `config.vaultRoot` | `/vault` | Vault PVC mount path. |
| `config.dataDir` | `/data` | Index PVC mount path. |
| `config.embedBaseUrl` | `""` | Optional OpenAI-compatible embedder base URL (non-secret). |
| `config.embedModel` | `""` | Optional embedder model name (non-secret). |
| `config.embedDim` | `0` | Embedder dimension; `0` disables vector search. |
| `config.rerankBaseUrl` | `""` | Optional Cohere-compatible reranker base URL (non-secret). |
| `config.rerankModel` | `""` | Optional reranker model name (non-secret). |
| `config.remindWindow` | `"24h"` | How far ahead an open `prospective` note is recalled before it is due. |
| `config.prospectiveOverdueGrace` | `"168h"` | How long an overdue open `prospective` note stays in automatic recall. |
| `config.defaultTimezone` | `"UTC"` | IANA timezone for note dates written without an offset. |
| `secret.create` | `true` | Render the chart-managed Secret; set `false` to use an externally managed Secret with the chart fullname. |
| `secret.apiKeysJson` | `""` | Required `YUI_MEMORY_API_KEYS_JSON` binding list when `secret.create` is `true` (Secret only). |
| `secret.embedApiKey` | `""` | Optional `YUI_MEMORY_EMBED_API_KEY` (Secret only). |
| `secret.rerankApiKey` | `""` | Optional `YUI_MEMORY_RERANK_API_KEY` (Secret only). |
| `persistence.vault.size` | `1Gi` | Vault PVC size. |
| `persistence.data.size` | `1Gi` | Data PVC size. |

## Validate

`secret.apiKeysJson` is required when `secret.create` is `true`, so pass a placeholder binding list for lint and template rendering:

```bash
helm lint --strict charts/yui-memory \
  --set-string 'secret.apiKeysJson=[]'
helm template yui-memory charts/yui-memory \
  --set-string 'secret.apiKeysJson=[]'
```
