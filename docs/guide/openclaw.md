# OpenClaw

The plugin fills OpenClaw's memory slot. It recalls memories before each reply and gives the agent seven `memory_*` tools.

## Install

Build the plugin from a clone of this repository, then install it from that directory:

```bash
cd integrations/openclaw
pnpm install && pnpm run build
openclaw plugins install --link .
```

`--link` uses the directory in place, so keep the clone.

Select the plugin and configure it in `openclaw.json`:

```json5
{
  plugins: {
    slots: { memory: "yui-memory" },
    entries: {
      "yui-memory": {
        enabled: true,
        config: {
          baseUrl: "http://127.0.0.1:8090",
          apiKey: "<api-key>",
        },
      },
    },
  },
}
```

## Settings

| Key | Environment variable | Default | Meaning |
|---|---|---|---|
| `baseUrl` | `YUI_MEMORY_URL` or `YUI_MEMORY_BASE_URL` | required | Server URL |
| `apiKey` | `YUI_MEMORY_API_KEY` | empty | Key used when `apiKeys` has no entry for the agent |
| `apiKeys` | none | none | One key per OpenClaw agent id |
| `timeoutMs` | none | `800` | Request timeout in milliseconds |
| `timezone` | `YUI_MEMORY_TIMEZONE` | `UTC` | Time zone for the dates shown to the agent; an invalid name falls back to `UTC` |

A value in the plugin config wins over the environment variable.

## Several characters on one gateway

Give each OpenClaw agent the key of its own character:

```json5
apiKeys: {
  alice: "<alice-api-key>",
  bob: "<bob-api-key>",
}
```

If you also set `apiKey`, every agent that is not in `apiKeys` uses that character's memories. Leave it out to keep the characters apart.

## Minimal tool profile

With OpenClaw's `minimal` tool profile, allow the tools by name:

```json5
tools: {
  alsoAllow: [
    "memory_recall", "memory_list", "memory_grep", "memory_read",
    "memory_write", "memory_update", "memory_forget",
  ],
}
```
