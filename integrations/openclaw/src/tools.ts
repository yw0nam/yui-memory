import {
  YuiMemoryError,
  type GrepRequest,
  type ListNotesParams,
  type ReadRequest,
  type YuiMemoryClient,
} from "./client.js";

export type PluginTool = {
  name: string;
  label: string;
  catalogMode: "direct-only";
  description: string;
  parameters: Record<string, unknown>;
  execute: (...args: unknown[]) => Promise<{
    content: Array<{ type: "text"; text: string }>;
  }>;
};

const str = (description: string) => ({ type: "string", description });
const bool = (description: string) => ({ type: "boolean", description });
const int = (description: string) => ({ type: "integer", description });
const strs = (description: string) => ({
  type: "array",
  items: { type: "string" },
  description,
});

function toolParams(args: unknown[]): Record<string, unknown> {
  const candidate = args.length > 1 ? args[1] : args[0];
  return candidate && typeof candidate === "object" && !Array.isArray(candidate)
    ? (candidate as Record<string, unknown>)
    : {};
}

function requireId(params: Record<string, unknown>): string {
  const id = params.id;
  if (typeof id !== "string" || id.trim().length === 0) {
    throw new YuiMemoryError("invalid_input", "id must be a non-empty string");
  }
  return id;
}

function toolResult(payload: unknown): {
  content: Array<{ type: "text"; text: string }>;
} {
  return { content: [{ type: "text", text: JSON.stringify(payload) }] };
}

function defineTool(
  name: string,
  description: string,
  properties: Record<string, unknown>,
  required: string[],
  run: (params: Record<string, unknown>) => Promise<unknown>,
): PluginTool {
  return {
    name,
    label: name,
    catalogMode: "direct-only",
    description,
    parameters: { type: "object", properties, required },
    execute: async (...args: unknown[]) => {
      try {
        return toolResult(await run(toolParams(args)));
      } catch (error) {
        if (error instanceof YuiMemoryError) {
          return toolResult({
            error: { code: error.code, message: error.message },
          });
        }
        return toolResult({
          error: {
            code: "internal_error",
            message: error instanceof Error ? error.message : String(error),
          },
        });
      }
    },
  };
}

export function buildTools(client: YuiMemoryClient): PluginTool[] {
  return [
    defineTool(
      "memory_recall",
      "Recall what long-term memory holds about a subject, best match first. Use it before answering from memory, and before memory_write to find a note that already holds the subject.",
      {
        query: str(
          "The subject in natural language, with the names and words the note would use.",
        ),
        scope: str(
          "private when you talk with the user alone, group when others are present. When omitted, notes with a scoped recall_policy stay hidden.",
        ),
        explicit: bool(
          "true when the user asks about the subject directly. With scope private, this also finds scoped_explicit notes.",
        ),
        include_cross_read: bool(
          "true to add notes that other characters share with you.",
        ),
        max_tokens: int(
          "Token budget for the returned notes. Default 1200.",
        ),
        categories: strs(
          "Only these categories: core, episodic, semantic, procedural, prospective. Default: all of them.",
        ),
        confirm_ask_first: strs(
          "Ids of redacted results to open. Ask the user first and pass the ids they agreed to.",
        ),
      },
      ["query"],
      (params) => client.recall(params),
    ),
    defineTool(
      "memory_list",
      "Browse notes by category, path or status, such as every open promise. Returns paths and metadata; memory_read gives the text.",
      {
        category: str(
          "One category: core, episodic, semantic, procedural, prospective or dreams. Default: all but dreams.",
        ),
        glob: str(
          "Path pattern such as episodic/2026/**. A pattern without a slash matches the file name.",
        ),
        status: str(
          "Only notes with this status: open, completed, cancelled or snoozed.",
        ),
        include_invalid: bool(
          "true to include superseded and forgotten notes.",
        ),
        scope: str(
          "private (default), or group to leave out scoped and ask_first notes.",
        ),
        sort: str(
          "updated_desc (default), path_asc or occurred_desc.",
        ),
        limit: int(
          "Notes per page. Default 50, at most 100.",
        ),
        cursor: str(
          "next_cursor from the previous page. Keep the same sort.",
        ),
      },
      [],
      (params) => client.listNotes(params as unknown as ListNotesParams),
    ),
    defineTool(
      "memory_grep",
      "Find exact words in the text of notes, such as a name or a quoted promise. Returns paths and line numbers for memory_read. To search by meaning, use memory_recall.",
      {
        query: str(
          "The text to find, or a pattern when regex is true.",
        ),
        regex: bool(
          "true to treat query as an RE2 regular expression.",
        ),
        case_sensitive: bool(
          "Default false.",
        ),
        category: str(
          "One category: core, episodic, semantic, procedural, prospective or dreams. Default: all but dreams.",
        ),
        glob: str(
          "Path pattern such as episodic/2026/**. A pattern without a slash matches the file name.",
        ),
        include_invalid: bool(
          "true to include superseded and forgotten notes.",
        ),
        scope: str(
          "private (default), or group to leave out scoped notes. ask_first notes are never searched.",
        ),
        context_lines: int(
          "Lines to show around each match, 0 to 3. Default 0.",
        ),
        max_matches: int(
          "Default 20, at most 100.",
        ),
      },
      ["query"],
      (params) => client.grep(params as unknown as GrepRequest),
    ),
    defineTool(
      "memory_read",
      "Read one note in full, with the notes that link to it. Pass exactly one of id or path, taken from a recall, list or grep result.",
      {
        id: str(
          "Note id.",
        ),
        path: str(
          "Note path, such as semantic/user.md.",
        ),
        start_line: int(
          "First line to return, counted from 1.",
        ),
        end_line: int(
          "Last line to return, inclusive. Default: 400 lines from start_line.",
        ),
        confirm: bool(
          "true once the user agrees to open an ask_first note. Until then its text comes back empty.",
        ),
        character: str(
          "Another character who shares notes with you. Default: your own notes.",
        ),
      },
      [],
      (params) => client.readNote(params as unknown as ReadRequest),
    ),
    defineTool(
      "memory_write",
      "Save one new memory as its own note. Recall the subject first. When a known fact has changed, pass the old note's id in supersedes, and the old note stays as history. When the fact is the same and only its wording or status changes, use memory_update. The memory is saved once the result has an id.",
      {
        category: str(
          "episodic: a dated moment. semantic: a lasting fact, preference, person or relationship. procedural: a rule, routine or way to comfort. prospective: a promise, anniversary or follow-up.",
        ),
        slug: str(
          "File name. Leave it out to name the file after the title; a slug already in use returns a conflict.",
        ),
        title: str(
          "Short title that names the subject.",
        ),
        body: str(
          "One fact in one to three sentences that stand alone: names, absolute dates, in the language you speak with the user.",
        ),
        tags: strs(
          "Labels for the note.",
        ),
        triggers: strs(
          "For procedural and prospective notes: words that bring the note up when a message contains one.",
        ),
        supersedes: strs(
          "Ids of the notes this one replaces.",
        ),
        recall_policy: str(
          "normal (default); scoped_implicit: private talk only; scoped_explicit: private talk, and only when asked about directly; ask_first: the text stays hidden until the user agrees.",
        ),
        occurred_at: str(
          "For episodic notes: when it happened. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00.",
        ),
        due_at: str(
          "For prospective notes: when it is due. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00.",
        ),
        status: str(
          "For prospective notes: open (default), completed, cancelled or snoozed.",
        ),
        affect_resolved: bool(
          "For episodic notes: whether the feelings of the moment are settled.",
        ),
        resolution_note: str(
          "How those feelings were settled.",
        ),
      },
      ["category", "title", "body"],
      (params) => client.write(params),
    ),
    defineTool(
      "memory_update",
      "Edit a note in place: better wording, or a new status when a promise is kept or cancelled. The previous text is lost, so when the fact itself changed, use memory_write with supersedes.",
      {
        id: str(
          "Note id.",
        ),
        mode: str(
          "replace (default) puts body in place of the text; append adds body at the end.",
        ),
        body: str(
          "New text.",
        ),
        title: str(
          "New title.",
        ),
        tags: strs(
          "New list of tags; replaces the old list.",
        ),
        triggers: strs(
          "New list of trigger words; replaces the old list.",
        ),
        recall_policy: str(
          "Omit to keep the current one. normal; scoped_implicit: private talk only; scoped_explicit: private talk, and only when asked about directly; ask_first: the text stays hidden until the user agrees.",
        ),
        status: str(
          "open, completed, cancelled or snoozed.",
        ),
        due_at: str(
          "New due time. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00.",
        ),
        affect_resolved: bool(
          "Whether the feelings of the moment are settled.",
        ),
        resolution_note: str(
          "How those feelings were settled.",
        ),
      },
      ["id"],
      (params) => {
        const id = requireId(params);
        const body = { ...params };
        delete body.id;
        return client.update(id, body);
      },
    ),
    defineTool(
      "memory_forget",
      "Take a memory that was never true out of recall; its file stays. When a fact has changed, use memory_write with supersedes.",
      {
        id: str(
          "Note id.",
        ),
        hard_delete: bool(
          "true erases the file for good. Set it only when the user asks to erase the memory.",
        ),
      },
      ["id"],
      (params) =>
        client.forget(requireId(params), Boolean(params.hard_delete ?? false)),
    ),
  ];
}
