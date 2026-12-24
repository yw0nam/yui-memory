# Hermes Agent

The plugin connects a Hermes profile to one character. It recalls memories before each reply and gives the agent seven `memory_*` tools.

## Install

To set up the server, the key and the plugin in one go, give a coding agent the [install skill](../../integrations/hermes/skills/yui-memory-install/SKILL.md). By hand, with a server already running, install the plugin into the profile:

```bash
hermes -p <profile> plugins install yw0nam/yui-memory/integrations/hermes/yui_memory --force --no-enable
```

Hermes scans every plugin and stops at one finding here, so the command needs `--force`. The finding is the line in the [reflection skill](../../integrations/hermes/yui_memory/skills/reflection/SKILL.md) that says its input is the complete conversation record: the skill reads the YUI conversation on this host and writes notes to your own memory server. Read it before you install. `hermes -p <profile> plugins update yui_memory --force` updates it.

The install replaces a `plugins/yui_memory` folder that you copied by hand, with any edits in it. If that folder is a link to a checkout, remove the link first.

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

Each reflection run leaves a log in the vault, `dreams/reflection-<date>.md`: what it wrote, updated and forgot. A second run on the same day adds a second file. Sensitive notes appear by id only. Schedule reflection as a daily Hermes cron job with this prompt:

```text
Load the yui_memory:reflection skill with skill_view and follow it.
```
