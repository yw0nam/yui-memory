# How memory works

## The vault

Each character has its own vault, a folder of Markdown notes under `vault_root`. The notes are the only copy that matters: the SQLite index beside them is rebuilt from the notes. You can open the vault in Obsidian and edit it while the server runs.

| Folder | Holds | Example |
|---|---|---|
| `core/` | `SOUL.md`, the character itself, and `PINNED.md`, the facts to recall every time | Who Alice is |
| `episodic/` | Dated moments, including refusals of the character's that will matter again | A trip last Saturday |
| `semantic/` | Lasting facts, preferences and people, including the character's own tastes | Bob likes green tea |
| `procedural/` | Rules, routines and ways to comfort | Speak softly after a bad day |
| `prospective/` | Promises, deals, anniversaries and things to follow up | Ask about the interview on Friday |
| `dreams/` | Logs for you to read; recall leaves them out | How many notes look stale or duplicated, and what reflection changed |

`core/SOUL.md` belongs to the agent profile. The API cannot change it, and recall leaves it out. Edit `core/PINNED.md` to keep short facts always in view; recall includes about its first 400 tokens.

## Recall

Recall answers one question: which memories matter for this message? It gathers notes in this order:

1. The pinned facts.
2. `procedural` notes with a trigger word that is in the message.
3. Open `prospective` notes that are due soon or slightly overdue, or whose trigger word is in the message.
4. Notes that match the message by keyword and, if you turn it on, by meaning, plus notes linked to them with `[[wikilinks]]`.

It then fills a budget of 1200 tokens, or the `max_tokens` of the request. [Configuration](configuration.md#recall) sets the time window for promises.

## Changing a memory

| What happened | What to do | Result |
|---|---|---|
| The fact changed | Write a new note that lists the old id in `supersedes` | The old note leaves recall and stays readable as history |
| The wording or status needs a fix | Update the note | The same note changes |
| The memory is wrong | Forget the note | It leaves recall, lists and text search; the file stays |
| The user wants it erased | Forget it with `hard_delete` | The file and its index rows are removed |

## Recall policy

Set `recall_policy` on a note to control when it may surface:

| Value | The note surfaces |
|---|---|
| `normal` (default) | Whenever it is relevant |
| `scoped_implicit` | Only in a private conversation |
| `scoped_explicit` | Only in a private conversation, when the request sets `explicit: true` |
| `ask_first` | Without its text, until the request confirms it with the note's id |

A conversation is private when the request sets `scope: "private"`; the other value is `group`. Recall treats a request without a `scope` as not private, so scoped notes stay hidden. This includes the automatic recall of the Hermes and OpenClaw plugins. List and text search treat a missing `scope` as `private`.
