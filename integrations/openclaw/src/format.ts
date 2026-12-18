const ISO_AWARE_RE =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/i;
const CLOSED_STATUSES = new Set(["completed", "cancelled"]);

export type RecallItemLike = {
  title?: unknown;
  body?: unknown;
  occurred_at?: unknown;
  due_at?: unknown;
  status?: unknown;
  redacted?: unknown;
};

export type RecallPayload = {
  items?: RecallItemLike[];
};

export function resolveTimezone(raw?: string): string {
  const candidate = (raw ?? "").trim();
  if (!candidate || candidate.toUpperCase() === "UTC") {
    return "UTC";
  }
  try {
    new Intl.DateTimeFormat("en-CA", { timeZone: candidate }).format(new Date(0));
    return candidate;
  } catch {
    return "UTC";
  }
}

function parseIsoAwareMs(raw: unknown): number | null {
  if (typeof raw !== "string") return null;
  const text = raw.trim();
  if (!ISO_AWARE_RE.test(text)) return null;
  const ms = Date.parse(text);
  return Number.isFinite(ms) ? ms : null;
}

function formatDateInTimezone(ms: number, timeZone: string): string {
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(new Date(ms));
  const year = parts.find((p) => p.type === "year")?.value ?? "";
  const month = parts.find((p) => p.type === "month")?.value ?? "";
  const day = parts.find((p) => p.type === "day")?.value ?? "";
  return `${year}-${month}-${day}`;
}

function formatDurationUnit(absSeconds: number): string {
  if (absSeconds < 3600) return `${Math.trunc(absSeconds / 60)}min`;
  if (absSeconds < 86400) return `${Math.trunc(absSeconds / 3600)}h`;
  return `${Math.trunc(absSeconds / 86400)}d`;
}

function formatOccurred(occurredMs: number, nowMs: number, timeZone: string): string {
  const dateStr = formatDateInTimezone(occurredMs, timeZone);
  const deltaS = Math.trunc((nowMs - occurredMs) / 1000);
  if (deltaS < 0) return dateStr;
  if (deltaS < 60) return `${dateStr} (just now)`;
  return `${dateStr} (${formatDurationUnit(deltaS)} ago)`;
}

function formatDue(
  dueMs: number,
  status: string,
  nowMs: number,
  timeZone: string,
): string {
  const dateStr = formatDateInTimezone(dueMs, timeZone);
  const normStatus = status.trim().toLowerCase();
  if (CLOSED_STATUSES.has(normStatus)) {
    return `${normStatus}, ${dateStr}`;
  }
  const deltaS = Math.trunc((dueMs - nowMs) / 1000);
  if (Math.abs(deltaS) < 60) return `due ${dateStr} (due now)`;
  if (deltaS > 0) return `due ${dateStr} (in ${formatDurationUnit(deltaS)})`;
  return `**overdue ${formatDurationUnit(-deltaS)}** (due ${dateStr})`;
}

export function formatRecall(
  data: unknown,
  now: Date = new Date(),
  timeZone = "UTC",
): string {
  const items = (data as RecallPayload | null)?.items;
  if (!Array.isArray(items)) return "";
  const nowMs = now.getTime();
  const tz = resolveTimezone(timeZone);
  const parts: string[] = [];
  for (const item of items) {
    if (!item || typeof item !== "object") continue;
    const title = typeof item.title === "string" ? item.title : "";
    const body = typeof item.body === "string" ? item.body : "";
    const metaParts: string[] = [];
    const occurredMs = parseIsoAwareMs(item.occurred_at);
    if (occurredMs !== null) {
      metaParts.push(formatOccurred(occurredMs, nowMs, tz));
    }
    const dueMs = parseIsoAwareMs(item.due_at);
    if (dueMs !== null) {
      const status = typeof item.status === "string" ? item.status : "";
      metaParts.push(formatDue(dueMs, status, nowMs, tz));
    }
    const meta = metaParts.join("; ");
    if (title) {
      const header = meta ? `## ${title} [${meta}]` : `## ${title}`;
      parts.push(body ? `${header}\n${body}` : header);
    } else if (body) {
      parts.push(meta ? `[${meta}]\n${body}` : body);
    }
  }
  return parts.join("\n\n");
}
