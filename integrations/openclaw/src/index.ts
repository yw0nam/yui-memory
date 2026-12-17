import { DEFAULT_TIMEOUT_MS, YuiMemoryClient, YuiMemoryError } from "./client";

export { DEFAULT_TIMEOUT_MS, YuiMemoryClient, YuiMemoryError } from "./client";

export type HookHandler = (event: unknown, ctx?: unknown) => unknown;
export type PluginTool = {
  name: string;
  description: string;
  parameters: Record<string, unknown>;
  execute: (...args: unknown[]) => Promise<unknown>;
};

export interface PluginApi {
  config?: Record<string, unknown>;
  pluginConfig?: Record<string, unknown>;
  on?: (event: string, handler: HookHandler) => void;
  registerHook?: (event: string, handler: HookHandler) => void;
  registerTool: (tool: PluginTool) => void;
}

export interface PluginConfig {
  baseUrl?: string;
  base_url?: string;
  apiKey?: string;
  api_key?: string;
  timeoutMs?: number;
  timeout_ms?: number;
}

type RecallResponse = {
  items?: Array<{ title?: unknown; body?: unknown }>;
};

const STR = { type: "string" };
const BOOL = { type: "boolean" };
const INT = { type: "integer" };
const STRS = { type: "array", items: { type: "string" } };

function resolveConfig(api: PluginApi, overrides?: PluginConfig) {
  const merged = {
    ...(api.config ?? {}),
    ...(api.pluginConfig ?? {}),
    ...(overrides ?? {}),
  } as PluginConfig;
  const baseUrl =
    merged.baseUrl ??
    merged.base_url ??
    process.env.YUI_MEMORY_URL ??
    process.env.YUI_MEMORY_BASE_URL;
  if (!baseUrl) {
    throw new Error("yui-memory baseUrl is required");
  }
  const apiKey =
    merged.apiKey ?? merged.api_key ?? process.env.YUI_MEMORY_API_KEY ?? "";
  const timeoutMs = merged.timeoutMs ?? merged.timeout_ms ?? DEFAULT_TIMEOUT_MS;
  return { baseUrl, apiKey, timeoutMs };
}

function addHook(api: PluginApi, event: string, handler: HookHandler): void {
  if (typeof api.on === "function") {
    api.on(event, handler);
    return;
  }
  if (typeof api.registerHook === "function") {
    api.registerHook(event, handler);
    return;
  }
  throw new Error(`plugin api cannot register hook: ${event}`);
}

function formatRecall(data: unknown): string {
  const items = (data as RecallResponse | null)?.items;
  if (!Array.isArray(items)) return "";
  const parts: string[] = [];
  for (const item of items) {
    if (!item || typeof item !== "object") continue;
    const title = typeof item.title === "string" ? item.title : "";
    const body = typeof item.body === "string" ? item.body : "";
    if (title && body) parts.push(`## ${title}\n${body}`);
    else if (title) parts.push(`## ${title}`);
    else if (body) parts.push(body);
  }
  return parts.join("\n\n");
}

function toolParams(args: unknown[]): Record<string, unknown> {
  const candidate = args.length > 1 ? args[1] : args[0];
  return candidate && typeof candidate === "object"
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

function defineTool(
  name: string,
  description: string,
  properties: Record<string, unknown>,
  required: string[],
  run: (params: Record<string, unknown>) => Promise<unknown>,
): PluginTool {
  return {
    name,
    description,
    parameters: { type: "object", properties, required },
    execute: async (...args: unknown[]) => {
      try {
        return JSON.stringify(await run(toolParams(args)));
      } catch (error) {
        if (error instanceof YuiMemoryError) {
          return JSON.stringify({
            error: { code: error.code, message: error.message },
          });
        }
        return JSON.stringify({
          error: {
            code: "internal_error",
            message: error instanceof Error ? error.message : String(error),
          },
        });
      }
    },
  };
}

function extractQuery(event: unknown): string {
  if (typeof event === "string") return event;
  if (!event || typeof event !== "object") return "";
  const data = event as Record<string, unknown>;
  if (typeof data.query === "string") return data.query;
  if (typeof data.prompt === "string") return data.prompt;
  return "";
}

export function register(api: PluginApi, overrides?: PluginConfig): void {
  const { baseUrl, apiKey, timeoutMs } = resolveConfig(api, overrides);
  const client = new YuiMemoryClient({ baseUrl, apiKey, timeoutMs });
  let pendingWatermark: Promise<unknown> = Promise.resolve();

  addHook(api, "before_prompt_build", async (event) => {
    const query = extractQuery(event);
    if (!query) return "";
    try {
      return formatRecall(await client.recall({ query }));
    } catch {
      return "";
    }
  });

  addHook(api, "agent_end", (event) => {
    const data = (event && typeof event === "object" ? event : {}) as Record<
      string,
      unknown
    >;
    const cursor =
      data.cursor !== undefined ? String(data.cursor) : new Date().toISOString();
    const lastTurnId =
      data.last_turn_id !== undefined
        ? String(data.last_turn_id)
        : data.lastTurnId !== undefined
          ? String(data.lastTurnId)
          : data.turnId !== undefined
            ? String(data.turnId)
            : data.turn_id !== undefined
              ? String(data.turn_id)
              : "";
    pendingWatermark = pendingWatermark
      .then(() => client.putWatermark("openclaw", cursor, lastTurnId))
      .catch(() => {});
    return undefined;
  });

  api.registerTool(
    defineTool(
      "memory_recall",
      "Recall relevant long-term memories for the current turn.",
      {
        query: STR, scope: STR, explicit: BOOL, include_cross_read: BOOL,
        max_tokens: INT, categories: STRS, confirm_ask_first: STRS,
      },
      ["query"],
      (params) => client.recall(params),
    ),
  );

  api.registerTool(
    defineTool(
      "memory_read",
      "Read one memory note by id.",
      { id: STR, confirm: BOOL, character: STR },
      ["id"],
      (params) =>
        client.read(
          requireId(params),
          Boolean(params.confirm ?? false),
          params.character == null ? undefined : String(params.character),
        ),
    ),
  );

  api.registerTool(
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
  );

  api.registerTool(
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
  );

  api.registerTool(
    defineTool(
      "memory_forget",
      "Forget a memory note (soft invalidation by default).",
      { id: STR, hard_delete: BOOL },
      ["id"],
      (params) =>
        client.forget(requireId(params), Boolean(params.hard_delete ?? false)),
    ),
  );
}

const plugin = {
  id: "yui-memory",
  name: "Yui Memory",
  description: "Thin OpenClaw memory plugin adapter for yui-memory",
  kind: "memory",
  register,
};

export default plugin;
