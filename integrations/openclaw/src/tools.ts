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

const STR = { type: "string" };
const BOOL = { type: "boolean" };
const INT = { type: "integer" };
const STRS = { type: "array", items: { type: "string" } };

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
      'Ranked semantic search over long-term memories ("what do I know about X").',
      {
        query: STR, scope: STR, explicit: BOOL, include_cross_read: BOOL,
        max_tokens: INT, categories: STRS, confirm_ask_first: STRS,
      },
      ["query"],
      (params) => client.recall(params),
    ),
    defineTool(
      "memory_list",
      "Browse note paths and metadata without content. Typical flow: memory_list/memory_grep -> memory_read.",
      {
        category: STR, glob: STR, status: STR, include_invalid: BOOL,
        scope: STR, sort: STR, limit: INT, cursor: STR,
      },
      [],
      (params) => client.listNotes(params as unknown as ListNotesParams),
    ),
    defineTool(
      "memory_grep",
      "Exact substring or RE2 regex search across note bodies, returning 1-based line numbers. Searches bodies only.",
      {
        query: STR, regex: BOOL, case_sensitive: BOOL, category: STR, glob: STR,
        include_invalid: BOOL, scope: STR, context_lines: INT, max_matches: INT,
      },
      ["query"],
      (params) => client.grep(params as unknown as GrepRequest),
    ),
    defineTool(
      "memory_read",
      "Read one memory note by id or path, optionally a 1-based line range, with incoming backlinks. Provide either id or path.",
      {
        id: STR, path: STR, start_line: INT, end_line: INT,
        confirm: BOOL, character: STR,
      },
      [],
      (params) => client.readNote(params as unknown as ReadRequest),
    ),
    defineTool(
      "memory_write",
      "Create a memory note.",
      {
        category: STR, slug: STR, title: STR, body: STR, tags: STRS,
        triggers: STRS, supersedes: STRS, recall_policy: STR, occurred_at: STR,
        due_at: STR, status: STR, affect_resolved: BOOL, resolution_note: STR,
      },
      ["category", "title", "body"],
      (params) => client.write(params),
    ),
    defineTool(
      "memory_update",
      "Update a memory note.",
      {
        id: STR, mode: STR, body: STR, title: STR, tags: STRS, triggers: STRS,
        recall_policy: STR, status: STR, due_at: STR, affect_resolved: BOOL,
        resolution_note: STR,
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
      "Forget a memory note (soft invalidation by default).",
      { id: STR, hard_delete: BOOL },
      ["id"],
      (params) =>
        client.forget(requireId(params), Boolean(params.hard_delete ?? false)),
    ),
  ];
}
