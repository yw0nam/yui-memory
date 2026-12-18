import { readFileSync } from "node:fs";

import { DEFAULT_TIMEOUT_MS, YuiMemoryClient } from "./client.js";
import { formatRecall, resolveTimezone } from "./format.js";
import { buildTools, type PluginTool } from "./tools.js";

export {
  DEFAULT_TIMEOUT_MS,
  YuiMemoryClient,
  YuiMemoryError,
} from "./client.js";
export type {
  GrepRequest,
  ListNotesParams,
  ReadOptions,
  ReadRequest,
} from "./client.js";
export type { PluginTool } from "./tools.js";

export type HookHandler = (event: unknown, ctx?: unknown) => unknown;

export interface PluginApi {
  config?: Record<string, unknown>;
  pluginConfig?: Record<string, unknown>;
  on?: (event: string, handler: HookHandler) => void;
  registerHook?: (event: string, handler: HookHandler) => void;
  registerTool: (
    tool: PluginTool | ((ctx?: { agentId?: string }) => PluginTool[]),
    opts?: { names?: string[] },
  ) => void;
}

export interface PluginConfig {
  baseUrl?: string;
  base_url?: string;
  apiKey?: string;
  api_key?: string;
  apiKeys?: Record<string, string>;
  timeoutMs?: number;
  timeout_ms?: number;
  timezone?: string;
  now?: () => Date;
}

const manifest = JSON.parse(
  readFileSync(new URL("../openclaw.plugin.json", import.meta.url), "utf-8"),
) as { contracts: { tools: string[] } };
const TOOL_NAMES = manifest.contracts.tools;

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
  const apiKeys = merged.apiKeys;
  const timeoutMs = merged.timeoutMs ?? merged.timeout_ms ?? DEFAULT_TIMEOUT_MS;
  const timezone = resolveTimezone(
    merged.timezone ?? process.env.YUI_MEMORY_TIMEZONE ?? "UTC",
  );
  const now = merged.now ?? (() => new Date());
  return { baseUrl, apiKey, apiKeys, timeoutMs, timezone, now };
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function resolveApiKey(
  defaultKey: string,
  apiKeys: unknown,
  agentId: unknown,
): string {
  if (
    typeof agentId === "string" &&
    agentId.length > 0 &&
    isPlainObject(apiKeys) &&
    Object.hasOwn(apiKeys, agentId)
  ) {
    const key = apiKeys[agentId];
    if (typeof key === "string" && key.trim().length > 0) {
      return key;
    }
  }
  return defaultKey;
}

function ctxAgentId(ctx: unknown): string | undefined {
  if (!ctx || typeof ctx !== "object") return undefined;
  const agentId = (ctx as { agentId?: unknown }).agentId;
  return typeof agentId === "string" ? agentId : undefined;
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

function extractQuery(event: unknown): string {
  if (typeof event === "string") return event;
  if (!event || typeof event !== "object") return "";
  const data = event as Record<string, unknown>;
  if (typeof data.query === "string") return data.query;
  if (typeof data.prompt === "string") return data.prompt;
  return "";
}

export function register(api: PluginApi, overrides?: PluginConfig): void {
  const { baseUrl, apiKey, apiKeys, timeoutMs, timezone, now } = resolveConfig(
    api,
    overrides,
  );
  const clients = new Map<string, YuiMemoryClient>();
  const pendingWatermarks = new Map<string, Promise<unknown>>();
  const clientForKey = (key: string): YuiMemoryClient => {
    let client = clients.get(key);
    if (!client) {
      client = new YuiMemoryClient({ baseUrl, apiKey: key, timeoutMs });
      clients.set(key, client);
    }
    return client;
  };
  const clientFor = (agentId?: string): YuiMemoryClient =>
    clientForKey(resolveApiKey(apiKey, apiKeys, agentId));

  addHook(api, "before_prompt_build", async (event, ctx) => {
    const query = extractQuery(event);
    try {
      const formatted = formatRecall(
        await clientFor(ctxAgentId(ctx)).recall({ query }),
        now(),
        timezone,
      );
      return formatted ? { prependContext: formatted } : undefined;
    } catch {
      return undefined;
    }
  });

  addHook(api, "agent_end", (event, ctx) => {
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
    const key = resolveApiKey(apiKey, apiKeys, ctxAgentId(ctx));
    const pending = (pendingWatermarks.get(key) ?? Promise.resolve())
      .then(() => clientForKey(key).putWatermark("openclaw", cursor, lastTurnId))
      .catch(() => {});
    pendingWatermarks.set(key, pending);
    return undefined;
  });

  api.registerTool((ctx) => buildTools(clientFor(ctxAgentId(ctx))), {
    names: TOOL_NAMES,
  });
}

const plugin = {
  id: "yui-memory",
  name: "Yui Memory",
  description: "Thin OpenClaw memory plugin adapter for yui-memory",
  kind: "memory",
  register,
};

export default plugin;
