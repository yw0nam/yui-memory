import { readFileSync } from "node:fs";
import { createServer, type IncomingHttpHeaders, type Server } from "node:http";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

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

function makeApi(config: Record<string, unknown> = {}) {
  const hooks: Hooks = {};
  const tools: Record<string, PluginTool> = {};
  const api: PluginApi = {
    config,
    on(event, handler) {
      (hooks[event] ??= []).push(handler);
    },
    registerTool(tool) {
      tools[tool.name] = tool;
    },
  };
  return { api, hooks, tools };
}

function makeHook(hooks: Hooks, event: string) {
  const handlers = hooks[event] ?? [];
  expect(handlers).toHaveLength(1);
  return handlers[0];
}

let memoryServer: FakeMemoryServer;

beforeEach(async () => {
  memoryServer = new FakeMemoryServer();
  await memoryServer.start();
});

afterEach(async () => {
  await memoryServer.stop();
});

describe("openclaw plugin contract", () => {
  it("declares a memory plugin manifest", () => {
    const manifest = JSON.parse(
      readFileSync(new URL("../openclaw.plugin.json", import.meta.url), "utf-8"),
    );
    expect(manifest.id).toBe("yui-memory");
    expect(manifest.kind).toBe("memory");
    expect(manifest.memoryBackends).toBe(true);
  });

  it("exposes default plugin metadata and registers hooks and five tools", () => {
    expect(plugin.id).toBe("yui-memory");
    expect(plugin.kind).toBe("memory");
    expect(typeof plugin.register).toBe("function");

    const { api, hooks, tools } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);
    expect(Object.keys(hooks).sort()).toEqual(["agent_end", "before_prompt_build"]);
    expect(Object.keys(tools)).toEqual([
      "memory_recall",
      "memory_read",
      "memory_write",
      "memory_update",
      "memory_forget",
    ]);
  });

  it("runs turn hooks in order with exact wire payloads and headers", async () => {
    const { api, hooks } = makeApi({
      baseUrl: memoryServer.baseUrl,
      apiKey: "secret-key",
    });
    register(api);

    const beforePrompt = makeHook(hooks, "before_prompt_build");
    const context = await beforePrompt({ query: "what do I like?" });
    expect(context).toBe("## User\nLikes tea.");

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
      expect(await beforePrompt({ query: "q" })).toBe("");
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
    ["memory_read", {}],
    ["memory_read", { id: "   " }],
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
      expect(JSON.parse(String(result))).toEqual({
        error: {
          code: "invalid_input",
          message: "id must be a non-empty string",
        },
      });
      expect(memoryServer.requests).toEqual([]);
    },
  );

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
    expect(JSON.parse(String(result))).toEqual({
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
    const parsed = JSON.parse(String(result));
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
    expect(JSON.parse(String(result))).toEqual(RECALL_RESPONSE);
    expect(memoryServer.requests[0].raw).toBe('{"query":"hello"}');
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
    expect(JSON.parse(String(recall))).toEqual(RECALL_RESPONSE);
    const read = await tools.memory_read.execute({
      id: "note-1",
      confirm: true,
      character: "alice",
    });
    expect(JSON.parse(String(read))).toEqual(NOTE_RESPONSE);
    const write = await tools.memory_write.execute({
      category: "semantic",
      title: "T",
      body: "B",
      tags: ["x"],
      supersedes: ["old"],
    });
    expect(JSON.parse(String(write))).toEqual(NOTE_RESPONSE);
    const update = await tools.memory_update.execute({
      id: "note-1",
      mode: "append",
      body: "more",
    });
    expect(JSON.parse(String(update))).toEqual(NOTE_RESPONSE);
    const softForget = await tools.memory_forget.execute({ id: "note-1" });
    expect(JSON.parse(String(softForget))).toEqual({
      id: "note-1",
      rel_path: "semantic/user.md",
      hard_deleted: false,
    });
    const hardForget = await tools.memory_forget.execute({
      id: "note-1",
      hard_delete: true,
    });
    expect(JSON.parse(String(hardForget))).toEqual({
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
});
