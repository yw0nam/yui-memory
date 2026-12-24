import { readFileSync } from "node:fs";
import { createServer, type IncomingHttpHeaders, type Server } from "node:http";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import plugin, {
  register,
  YuiMemoryClient,
  type PluginApi,
  type PluginTool,
} from "../src/index";

const RECALL_RESPONSE = {
  items: [
    {
      id: "01JSRECALL0000000000000001",
      rel_path: "semantic/user.md",
      category: "semantic",
      title: "User",
      body: "Likes tea.",
      source_character: "",
      recall_policy: "normal",
      redacted: false,
      lane: "pinned",
      score: 1.0,
      token_count: 3,
      tags: [],
      occurred_at: null,
      due_at: null,
      status: "",
    },
  ],
  total_tokens: 12,
  sanitized_query: "what do I like?",
  degraded: false,
  latency_ms: 4,
};

const NOTE_RESPONSE = {
  id: "note-1",
  rel_path: "semantic/user.md",
  character: "alice",
  category: "semantic",
  frontmatter: { id: "note-1", title: "User" },
  body: "Likes tea.",
  wikilinks: [],
  content_hash: "hash-1",
  mod_time: "2026-12-17T00:00:00Z",
  size_bytes: 10,
};

const LIST_RESPONSE = {
  items: [
    {
      id: "note-1",
      rel_path: "semantic/user.md",
      category: "semantic",
      title: "User",
      recall_policy: "normal",
      updated_at: "2026-12-17T00:00:00Z",
      size_bytes: 10,
    },
  ],
  total: 1,
};

const GREP_RESPONSE = {
  matches: [
    {
      id: "note-1",
      rel_path: "semantic/user.md",
      category: "semantic",
      title: "User",
      line: 1,
      text: "Likes tea.",
    },
  ],
  scanned_files: 1,
  truncated: false,
};

const RANGE_READ_RESPONSE = {
  ...NOTE_RESPONSE,
  body: "line one\nline two",
  total_lines: 2,
  start_line: 1,
  end_line: 2,
  truncated: false,
  backlinks: [],
};

type RecordedRequest = {
  method: string;
  path: string;
  headers: IncomingHttpHeaders;
  body: unknown;
  raw: string;
};

type ResponseSpec = {
  status?: number;
  body?: unknown;
  raw?: string;
  delayMs?: number;
  headers?: Record<string, string>;
};

class FakeMemoryServer {
  requests: RecordedRequest[] = [];
  activeWatermarkRequests = 0;
  maxActiveWatermarkRequests = 0;
  responder: (record: RecordedRequest) => ResponseSpec = defaultResponder;
  private server: Server;
  private url = "";

  constructor() {
    this.server = createServer((req, res) => {
      const chunks: Buffer[] = [];
      req.on("data", (chunk) => chunks.push(chunk));
      req.on("end", () => {
        const raw = Buffer.concat(chunks).toString("utf-8");
        const record: RecordedRequest = {
          method: req.method ?? "",
          path: req.url ?? "",
          headers: req.headers,
          raw,
          body: raw ? JSON.parse(raw) : null,
        };
        this.requests.push(record);
        const isWatermark =
          record.method === "PUT" && record.path.startsWith("/v1/watermarks/");
        if (isWatermark) {
          this.activeWatermarkRequests += 1;
          this.maxActiveWatermarkRequests = Math.max(
            this.maxActiveWatermarkRequests,
            this.activeWatermarkRequests,
          );
        }
        const spec = this.responder(record);
        const send = () => {
          if (isWatermark) this.activeWatermarkRequests -= 1;
          if (res.destroyed) return;
          const payload = Buffer.from(
            spec.raw !== undefined ? spec.raw : JSON.stringify(spec.body ?? {}),
          );
          res.writeHead(spec.status ?? 200, {
            "Content-Type": "application/json",
            "Content-Length": String(payload.length),
            ...(spec.headers ?? {}),
          });
          res.end(payload);
        };
        if (spec.delayMs) setTimeout(send, spec.delayMs);
        else send();
      });
    });
  }

  get baseUrl() {
    return this.url;
  }

  async start() {
    await new Promise<void>((resolve) => {
      this.server.listen(0, "127.0.0.1", resolve);
    });
    const address = this.server.address();
    if (!address || typeof address === "string") throw new Error("no address");
    this.url = `http://127.0.0.1:${address.port}`;
  }

  async stop() {
    this.server.closeAllConnections();
    await new Promise<void>((resolve, reject) => {
      this.server.close((err) => (err ? reject(err) : resolve()));
    });
  }

  waitForRequests(count: number, timeoutMs = 2500) {
    return new Promise<void>((resolve, reject) => {
      const deadline = Date.now() + timeoutMs;
      const tick = () => {
        if (this.requests.length >= count) return resolve();
        if (Date.now() > deadline) {
          return reject(new Error(`timed out waiting for ${count} requests`));
        }
        setTimeout(tick, 10);
      };
      tick();
    });
  }
}

function defaultResponder(record: RecordedRequest): ResponseSpec {
  const pathOnly = record.path.split("?", 1)[0];
  if (record.method === "POST" && pathOnly === "/v1/recall") {
    return { body: RECALL_RESPONSE };
  }
  if (record.method === "PUT" && pathOnly.startsWith("/v1/watermarks/")) {
    const body = (record.body ?? {}) as Record<string, string>;
    return {
      body: {
        source: pathOnly.split("/").pop(),
        cursor: body.cursor,
        last_turn_id: body.last_turn_id,
        updated_at: "2026-12-17T00:00:00Z",
      },
    };
  }
  if (record.method === "GET" && pathOnly === "/v1/notes/by-path") {
    return { body: RANGE_READ_RESPONSE };
  }
  if (record.method === "GET" && pathOnly === "/v1/notes") {
    return { body: LIST_RESPONSE };
  }
  if (record.method === "POST" && pathOnly === "/v1/grep") {
    return { body: GREP_RESPONSE };
  }
  if (record.method === "GET" && pathOnly.startsWith("/v1/notes/")) {
    return { body: NOTE_RESPONSE };
  }
  if (record.method === "POST" && pathOnly === "/v1/notes") {
    return { status: 201, body: NOTE_RESPONSE };
  }
  if (record.method === "PATCH" && pathOnly.startsWith("/v1/notes/")) {
    return { body: NOTE_RESPONSE };
  }
  return { status: 404, body: { error: { code: "not_found", message: "not found" } } };
}

async function closedPortUrl() {
  const server = createServer();
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("no address");
  const port = address.port;
  await new Promise<void>((resolve) => server.close(() => resolve()));
  return `http://127.0.0.1:${port}`;
}

type Hooks = Record<string, Array<(...args: unknown[]) => unknown>>;
type ToolFactory = (ctx?: { agentId?: string }) => PluginTool[];

function makeApi(config: Record<string, unknown> = {}) {
  const hooks: Hooks = {};
  const tools: Record<string, PluginTool> = {};
  let toolFactory: ToolFactory | undefined;
  let registeredNames: string[] | undefined;
  const api: PluginApi = {
    config,
    on(event, handler) {
      (hooks[event] ??= []).push(handler);
    },
    registerTool(toolOrFactory, opts) {
      if (opts?.names) registeredNames = opts.names;
      if (typeof toolOrFactory === "function") {
        toolFactory = toolOrFactory;
        for (const tool of toolFactory()) {
          tools[tool.name] = tool;
        }
      } else {
        tools[toolOrFactory.name] = toolOrFactory;
      }
    },
  };
  const toolsFor = (agentId?: string): Record<string, PluginTool> => {
    if (!toolFactory) return tools;
    const context = agentId === undefined ? undefined : { agentId };
    return Object.fromEntries(toolFactory(context).map((tool) => [tool.name, tool]));
  };
  return { api, hooks, tools, toolsFor, getNames: () => registeredNames };
}

function makeHook(hooks: Hooks, event: string) {
  const handlers = hooks[event] ?? [];
  expect(handlers).toHaveLength(1);
  return handlers[0];
}

function toolText(result: unknown): string {
  const envelope = result as {
    content?: Array<{ type?: string; text?: string }>;
  };
  expect(envelope.content).toEqual([
    { type: "text", text: expect.any(String) },
  ]);
  return envelope.content![0].text!;
}

function toolJson(result: unknown): unknown {
  return JSON.parse(toolText(result));
}

let memoryServer: FakeMemoryServer;

beforeEach(async () => {
  memoryServer = new FakeMemoryServer();
  await memoryServer.start();
});

afterEach(async () => {
  vi.unstubAllEnvs();
  await memoryServer.stop();
});

describe("openclaw plugin contract", () => {
  const TOOL_NAMES = [
    "memory_recall",
    "memory_list",
    "memory_grep",
    "memory_read",
    "memory_write",
    "memory_update",
    "memory_forget",
  ];

  it("declares a memory plugin manifest", () => {
    const manifest = JSON.parse(
      readFileSync(new URL("../openclaw.plugin.json", import.meta.url), "utf-8"),
    );
    expect(manifest.id).toBe("yui-memory");
    expect(manifest.kind).toBe("memory");
    expect(manifest.memoryBackends).toBe(true);
    expect(manifest.contracts).toEqual({ tools: TOOL_NAMES });
    expect(manifest.configSchema.additionalProperties).toBe(false);
    // OpenClaw skips a plugin whose config misses a required key, before the env fallback runs.
    expect(manifest.configSchema.required).toBeUndefined();
    expect(manifest.configSchema.properties.timezone).toEqual({
      type: "string",
      default: "UTC",
    });
    expect(manifest.configSchema.properties.apiKeys).toEqual({
      type: "object",
      additionalProperties: { type: "string" },
    });
  });

  it("registers with only environment variables set", async () => {
    vi.stubEnv("YUI_MEMORY_URL", memoryServer.baseUrl);
    vi.stubEnv("YUI_MEMORY_API_KEY", "env-key");
    const { api, tools } = makeApi();
    register(api);
    await tools.memory_recall.execute("call-1", { query: "tea" });
    expect(memoryServer.requests[0].headers["x-api-key"]).toBe("env-key");
  });

  it("names the missing URL when neither config nor environment has one", () => {
    vi.stubEnv("YUI_MEMORY_URL", undefined);
    vi.stubEnv("YUI_MEMORY_BASE_URL", undefined);
    expect(() => register(makeApi().api)).toThrow("yui-memory baseUrl is required");
  });

  it("declares the OpenClaw extension entry point", () => {
    const pkg = JSON.parse(
      readFileSync(new URL("../package.json", import.meta.url), "utf-8"),
    );
    expect(pkg.openclaw).toEqual({ extensions: ["./dist/index.js"] });
  });

  it("exposes default plugin metadata and registers hooks and seven tools", () => {
    expect(plugin.id).toBe("yui-memory");
    expect(plugin.kind).toBe("memory");
    expect(typeof plugin.register).toBe("function");

    const { api, hooks, tools, getNames } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    expect(Object.keys(hooks).sort()).toEqual(["agent_end", "before_prompt_build"]);
    expect(getNames()).toEqual(TOOL_NAMES);
    expect(Object.keys(tools)).toEqual(TOOL_NAMES);
    for (const name of TOOL_NAMES) {
      expect(tools[name].label).toBe(name);
      expect(tools[name].catalogMode).toBe("direct-only");
    }
  });

  it("declares seven tool schemas without top-level combinators", () => {
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const expectedProperties: Record<string, string[]> = {
      memory_recall: [
        "categories", "confirm_ask_first", "explicit", "include_cross_read",
        "max_tokens", "query", "scope",
      ],
      memory_list: [
        "category", "cursor", "glob", "include_invalid", "limit", "scope",
        "sort", "status",
      ],
      memory_grep: [
        "case_sensitive", "category", "context_lines", "glob", "include_invalid",
        "max_matches", "query", "regex", "scope",
      ],
      memory_read: [
        "character", "confirm", "end_line", "id", "path", "start_line",
      ],
      memory_write: [
        "affect_resolved", "body", "category", "due_at", "occurred_at",
        "recall_policy", "resolution_note", "slug", "status", "supersedes",
        "tags", "title", "triggers",
      ],
      memory_update: [
        "affect_resolved", "body", "due_at", "id", "mode", "recall_policy",
        "resolution_note", "status", "tags", "title", "triggers",
      ],
      memory_forget: ["hard_delete", "id"],
    };
    expect(Object.keys(tools).sort()).toEqual(Object.keys(expectedProperties).sort());
    for (const [name, properties] of Object.entries(expectedProperties)) {
      const schema = tools[name].parameters as {
        type?: unknown;
        properties?: Record<string, unknown>;
        required?: unknown;
        oneOf?: unknown;
        anyOf?: unknown;
      };
      expect(schema.type).toBe("object");
      expect(Object.keys(schema.properties ?? {}).sort()).toEqual(properties);
      expect(schema.oneOf).toBeUndefined();
      expect(schema.anyOf).toBeUndefined();
    }
    expect(tools.memory_list.parameters.required).toEqual([]);
    expect(tools.memory_grep.parameters.required).toEqual(["query"]);
    expect(tools.memory_read.parameters.required).toEqual([]);
    const golden = JSON.parse(
      readFileSync(
        new URL("../../testdata/tool_descriptions_golden.json", import.meta.url),
        "utf-8",
      ),
    );
    const described = Object.fromEntries(
      Object.entries(tools).map(([name, tool]) => [
        name,
        {
          description: tool.description,
          parameters: Object.fromEntries(
            Object.entries(
              tool.parameters.properties as Record<string, { description?: string }>,
            ).map(([param, prop]) => [param, prop.description]),
          ),
        },
      ]),
    );
    expect(described).toEqual(golden);
  });

  it("runs turn hooks in order with exact wire payloads and headers", async () => {
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const beforePrompt = makeHook(hooks, "before_prompt_build");
    const context = await beforePrompt({ query: "what do I like?" });
    expect(context).toEqual({ prependContext: "## User\nLikes tea." });

    const agentEnd = makeHook(hooks, "agent_end");
    agentEnd({ cursor: "42", last_turn_id: "turn-9" });
    await memoryServer.waitForRequests(2);

    expect(
      memoryServer.requests.map((request) => [request.method, request.path]),
    ).toEqual([
      ["POST", "/v1/recall"],
      ["PUT", "/v1/watermarks/openclaw"],
    ]);
    expect(memoryServer.requests[0].headers["x-api-key"]).toBe("secret-key");
    expect(memoryServer.requests[0].headers["content-type"]).toBe("application/json");
    expect(memoryServer.requests[0].raw).toBe('{"query":"what do I like?"}');
    expect(memoryServer.requests[1].headers["x-api-key"]).toBe("secret-key");
    expect(memoryServer.requests[1].headers["content-type"]).toBe("application/json");
    expect(memoryServer.requests[1].raw).toBe(
      '{"cursor":"42","last_turn_id":"turn-9"}',
    );
  });

  it("calls recall on empty-query background turns and returns prependContext", async () => {
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    const beforePrompt = makeHook(hooks, "before_prompt_build");

    const context = await beforePrompt({});
    expect(context).toEqual({ prependContext: "## User\nLikes tea." });
    expect(memoryServer.requests).toHaveLength(1);
    expect(memoryServer.requests[0].method).toBe("POST");
    expect(memoryServer.requests[0].path).toBe("/v1/recall");
    expect(memoryServer.requests[0].raw).toBe('{"query":""}');
  });

  it("returns undefined when empty-query recall formats to no context", async () => {
    memoryServer.responder = () => ({ body: { items: [] } });
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    const beforePrompt = makeHook(hooks, "before_prompt_build");

    expect(await beforePrompt({})).toBeUndefined();
    expect(memoryServer.requests).toHaveLength(1);
    expect(memoryServer.requests[0].raw).toBe('{"query":""}');
  });

  it("routes hooks and tools per agentId with per-agent apiKeys", async () => {
    const { api, hooks, toolsFor } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
      apiKeys: { alice: "key-alice", bob: "key-bob" },
    });
    register(api);
    const beforePrompt = makeHook(hooks, "before_prompt_build");
    const agentEnd = makeHook(hooks, "agent_end");

    await beforePrompt({ query: "a" }, { agentId: "alice" });
    agentEnd({ cursor: "1", last_turn_id: "t1" }, { agentId: "bob" });
    const recallBob = await toolsFor("bob").memory_recall.execute({ query: "b" });
    expect(toolJson(recallBob)).toEqual(RECALL_RESPONSE);
    await memoryServer.waitForRequests(3);

    expect(memoryServer.requests.map((request) => request.headers["x-api-key"])).toEqual([
      "key-alice",
      "key-bob",
      "key-bob",
    ]);

    for (const protoKey of ["toString", "__proto__", "constructor"]) {
      const beforePromptIndex = memoryServer.requests.length;
      await beforePrompt({ query: "x" }, { agentId: protoKey });
      await memoryServer.waitForRequests(beforePromptIndex + 1);
      expect(
        memoryServer.requests[beforePromptIndex].headers["x-api-key"],
      ).toBe("secret-key");

      const toolIndex = memoryServer.requests.length;
      await toolsFor(protoKey).memory_recall.execute({ query: "y" });
      await memoryServer.waitForRequests(toolIndex + 1);
      expect(memoryServer.requests[toolIndex].headers["x-api-key"]).toBe(
        "secret-key",
      );

      const watermarkIndex = memoryServer.requests.length;
      agentEnd({ cursor: "2", last_turn_id: "t2" }, { agentId: protoKey });
      await memoryServer.waitForRequests(watermarkIndex + 1);
      expect(memoryServer.requests[watermarkIndex].path).toBe(
        "/v1/watermarks/openclaw",
      );
      expect(memoryServer.requests[watermarkIndex].headers["x-api-key"]).toBe(
        "secret-key",
      );
    }
  });

  it("serializes agent_end watermark writes per agent key without blocking other keys", async () => {
    memoryServer.responder = (record) =>
      record.method === "PUT"
        ? { delayMs: 100, body: { ok: true } }
        : defaultResponder(record);
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
      apiKeys: { alice: "key-alice", bob: "key-bob" },
    });
    register(api);
    const agentEnd = makeHook(hooks, "agent_end");

    agentEnd(
      { cursor: "2026-01-01T00:00:00.000Z", last_turn_id: "alice-1" },
      { agentId: "alice" },
    );
    agentEnd(
      { cursor: "2026-01-01T00:00:01.000Z", last_turn_id: "alice-2" },
      { agentId: "alice" },
    );
    agentEnd(
      { cursor: "2026-01-01T00:00:00.000Z", last_turn_id: "bob-1" },
      { agentId: "bob" },
    );
    agentEnd(
      { cursor: "2026-01-01T00:00:01.000Z", last_turn_id: "bob-2" },
      { agentId: "bob" },
    );
    await memoryServer.waitForRequests(4);

    expect(memoryServer.maxActiveWatermarkRequests).toBe(2);
    for (const [key, turns] of [
      ["key-alice", ["alice-1", "alice-2"]],
      ["key-bob", ["bob-1", "bob-2"]],
    ] as const) {
      expect(
        memoryServer.requests
          .filter((request) => request.headers["x-api-key"] === key)
          .map((request) => (request.body as Record<string, string>).last_turn_id),
      ).toEqual(turns);
    }
  });

  it("defaults agent_end watermark cursor to an ISO-8601 UTC timestamp", async () => {
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    const agentEnd = makeHook(hooks, "agent_end");

    const before = Date.now();
    agentEnd({ last_turn_id: "turn-auto" });
    const after = Date.now();
    await memoryServer.waitForRequests(1);

    const body = memoryServer.requests[0].body as Record<string, string>;
    expect(Object.keys(body)).toEqual(["cursor", "last_turn_id"]);
    expect(body.last_turn_id).toBe("turn-auto");
    expect(body.cursor).not.toBe("1");
    expect(new Date(body.cursor).toISOString()).toBe(body.cursor);
    const timestamp = Date.parse(body.cursor);
    expect(timestamp).toBeGreaterThanOrEqual(before);
    expect(timestamp).toBeLessThanOrEqual(after);
  });

  it("serializes agent_end watermark writes without reordering", async () => {
    memoryServer.responder = (record) =>
      record.method === "PUT"
        ? { delayMs: 100, body: { ok: true } }
        : defaultResponder(record);
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    const agentEnd = makeHook(hooks, "agent_end");

    agentEnd({ cursor: "2026-01-01T00:00:00.000Z", last_turn_id: "turn-1" });
    agentEnd({ cursor: "2026-01-01T00:00:01.000Z", last_turn_id: "turn-2" });
    await memoryServer.waitForRequests(2);

    expect(memoryServer.maxActiveWatermarkRequests).toBe(1);
    expect(memoryServer.requests.map((request) => request.body)).toEqual([
      { cursor: "2026-01-01T00:00:00.000Z", last_turn_id: "turn-1" },
      { cursor: "2026-01-01T00:00:01.000Z", last_turn_id: "turn-2" },
    ]);
  });

  it.each(["http_500", "connection_refused", "timeout"])(
    "before_prompt_build fails open on %s",
    async (mode) => {
      let baseUrl = memoryServer.baseUrl;
      if (mode === "http_500") {
        memoryServer.responder = () => ({
          status: 500,
          body: { error: { code: "internal", message: "boom" } },
        });
      } else if (mode === "timeout") {
        memoryServer.responder = () => ({ body: RECALL_RESPONSE, delayMs: 1200 });
      } else {
        baseUrl = await closedPortUrl();
      }
      const { api, hooks } = makeApi({ baseUrl, apiKey: "secret-key" });
      register(api);
      const beforePrompt = makeHook(hooks, "before_prompt_build");

      const started = Date.now();
      expect(await beforePrompt({ query: "q" })).toBeUndefined();
      expect(Date.now() - started).toBeLessThan(mode === "timeout" ? 1100 : 1000);
    },
  );

  it("agent_end is non-blocking and fails open on errors", async () => {
    memoryServer.responder = () => ({
      status: 500,
      body: { error: { code: "internal", message: "boom" } },
    });
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    const agentEnd = makeHook(hooks, "agent_end");

    const started = Date.now();
    expect(agentEnd({ cursor: "1", last_turn_id: "turn-1" })).toBeUndefined();
    expect(Date.now() - started).toBeLessThan(100);
    await memoryServer.waitForRequests(1);
    expect(memoryServer.requests[0].method).toBe("PUT");
    expect(memoryServer.requests[0].path).toBe("/v1/watermarks/openclaw");

    const refusedApi = makeApi({
      baseUrl: await closedPortUrl(),
      apiKey: "secret-key",
    });
    register(refusedApi.api);
    const refusedAgentEnd = makeHook(refusedApi.hooks, "agent_end");
    const refusedStarted = Date.now();
    expect(refusedAgentEnd({ cursor: "2", last_turn_id: "turn-2" })).toBeUndefined();
    expect(Date.now() - refusedStarted).toBeLessThan(100);

    memoryServer.responder = () => ({ body: RECALL_RESPONSE, delayMs: 1200 });
    const timeoutApi = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(timeoutApi.api);
    const timeoutAgentEnd = makeHook(timeoutApi.hooks, "agent_end");
    const timeoutStarted = Date.now();
    expect(timeoutAgentEnd({ cursor: "3", last_turn_id: "turn-3" })).toBeUndefined();
    expect(Date.now() - timeoutStarted).toBeLessThan(100);
    await memoryServer.waitForRequests(2);
    await new Promise((resolve) => setTimeout(resolve, 900));
  });

  const invalidIdCases: Array<[string, Record<string, unknown>]> = [
    ["memory_update", { id: null }],
    ["memory_forget", { id: 42 }],
  ];

  it.each(invalidIdCases)(
    "%s rejects invalid id %j without HTTP calls",
    async (toolName, params) => {
      const { api, tools } = makeApi({
        baseUrl: memoryServer.baseUrl,
        apiKey: "secret-key",
      });
      register(api);

      const result = await tools[toolName].execute(params);
      expect(toolJson(result)).toEqual({
        error: {
          code: "invalid_input",
          message: "id must be a non-empty string",
        },
      });
      expect(memoryServer.requests).toEqual([]);
    },
  );

  const invalidReadCases: Array<[Record<string, unknown>, string]> = [
    [{}, "exactly one of id or path is required"],
    [{ id: "   " }, "exactly one of id or path is required"],
    [{ path: "   " }, "exactly one of id or path is required"],
    [
      { id: "note-1", path: "semantic/user.md" },
      "provide either id or path, not both",
    ],
  ];

  it.each(invalidReadCases)(
    "memory_read rejects invalid target %j without HTTP calls",
    async (params, message) => {
      const { api, tools } = makeApi({
        baseUrl: memoryServer.baseUrl,
        apiKey: "secret-key",
      });
      register(api);

      const result = await tools.memory_read.execute(params);
      expect(toolJson(result)).toEqual({
        error: { code: "invalid_input", message },
      });
      expect(memoryServer.requests).toEqual([]);
    },
  );

  it("maps memory_list, memory_grep, and path/range memory_read to REST endpoints", async () => {
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const listed = await tools.memory_list.execute({
      category: "semantic",
      glob: "**/*.md",
      status: "active",
      include_invalid: true,
      scope: "private",
      sort: "path_asc",
      limit: 10,
      cursor: "opaque",
    });
    expect(toolJson(listed)).toEqual(LIST_RESPONSE);

    const listedDefault = await tools.memory_list.execute({});
    expect(toolJson(listedDefault)).toEqual(LIST_RESPONSE);

    const found = await tools.memory_grep.execute({
      query: "tea",
      regex: false,
      case_sensitive: true,
      category: "semantic",
      glob: "*.md",
      include_invalid: false,
      scope: "private",
      context_lines: 1,
      max_matches: 5,
    });
    expect(toolJson(found)).toEqual(GREP_RESPONSE);

    const byPath = await tools.memory_read.execute({
      id: "",
      path: "semantic/user.md",
      start_line: 1,
      end_line: 2,
      confirm: true,
      character: "alice",
    });
    expect(toolJson(byPath)).toEqual(RANGE_READ_RESPONSE);

    const byIdRange = await tools.memory_read.execute({
      id: "note-1",
      start_line: 2,
      end_line: 5,
    });
    expect(toolJson(byIdRange)).toEqual(NOTE_RESPONSE);

    expect(
      memoryServer.requests.map((request) => [request.method, request.path]),
    ).toEqual([
      [
        "GET",
        "/v1/notes?category=semantic&glob=**%2F*.md&status=active&include_invalid=true&scope=private&sort=path_asc&limit=10&cursor=opaque",
      ],
      ["GET", "/v1/notes"],
      ["POST", "/v1/grep"],
      [
        "GET",
        "/v1/notes/by-path?path=semantic%2Fuser.md&start_line=1&end_line=2&confirm=true&character=alice",
      ],
      ["GET", "/v1/notes/note-1?start_line=2&end_line=5"],
    ]);
    expect(memoryServer.requests[2].body).toEqual({
      query: "tea",
      regex: false,
      case_sensitive: true,
      category: "semantic",
      glob: "*.md",
      include_invalid: false,
      scope: "private",
      context_lines: 1,
      max_matches: 5,
    });
  });

  it("keeps legacy client read signatures and rejects ambiguous targets", async () => {
    const client = new YuiMemoryClient({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });

    expect(await client.read("note-1", true, "alice")).toEqual(NOTE_RESPONSE);
    expect(
      await client.readByPath("semantic/user.md", { start_line: 1 }),
    ).toEqual(RANGE_READ_RESPONSE);
    expect(await client.listNotes({ limit: 2 })).toEqual(LIST_RESPONSE);
    expect(await client.grep({ query: "tea" })).toEqual(GREP_RESPONSE);

    await expect(client.read({})).rejects.toMatchObject({
      name: "YuiMemoryError",
      code: "invalid_input",
    });
    await expect(
      client.read({ id: "note-1", path: "semantic/user.md" }),
    ).rejects.toMatchObject({
      name: "YuiMemoryError",
      code: "invalid_input",
    });
    expect(memoryServer.requests.map((request) => request.path)).toEqual([
      "/v1/notes/note-1?confirm=true&character=alice",
      "/v1/notes/by-path?path=semantic%2Fuser.md&start_line=1",
      "/v1/notes?limit=2",
      "/v1/grep",
    ]);
  });

  it("returns structured error JSON from tool execute on HTTP errors", async () => {
    memoryServer.responder = () => ({
      status: 500,
      body: { error: { code: "internal", message: "boom" } },
    });
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const result = await tools.memory_recall.execute({ query: "q" });
    expect(toolJson(result)).toEqual({
      error: { code: "http_500", message: "internal: boom" },
    });
  });

  it("returns invalid_response error JSON for malformed JSON bodies", async () => {
    memoryServer.responder = () => ({ raw: "not json" });
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const result = await tools.memory_recall.execute({ query: "q" });
    const parsed = toolJson(result) as { error: { code: string; message: string } };
    expect(parsed.error.code).toBe("invalid_response");
    expect(typeof parsed.error.message).toBe("string");
  });

  it("accepts the two-argument tool execute signature", async () => {
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const result = await tools.memory_recall.execute("call-1", { query: "hello" });
    expect(toolJson(result)).toEqual(RECALL_RESPONSE);
    expect(memoryServer.requests[0].raw).toBe('{"query":"hello"}');
  });

  it("accepts the three-argument tool execute signature", async () => {
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const result = await tools.memory_recall.execute(
      "call-3",
      { query: "hello" },
      new AbortController().signal,
    );
    expect(toolJson(result)).toEqual(RECALL_RESPONSE);
    expect(memoryServer.requests[0].raw).toBe('{"query":"hello"}');
  });

  it("ignores array-shaped tool parameters", async () => {
    const { api, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const result = await tools.memory_recall.execute([{ query: "hello" }]);
    expect(toolJson(result)).toEqual(RECALL_RESPONSE);
    expect(memoryServer.requests[0].raw).toBe("{}");
  });

  it("rejects non-http base URLs", () => {
    for (const baseUrl of [
      "ftp://127.0.0.1:8080",
      "file:///tmp/vault",
      "not-a-url",
    ]) {
      expect(
        () => new YuiMemoryClient({ baseUrl, apiKey: "secret-key" }),
      ).toThrow("yui-memory baseUrl must be an http:// or https:// URL");
    }
  });

  it("does not follow redirects or forward the API key", async () => {
    const target = new FakeMemoryServer();
    await target.start();
    try {
      memoryServer.responder = () => ({
        status: 302,
        headers: { Location: `${target.baseUrl}/v1/recall` },
        body: {},
      });
      const client = new YuiMemoryClient({
        baseUrl: memoryServer.baseUrl,
        apiKey: "secret-key",
      });
      await expect(client.recall({ query: "q" })).rejects.toMatchObject({
        name: "YuiMemoryError",
        code: "connection_error",
      });
      expect(target.requests).toEqual([]);
    } finally {
      await target.stop();
    }
  });

  it("maps all five tool wrappers to exact REST endpoints", async () => {
    let deleteCalls = 0;
    memoryServer.responder = (record) => {
      if (record.method === "DELETE") {
        deleteCalls += 1;
        return {
          body: {
            id: "note-1",
            rel_path: "semantic/user.md",
            hard_deleted: deleteCalls === 2,
          },
        };
      }
      return defaultResponder(record);
    };
    const { api, hooks, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    expect(hooks.before_prompt_build).toHaveLength(1);

    const recall = await tools.memory_recall.execute({
      query: "hello",
      scope: "private",
      max_tokens: 512,
    });
    expect(toolJson(recall)).toEqual(RECALL_RESPONSE);
    const read = await tools.memory_read.execute({
      id: "note-1",
      confirm: true,
      character: "alice",
    });
    expect(toolJson(read)).toEqual(NOTE_RESPONSE);
    const write = await tools.memory_write.execute({
      category: "semantic",
      title: "T",
      body: "B",
      tags: ["x"],
      supersedes: ["old"],
    });
    expect(toolJson(write)).toEqual(NOTE_RESPONSE);
    const update = await tools.memory_update.execute({
      id: "note-1",
      mode: "append",
      body: "more",
    });
    expect(toolJson(update)).toEqual(NOTE_RESPONSE);
    const softForget = await tools.memory_forget.execute({ id: "note-1" });
    expect(toolJson(softForget)).toEqual({
      id: "note-1",
      rel_path: "semantic/user.md",
      hard_deleted: false,
    });
    const hardForget = await tools.memory_forget.execute({
      id: "note-1",
      hard_delete: true,
    });
    expect(toolJson(hardForget)).toEqual({
      id: "note-1",
      rel_path: "semantic/user.md",
      hard_deleted: true,
    });

    expect(
      memoryServer.requests.map((request) => [request.method, request.path]),
    ).toEqual([
      ["POST", "/v1/recall"],
      ["GET", "/v1/notes/note-1?confirm=true&character=alice"],
      ["POST", "/v1/notes"],
      ["PATCH", "/v1/notes/note-1"],
      ["DELETE", "/v1/notes/note-1?hard_delete=false"],
      ["DELETE", "/v1/notes/note-1?hard_delete=true"],
    ]);
    expect(memoryServer.requests[0].raw).toBe(
      '{"query":"hello","scope":"private","max_tokens":512}',
    );
    expect(memoryServer.requests[1].raw).toBe("");
    expect(memoryServer.requests[2].body).toEqual({
      category: "semantic",
      title: "T",
      body: "B",
      tags: ["x"],
      supersedes: ["old"],
    });
    expect(memoryServer.requests[3].body).toEqual({ mode: "append", body: "more" });
    expect(
      memoryServer.requests.every(
        (request) => request.headers["x-api-key"] === "secret-key",
      ),
    ).toBe(true);
  });

  const goldenFixture = JSON.parse(
    readFileSync(
      new URL("../../testdata/recall_format_golden.json", import.meta.url),
      "utf8",
    ),
  ) as {
    cases: Array<{
      name: string;
      now: string;
      timezone: string;
      data: unknown;
      expected: string;
    }>;
  };

  for (const tc of goldenFixture.cases) {
    it(`formats before_prompt_build matching shared golden vector: ${tc.name}`, async () => {
      memoryServer.responder = () => ({ body: tc.data });
      const { api, hooks } = makeApi({
        baseUrl: memoryServer.baseUrl,
        apiKey: "secret-key",
      });
      register(api, {
        timezone: tc.timezone,
        now: () => new Date(tc.now),
      });
      const beforePrompt = makeHook(hooks, "before_prompt_build");
      const context = await beforePrompt({ query: "q" });
      expect(context).toEqual({ prependContext: tc.expected });
    });
  }

  it("falls back to UTC when timezone is invalid", async () => {
    memoryServer.responder = () => ({
      body: {
        items: [
          {
            title: "Note",
            body: "Body",
            occurred_at: "2026-12-17T12:00:00Z",
          },
        ],
      },
    });
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api, {
      timezone: "Mars/Olympus",
      now: () => new Date("2026-12-18T12:00:00Z"),
    });
    const beforePrompt = makeHook(hooks, "before_prompt_build");
    expect(await beforePrompt({ query: "q" })).toEqual({
      prependContext: "## Note [2026-12-17 (1d ago)]\nBody",
    });
  });
});
