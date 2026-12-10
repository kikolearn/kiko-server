/**
 * Langfuse tracing through OpenTelemetry: ONE trace per goal.
 *
 *   lesson-agent (root span = the trace: the goal in, the plan out, total cost)
 *   ├── turn 1      generation: model, tokens in/out (and cached), cost in US dollars
 *   ├── who_am_i    span: one tool call (how long, ok or error)
 *   ├── list_classes
 *   ├── turn 2      generation
 *   ├── create_quiz_set
 *   └── …
 *
 * The spans go to Langfuse's OTLP endpoint (POST /api/public/otel/v1/traces) as OTLP/HTTP JSON,
 * the same way kiko-server sends its own traces (telemetry.go). The server traces each tool call
 * on its side separately.
 *
 * Privacy: the teacher's goal and the quiz/tour content are sent (they are the teacher's own
 * lesson material). Tool results that name the teacher are sent as sizes only (TRACE_CONTENT_TOOLS
 * in settings.ts), and the tools that touch students' writing are blocked, so no student names
 * or essays can reach Langfuse.
 */

import { randomBytes } from "node:crypto";
import { DEFAULT_LANGFUSE_URL, MAX_TRACE_TEXT, PRICES_PER_MTOK } from "./settings.js";

type Value = string | number | boolean;

interface Span {
  spanId: string;
  parentSpanId?: string;
  name: string;
  start: Date;
  end?: Date;
  attributes: Record<string, Value>;
  error?: string;
}

export interface LangfuseKeys {
  publicKey?: string;
  secretKey?: string;
  baseUrl?: string;
}

export interface TurnUsage {
  model: string;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
}

export class Trace {
  readonly traceId = hex(16);
  private readonly spans: Span[] = [];
  private readonly root: Span;
  private readonly open = new Map<string, Span>();

  constructor(
    private readonly keys: LangfuseKeys,
    info: { name: string; input: string; userId?: string; sessionId?: string; metadata?: Record<string, unknown> },
  ) {
    this.root = {
      spanId: hex(8),
      name: info.name,
      start: new Date(),
      attributes: {
        "langfuse.trace.name": info.name,
        "langfuse.trace.input": info.input,
        "langfuse.observation.input": info.input,
        "langfuse.observation.type": "agent",
        ...(info.userId ? { "langfuse.user.id": info.userId } : {}),
        ...(info.sessionId ? { "langfuse.session.id": info.sessionId } : {}),
        ...flat("langfuse.trace.metadata.", info.metadata),
      },
    };
    this.spans.push(this.root);
  }

  /** Is Langfuse set up (both keys present)? Without it nothing is sent. */
  get enabled(): boolean {
    return !!(this.keys.publicKey && this.keys.secretKey);
  }

  /** Who the run is for, once known (the teacher's user id, never their name). */
  setUser(userId: string): void {
    this.root.attributes["langfuse.user.id"] = userId;
  }

  /** One model turn: tokens and cost. */
  generation(name: string, start: Date, end: Date, usage: TurnUsage, extra: { stopReason?: string | null } = {}): void {
    const cost = turnCost(usage);
    this.spans.push({
      spanId: hex(8),
      parentSpanId: this.root.spanId,
      name,
      start,
      end,
      attributes: {
        "langfuse.observation.type": "generation",
        "langfuse.observation.model.name": usage.model,
        "langfuse.observation.usage_details": JSON.stringify({
          input: usage.inputTokens,
          output: usage.outputTokens,
          cache_read_input_tokens: usage.cacheReadTokens,
          cache_creation_input_tokens: usage.cacheWriteTokens,
        }),
        ...(cost ? { "langfuse.observation.cost_details": JSON.stringify(cost) } : {}),
        ...(extra.stopReason ? { "langfuse.observation.metadata.stop_reason": extra.stopReason } : {}),
      },
    });
  }

  /** A tool call starts (its id is the model's tool_use id). */
  toolStart(id: string, tool: string, input?: unknown): void {
    if (this.open.has(id)) return;
    const span: Span = {
      spanId: hex(8),
      parentSpanId: this.root.spanId,
      name: tool,
      start: new Date(),
      attributes: { "langfuse.observation.type": "tool", ...(input !== undefined ? { "langfuse.observation.input": clip(input) } : {}) },
    };
    this.open.set(id, span);
    this.spans.push(span);
  }

  /** A tool call ends: its result (or only its size), and an error if it failed or was refused. */
  toolEnd(id: string, output: { text?: string; size?: number; error?: string }): void {
    const span = this.open.get(id);
    if (!span) return;
    this.open.delete(id);
    span.end = new Date();
    if (output.text !== undefined) span.attributes["langfuse.observation.output"] = clip(output.text);
    if (output.size !== undefined) span.attributes["langfuse.observation.metadata.result_chars"] = output.size;
    if (output.error) span.error = output.error.slice(0, 500);
  }

  /** The end of the run: the plan, the totals, and an error if it stopped early. */
  finish(output: string, totals: Record<string, unknown>, error?: string): void {
    this.root.end = new Date();
    this.root.attributes["langfuse.trace.output"] = output;
    this.root.attributes["langfuse.observation.output"] = output;
    Object.assign(this.root.attributes, flat("langfuse.trace.metadata.", totals));
    if (error) this.root.error = error;
    for (const span of this.open.values()) span.end ??= new Date();
  }

  /** Send every span to Langfuse in one request. Never throws: a tracing problem must not lose the plan. */
  async send(fetchFn: typeof fetch = fetch): Promise<{ ok: boolean; status?: number; problem?: string }> {
    if (!this.enabled) return { ok: false, problem: "Langfuse keys not set" };
    const base = (this.keys.baseUrl || DEFAULT_LANGFUSE_URL).replace(/\/$/, "");
    try {
      const response = await fetchFn(`${base}/api/public/otel/v1/traces`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: this.auth(),
          // Langfuse's v4 data model: the trace shows up straight away.
          "x-langfuse-ingestion-version": "4",
        },
        body: JSON.stringify(this.otlp()),
      });
      if (response.status >= 300) return { ok: false, status: response.status, problem: (await response.text()).slice(0, 300) };
      return { ok: true, status: response.status };
    } catch (error) {
      return { ok: false, problem: String(error) };
    }
  }

  /** The URL of this trace in Langfuse. Langfuse's pages need the project in the address, so we ask
   * Langfuse which project these keys belong to (GET /api/public/projects; a key pair has one project). */
  async link(fetchFn: typeof fetch = fetch): Promise<string> {
    const base = (this.keys.baseUrl || DEFAULT_LANGFUSE_URL).replace(/\/$/, "");
    if (this.enabled) {
      try {
        const response = await fetchFn(`${base}/api/public/projects`, { headers: { Authorization: this.auth() } });
        const body = (await response.json()) as { data?: { id?: string }[] };
        const project = body.data?.[0]?.id;
        if (response.ok && project) return `${base}/project/${project}/traces/${this.traceId}`;
      } catch {
        // fall back to the short address below
      }
    }
    return `${base}/trace/${this.traceId}`;
  }

  private auth(): string {
    return `Basic ${Buffer.from(`${this.keys.publicKey}:${this.keys.secretKey}`).toString("base64")}`;
  }

  /** The spans in OTLP/HTTP JSON (OpenTelemetry's wire format). */
  otlp(): unknown {
    // Langfuse v4 wants the trace's own facts (name, user, session) on every span.
    const shared = Object.fromEntries(
      Object.entries(this.root.attributes).filter(
        ([k]) => k === "langfuse.trace.name" || k === "langfuse.user.id" || k === "langfuse.session.id",
      ),
    );
    return {
      resourceSpans: [
        {
          resource: { attributes: [attr("service.name", "kiko-lesson-agent")] },
          scopeSpans: [
            {
              scope: { name: "kiko-lesson-agent" },
              spans: this.spans.map((s) => ({
                traceId: this.traceId,
                spanId: s.spanId,
                ...(s.parentSpanId ? { parentSpanId: s.parentSpanId } : {}),
                name: s.name,
                kind: s.parentSpanId ? 3 : 1, // 3 = CLIENT (we call the model or a tool), 1 = INTERNAL
                startTimeUnixNano: nanos(s.start),
                endTimeUnixNano: nanos(s.end ?? new Date()),
                attributes: Object.entries({
                  ...shared,
                  ...s.attributes,
                  "langfuse.observation.level": s.error ? "ERROR" : "DEFAULT",
                  ...(s.error ? { "langfuse.observation.status_message": s.error } : {}),
                }).map(([k, v]) => attr(k, v)),
                status: s.error ? { code: 2, message: s.error } : { code: 1 },
              })),
            },
          ],
        },
      ],
    };
  }
}

/** A turn's cost in US dollars from the price list, or null for a model not on it. */
export function turnCost(u: TurnUsage): { input: number; output: number; cache_read: number; cache_write: number; total: number } | null {
  const price = PRICES_PER_MTOK[u.model];
  if (!price) return null;
  const m = 1_000_000;
  const input = (u.inputTokens * price.input) / m;
  const output = (u.outputTokens * price.output) / m;
  const cache_read = (u.cacheReadTokens * price.cacheRead) / m;
  const cache_write = (u.cacheWriteTokens * price.cacheWrite) / m;
  return { input, output, cache_read, cache_write, total: input + output + cache_read + cache_write };
}

function clip(value: unknown): string {
  const text = typeof value === "string" ? value : JSON.stringify(value);
  return text.length > MAX_TRACE_TEXT ? `${text.slice(0, MAX_TRACE_TEXT)}…` : text;
}

function flat(prefix: string, fields: Record<string, unknown> | undefined): Record<string, Value> {
  const out: Record<string, Value> = {};
  for (const [k, v] of Object.entries(fields ?? {})) {
    if (v === undefined || v === null) continue;
    out[prefix + k] = typeof v === "string" || typeof v === "number" || typeof v === "boolean" ? v : JSON.stringify(v);
  }
  return out;
}

const hex = (bytes: number): string => randomBytes(bytes).toString("hex");
const nanos = (d: Date): string => `${BigInt(d.getTime()) * 1_000_000n}`;

function attr(key: string, value: Value) {
  return {
    key,
    value:
      typeof value === "string"
        ? { stringValue: value }
        : typeof value === "boolean"
          ? { boolValue: value }
          : Number.isInteger(value)
            ? { intValue: String(value) }
            : { doubleValue: value },
  };
}
