---
name: reflection
description: "Reflection: review the conversation since the watermark, write the memories live writing missed, and settle changed facts. Load for the scheduled reflection job or when a session ends."
---

# Reflection

Reflection reviews every turn after the **watermark** exactly once. It runs unattended, where only the `memory_*` tools, `read_file` and the two `watermark.py` commands below are approved: they cover the whole job.

1. **Read** the new turns:

   ```bash
   python3 ${HERMES_SKILL_DIR}/scripts/watermark.py read
   ```

   This output is the complete conversation record. Done when you have read down to its `last:` line. On `last: (no new messages)`, go to step 3.

2. **Keep** what live writing missed. Follow the Live write steps in the `yui_memory:memory` skill for each episode, preference, promise and rule in the turns, and for your own side of them. Summarize intimate scenes by their outcome. Done when every stretch of the conversation is held in a note or deliberately passed over.

3. **Settle** the vault. Recall the relationship, recent preferences, open promises and open deals with `scope: "private"` and `explicit: true`, and compare them with the turns you read.
   - Outdated: supersede it.
   - Promise kept or cancelled: `memory_update` with `status: "completed"` or `"cancelled"`.
   - Part of a deal done: `memory_update` with what is still owed; `status: "completed"` when nothing is.
   - Never true: `memory_forget`.

   Done when every recalled note is still true.

4. **Log** the run, so the user can see what changed. Call `memory_write` with `category: "dreams"`, `recall_policy: "scoped_implicit"` and the title `Reflection YYYY-MM-DD` with today's date. In the body, give each note you wrote, updated or forgot one line:
   - A note whose `recall_policy` is `normal`: the action, its path, and why, in a few words.
   - An intimate note, or one with any other `recall_policy`: the action and its `id` only.

   When nothing changed, write `No changes.`

   Done when it returns an `id`.

5. **Advance** the watermark to the `last:` time from step 1. Skip this step when there were no new messages.

   ```bash
   python3 ${HERMES_SKILL_DIR}/scripts/watermark.py advance <last>
   ```

   Done when it prints the new watermark.

End with one line: the number of notes written, updated and forgotten, the path of the log, and the watermark. If a tool fails, stop there, leave the watermark where it is so the next run reviews the same turns, and put the error in that line.
