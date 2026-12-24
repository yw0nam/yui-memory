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
- `<port>`: the server's port on this host, `8090` unless it is taken

The API key goes from the script into two files. Read those files only through the commands below, which keep the key off the screen.

## 1. Look for a running server

```bash
docker container inspect yui-memory --format '{{range .Mounts}}{{.Source}} {{end}}'
curl -s -m 3 http://127.0.0.1:<port>/readyz
```

| Result | Do |
|---|---|
| No container, and no answer from the port | Continue with step 2. |
| The container mounts `~/.yui-memory/vault` | This skill installed it. Continue with step 2. |
| `{"status":"ok"}` from any other server | The user runs it another way (Compose, Helm, a binary). Leave it alone: ask the user to add a key for `<character>` to its settings and to put `YUI_MEMORY_URL` and `YUI_MEMORY_API_KEY` in the profile's `.env`. Then run the check of step 3 and go on with step 4. |
| A container with other mounts, or another program on the port | Report it and ask the user. |

**Check:** you know which row applies.

## 2. Bind the character

```bash
python3 "$REPO/integrations/hermes/skills/yui-memory-install/scripts/bind.py" <character> "$(hermes -p <profile> config env-path)" --url http://127.0.0.1:<port>
```

This writes the character's key to `~/.yui-memory/server.env` and to the profile's `.env`. A character that already has a key keeps it.

**Check:** the output lists `<character>` and the profile's `.env`.

## 3. Run the server

Ask the user first: the container starts again with Docker, and starting it replaces a container named `yui-memory`. Their notes stay in `~/.yui-memory/vault`.

```bash
cd ~/.yui-memory && mkdir -p vault data
docker rm -f yui-memory 2>/dev/null
docker run -d --name yui-memory --restart unless-stopped \
  -p 127.0.0.1:<port>:8090 --user "$(id -u):$(id -g)" --env-file server.env \
  -e YUI_MEMORY_VAULT_ROOT=/vault -e YUI_MEMORY_DATA_DIR=/data \
  -v "$PWD/vault:/vault" -v "$PWD/data:/data" \
  ghcr.io/yw0nam/yui-memory:latest
```

**Check:** the key opens the character's notes:

```bash
E="$(hermes -p <profile> config env-path)"
for i in $(seq 10); do
  code="$(curl -s -o /dev/null -w '%{http_code}' -H "X-API-Key: $(sed -n 's/^YUI_MEMORY_API_KEY=//p' "$E")" "$(sed -n 's/^YUI_MEMORY_URL=//p' "$E")/v1/notes")"
  [ "$code" = 200 ] && break; sleep 1
done; echo "$code"
```

It prints `200`.

## 4. Install the plugin

Run the scan. When Hermes asks to confirm the finding, decline for now:

```bash
hermes -p <profile> plugins install yw0nam/yui-memory/integrations/hermes/yui_memory --no-enable
```

One finding is expected: the line in the reflection skill that says its input is the complete conversation record. That skill reads the YUI conversation on this host and writes notes to the user's own memory server. Show the user the scan and where to read the skill, `$REPO/integrations/hermes/yui_memory/skills/reflection/SKILL.md`. On any other finding, stop.

After the user agrees (this replaces a `plugins/yui_memory` folder copied by hand, with any edits in it):

```bash
hermes -p <profile> plugins install yw0nam/yui-memory/integrations/hermes/yui_memory --no-enable --force
hermes -p <profile> config set memory.provider yui_memory
```

`hermes -p <profile> plugins update yui_memory --force` updates the plugin later.

**Check:** `hermes -p <profile> memory status` shows `Provider:  yui_memory`, `installed ✓` and `available ✓`, and lists no `base_url` or `api_key`. Those come from an older setup and win over the `.env`: remove each with `hermes -p <profile> config unset memory.yui_memory.<key>`.

## 5. Let the yui platform use it

```bash
hermes -p <profile> config get platform_toolsets.yui
```

When the list exists, it must hold `hermes-cli` or `memory`, or the character has no memory tools in YUI. Add `memory` when both are missing, and `skills` when that is missing, so the character can load the memory skill. Edit the list in the file that `hermes -p <profile> config path` prints.

**Check:** the list holds one of the two and `skills`, or the key is not set.

## 6. Restart and remember

Ask the user to restart the profile's gateway, then to tell the character one fact worth keeping, such as a favorite drink.

**Check:** a Markdown note with that fact is in `~/.yui-memory/vault/<character>/`. In a new conversation, the character knows the fact.

## 7. Schedule reflection (optional)

Reflection reviews the day's YUI conversation and saves what live writing missed. It costs one agent run a day. When the user wants it and `hermes -p <profile> cron list` shows no `<character>-reflection` yet:

```bash
hermes -p <profile> cron create "0 5 * * *" "Load the yui_memory:reflection skill with skill_view and follow it." --name <character>-reflection --deliver local
```

**Check:** `hermes -p <profile> cron list` lists the job once.

## Symptoms

| What you see | Step that owns it |
|---|---|
| The check in step 3 prints `000` | 3: the server is not running; read `docker logs yui-memory` |
| It prints `401` | 2, then 3: the container started before the key was added |
| `Permission denied` in the server log | 3: `vault` or `data` belongs to another user |
| The check prints `200`, and the character's tools answer `unauthorized` | 4: an old `api_key` in `config.yaml` |
| `memory status` shows another provider or `not installed` | 4 |
| The character never uses a `memory_*` tool in YUI | 5 |
| New notes appear, and the character still forgets | 6: the gateway still runs the old setup |
