export const DEFAULT_TIMEOUT_MS = 800;

export class YuiMemoryError extends Error {
  constructor(
    public readonly code: string,
    message: string,
    public readonly status?: number,
  ) {
    super(message);
    this.name = "YuiMemoryError";
  }
}

export interface YuiMemoryClientOptions {
  baseUrl: string;
  apiKey: string;
  timeoutMs?: number;
}

export interface ListNotesParams {
  category?: string;
  glob?: string;
  status?: string;
  include_invalid?: boolean;
  scope?: string;
  sort?: string;
  limit?: number;
  cursor?: string;
}

export interface GrepRequest {
  query: string;
  regex?: boolean;
  case_sensitive?: boolean;
  category?: string;
  glob?: string;
  include_invalid?: boolean;
  scope?: string;
  context_lines?: number;
  max_matches?: number;
}

export interface ReadOptions {
  confirm?: boolean;
  character?: string;
  start_line?: number;
  end_line?: number;
}

export interface ReadRequest extends ReadOptions {
  id?: string;
  path?: string;
}

export class YuiMemoryClient {
  private readonly baseUrl: string;
  private readonly apiKey: string;
  private readonly timeoutMs: number;

  constructor(options: YuiMemoryClientOptions) {
    if (!options.baseUrl) {
      throw new Error("yui-memory baseUrl is required");
    }
    let parsed: URL;
    try {
      parsed = new URL(options.baseUrl);
    } catch {
      throw new Error("yui-memory baseUrl must be an http:// or https:// URL");
    }
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      throw new Error("yui-memory baseUrl must be an http:// or https:// URL");
    }
    this.baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.apiKey = options.apiKey;
    this.timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  }

  private async request<T = unknown>(
    method: string,
    path: string,
    body?: unknown,
    query?: Array<[string, string]>,
  ): Promise<T> {
    let url = `${this.baseUrl}${path}`;
    if (query && query.length > 0) {
      url += `?${new URLSearchParams(query).toString()}`;
    }
    const headers: Record<string, string> = {
      "X-API-Key": this.apiKey,
      Accept: "application/json",
    };
    if (body !== undefined) {
      headers["Content-Type"] = "application/json";
    }
    let response: Response;
    try {
      response = await fetch(url, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        redirect: "error",
        signal: AbortSignal.timeout(this.timeoutMs),
      });
    } catch (error) {
      const name = (error as { name?: string } | null)?.name;
      if (name === "TimeoutError" || name === "AbortError") {
        throw new YuiMemoryError("timeout", String(error));
      }
      throw new YuiMemoryError("connection_error", String(error));
    }
    if (!response.ok) {
      let message = response.statusText;
      try {
        const payload = (await response.json()) as {
          error?: { code?: string; message?: string };
        };
        if (payload?.error?.message) {
          message = `${payload.error.code ?? "error"}: ${payload.error.message}`;
        }
      } catch {
        // Non-JSON error body falls back to the HTTP status text.
      }
      throw new YuiMemoryError(`http_${response.status}`, message, response.status);
    }
    if (response.status === 204) {
      return {} as T;
    }
    try {
      return (await response.json()) as T;
    } catch (error) {
      throw new YuiMemoryError("invalid_response", `invalid JSON response: ${String(error)}`);
    }
  }

  recall(args: Record<string, unknown>): Promise<unknown> {
    return this.request("POST", "/v1/recall", args);
  }

  listNotes(params: ListNotesParams = {}): Promise<unknown> {
    const query: Array<[string, string]> = [];
    if (params.category) query.push(["category", params.category]);
    if (params.glob) query.push(["glob", params.glob]);
    if (params.status) query.push(["status", params.status]);
    if (params.include_invalid) query.push(["include_invalid", "true"]);
    if (params.scope) query.push(["scope", params.scope]);
    if (params.sort) query.push(["sort", params.sort]);
    if (params.limit !== undefined) query.push(["limit", String(params.limit)]);
    if (params.cursor) query.push(["cursor", params.cursor]);
    return this.request(
      "GET",
      "/v1/notes",
      undefined,
      query.length > 0 ? query : undefined,
    );
  }

  grep(payload: GrepRequest): Promise<unknown> {
    return this.request("POST", "/v1/grep", payload);
  }

  async read(
    idOrInput: string | ReadRequest,
    optsOrConfirm: ReadOptions | boolean = {},
    character?: string,
  ): Promise<unknown> {
    if (typeof idOrInput === "string") {
      const opts: ReadOptions =
        typeof optsOrConfirm === "boolean"
          ? { confirm: optsOrConfirm, character }
          : optsOrConfirm;
      return this.readNote({ ...opts, id: idOrInput });
    }
    return this.readNote(idOrInput);
  }

  readNote(input: ReadRequest): Promise<unknown> {
    return this.readRequest(input);
  }

  readByPath(path: string, opts: ReadOptions = {}): Promise<unknown> {
    return this.readNote({ ...opts, path });
  }

  private async readRequest(input: ReadRequest): Promise<unknown> {
    const id = typeof input.id === "string" ? input.id.trim() : "";
    const relPath = typeof input.path === "string" ? input.path.trim() : "";
    const hasId = id.length > 0;
    const hasPath = relPath.length > 0;
    if (hasId === hasPath) {
      throw new YuiMemoryError(
        "invalid_input",
        hasId
          ? "provide either id or path, not both"
          : "exactly one of id or path is required",
      );
    }
    const query: Array<[string, string]> = [];
    let path: string;
    if (hasPath) {
      query.push(["path", relPath]);
      path = "/v1/notes/by-path";
    } else {
      path = `/v1/notes/${encodeURIComponent(id)}`;
    }
    if (input.start_line !== undefined) {
      query.push(["start_line", String(input.start_line)]);
    }
    if (input.end_line !== undefined) {
      query.push(["end_line", String(input.end_line)]);
    }
    if (input.confirm) query.push(["confirm", "true"]);
    if (input.character) query.push(["character", input.character]);
    return this.request("GET", path, undefined, query);
  }

  write(args: Record<string, unknown>): Promise<unknown> {
    return this.request("POST", "/v1/notes", args);
  }

  update(id: string, args: Record<string, unknown>): Promise<unknown> {
    return this.request(
      "PATCH",
      `/v1/notes/${encodeURIComponent(id)}`,
      args,
    );
  }

  forget(id: string, hardDelete = false): Promise<unknown> {
    return this.request(
      "DELETE",
      `/v1/notes/${encodeURIComponent(id)}`,
      undefined,
      [["hard_delete", hardDelete ? "true" : "false"]],
    );
  }

  putWatermark(
    source: string,
    cursor: string,
    lastTurnId: string,
  ): Promise<unknown> {
    return this.request(
      "PUT",
      `/v1/watermarks/${encodeURIComponent(source)}`,
      { cursor, last_turn_id: lastTurnId },
    );
  }
}
