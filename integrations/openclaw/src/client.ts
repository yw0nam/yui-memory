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

  read(id: string, confirm = false, character?: string): Promise<unknown> {
    const query: Array<[string, string]> = [];
    if (confirm) query.push(["confirm", "true"]);
    if (character) query.push(["character", character]);
    return this.request(
      "GET",
      `/v1/notes/${encodeURIComponent(id)}`,
      undefined,
      query.length > 0 ? query : undefined,
    );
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
