---
name: yui-memory-install
description: "Install, verify or repair yui-memory as the long-term memory of a Hermes profile. Use for a first install, for adding another character, or when a character forgets, recall answers 401, or the memory_* tools are missing."
---

# yui-memory install

Gives one Hermes profile a long-term memory: a yui-memory server on this host, one character in it, and the memory provider plugin in the profile.

Run the steps in order. Each ends with a check; when one fails, stop there and report it. To repair, start at the step the symptom table names. To add a character to a running server, run every step for the new profile.

Replace:

- `$REPO`: absolute path of a clone of `https://github.com/yw0nam/yui-memory`
- `<profile>`: the Hermes profile
- `<character>`: the character's name in lowercase letters, digits, `_` and `-`

The API key goes from the script into two files. Read those files only through the commands below, which keep the key off the screen.

## 1. Bind the character

```bash
python3 $REPO/integrations/hermes/skills/yui-memory-install/scripts/bind.py <character> "$(hermes -p <profile> config env-path)"
```

This writes the character's key to `~/.yui-memory/server.env` and to the profile's `.env`. A character that already has a key keeps it.

When port 8090 is taken, choose another `<port>`, add `--url http://127.0.0.1:<port>` here, and use it in step 2.

**Check:** the output lists `<character>` and the profile's `.env`.

## 2. Run the server

Ask the user first: the container starts again with Docker, and starting it replaces a container named `yui-memory`. Their notes stay in `~/.yui-memory/vault`.

```bash
cd ~/.yui-memory && mkdir -p vault data
docker rm -f yui-memory 2>/dev/null
docker run -d --name yui-memory --restart unless-stopped \
  -p 127.0.0.1:8090:8090 --user "$(id -u):$(id -g)" --env-file server.env \
  -e YUI_MEMORY_VAULT_ROOT=/vault -e YUI_MEMORY_DATA_DIR=/data \
  -v "$PWD/vault:/vault" -v "$PWD/data:/data" \
  ghcr.io/yw0nam/yui-memory:latest
```

**Check:** within ten seconds, the key opens the character's notes:

```bash
E="$(hermes -p <profile> config env-path)"
curl -s -o /dev/null -w '%{http_code}\n' -H "X-API-Key: $(sed -n 's/^YUI_MEMORY_API_KEY=//p' "$E")" "$(sed -n 's/^YUI_MEMORY_URL=//p' "$E")/v1/notes"
```

It prints `200`.

## 3. Install the plugin

```bash
PLUGIN="$(dirname "$(hermes -p <profile> config path)")/plugins/yui_memory"
mkdir -p "$PLUGIN"
cp -r $REPO/integrations/hermes/yui_memory/. $REPO/integrations/hermes/plugin.yaml "$PLUGIN/"
hermes -p <profile> config set memory.provider yui_memory
```

Run the same commands after a `git pull` to update the plugin.

Tell the user why this is a copy: `hermes plugins install` refuses this plugin. Its scanner flags the reflection skill, which sends the API key to the user's own memory server with `curl`. They can read that call in `$REPO/integrations/hermes/yui_memory/skills/reflection/SKILL.md`.

**Check:** `hermes -p <profile> memory status` shows `Provider:  yui_memory`, `installed ✓` and `available ✓`.

## 4. Let the yui platform use it

```bash
hermes -p <profile> config get platform_toolsets.yui
```

When the list exists, it must hold `hermes-cli` or `memory`, or the character has no memory tools in YUI. Add `memory` when both are missing, and `skills` when that is missing, so the character can load the memory skill.

**Check:** the list holds one of the two and `skills`, or the key is not set.

## 5. Restart and remember

Ask the user to restart the profile's gateway, then to tell the character one fact worth keeping, such as a favorite drink.

**Check:** a Markdown note with that fact is in `~/.yui-memory/vault/<character>/`. In a new conversation, the character knows the fact.

## 6. Schedule reflection (optional)

Reflection reviews the day's YUI conversation and saves what live writing missed. It costs one agent run a day. When the user wants it:

```bash
hermes -p <profile> cron create "0 5 * * *" "Load the yui_memory:reflection skill with skill_view and follow it." --name <character>-reflection --deliver local
```

**Check:** `hermes -p <profile> cron list` lists the job.

## Symptoms

| What you see | Step that owns it |
|---|---|
| The check in step 2 prints `000` | 2: the server is not running; read `docker logs yui-memory` |
| It prints `401` | 1, then 2: the container started before the key was added |
| `Permission denied` in the server log | 2: `vault` or `data` belongs to another user |
| `memory status` shows another provider or `not installed` | 3 |
| The character never uses a `memory_*` tool in YUI | 4 |
| New notes appear, and the character still forgets | 5: the gateway still runs the old setup |
