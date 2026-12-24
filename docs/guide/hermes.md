# Hermes Agent

The plugin connects a Hermes profile to one character. It recalls memories before each reply and gives the agent seven `memory_*` tools.

## Install

To set up the server, the key and the plugin in one go, give a coding agent the [install skill](../../integrations/hermes/skills/yui-memory-install/SKILL.md). By hand, with a server already running:

From a clone of this repository, copy the plugin into the profile's `plugins/` directory. For the default profile that is `~/.hermes/plugins/`:

```bash
mkdir -p ~/.hermes/plugins/yui_memory
cp -r integrations/hermes/yui_memory/. integrations/hermes/plugin.yaml ~/.hermes/plugins/yui_memory/
```

Then select it in the profile's `config.yaml`, and restart Hermes:

```yaml
memory:
  provider: yui_memory
  yui_memory:
    base_url: "http://127.0.0.1:8090"
    api_key: "<api-key>"
```

A memory provider needs no `plugins.enabled` entry. Hermes allows one external memory provider per profile.

If you customize `platform_toolsets.yui`, keep `hermes-cli` (the default) or include `memory`. Without either, Hermes turns the memory provider off.

## Settings

| Key | Environment variable | Default | Meaning |
|---|---|---|---|
| `base_url` | `YUI_MEMORY_URL` or `YUI_MEMORY_BASE_URL` | required | Server URL |
| `api_key` | `YUI_MEMORY_API_KEY` | empty | Key of the character |
| `timeout_ms` | `YUI_MEMORY_TIMEOUT_MS` | `800` | Request timeout in milliseconds |
| `timezone` | `YUI_MEMORY_TIMEZONE` | `UTC` | Time zone for the dates shown to the agent; an invalid name falls back to `UTC` |
| `system_prompt` | `YUI_MEMORY_SYSTEM_PROMPT` | empty | Extra text for the system prompt |

A value in `config.yaml` wins over the environment variable.

## Skills

The plugin brings two read-only skills. A profile needs no copy of its own.

| Skill | Purpose |
|---|---|
| `yui_memory:memory` | When and how to write, find, correct and erase memories |
| `yui_memory:reflection` | Reviews the YUI conversation since the last run and saves what was missed |

Schedule reflection as a daily Hermes cron job with this prompt:

```text
Load the yui_memory:reflection skill with skill_view and follow it.
```
