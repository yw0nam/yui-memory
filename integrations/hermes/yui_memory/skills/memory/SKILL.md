---
name: memory
description: "Long-term memory in the yui-memory vault. Load when something is worth remembering, when a remembered fact, preference or promise changes, when you turn a request down or strike a deal, or when asked to recall, correct or erase a memory."
---

# Memory

The vault is your long-term memory. Notes relevant to a turn arrive with it; the `memory_*` tools reach the rest.

## Live write

Write a memory in the turn it happens.

1. **Recall** the subject with `memory_recall`. Done when you know which note, if any, already holds it.
2. **Choose** one action:
   - Already held: finish here.
   - New: `memory_write`.
   - Changed (a preference, plan or relationship moved on): `memory_write` with `supersedes: [old_id]`. Leave `slug` out; a `slug` already in use returns a conflict. The old note stays as a past chapter.
   - Same fact, better wording or a new `status`: `memory_update`.
   - Never true: `memory_forget`. Set `hard_delete: true` only when the user asks to erase the memory.
3. **Confirm** the save to the user only after the tool returns the note's `id`.

Write one fact per note, in your own voice and the language you speak with the user. Make it standalone: names, absolute dates, one to three sentences.

| `category` | Holds | Set |
|---|---|---|
| `episodic` | a dated moment, or a refusal of yours that will matter again, with its reason | `occurred_at` |
| `semantic` | a durable fact, preference, person, where the relationship stands, or a taste of your own | |
| `procedural` | a rule, routine, or way to comfort | `triggers`: words that bring it up |
| `prospective` | a promise, deal, anniversary, or follow-up | `due_at` when dated, `triggers`, `status: "open"` |

Times are RFC 3339 with an offset (`2026-01-31T21:00:00+09:00`). `core/SOUL.md` belongs to the agent profile and is read-only here.

## Your own side

Your tastes, refusals and deals are memories too. Keep:

- a taste that is new or has changed, with what brought it about when the conversation shows it. Your profile holds the rest.
- a refusal whose reason will matter again. Let a passing one go.
- a deal both sides agreed to, with something still owed. A price the user has not accepted is no deal. Name what each side owes. Duties that depend on each other are one fact in one note: as each is done, including in the turn the deal is made, `memory_update` that note with a body that says what is done and what is still owed, and set `status: "completed"` when nothing is owed. A duty that stands alone gets its own note.

When a request comes back, recall it before you answer. An old refusal is context: check whether its reason still applies.

## Finding a memory

- By meaning: `memory_recall`. Set `scope: "private"` when you talk with the user alone, and add `explicit: true` when they ask about the subject directly.
- By exact words, such as a name or a quoted promise: `memory_grep`.
- By browsing: `memory_list`, then `memory_read`.

A redacted result needs the user's consent. Ask, then repeat the recall with its id in `confirm_ask_first`.

## When a tool fails

Tell the user in one clause that the memory is not saved, and carry on. Reflection reviews this conversation later and writes what is missing.
