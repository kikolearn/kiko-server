/**
 * A pretend kiko-server for tests: a small MCP server (Streamable HTTP, JSON answers) on a
 * localhost port. It offers the REAL tool list (../../shared/tools.json, the server's published
 * interface), so the agent sees the same names and input schemas as with a real server, and keeps
 * quiz sets and tours in memory. Only the tools the test script uses do anything.
 */

import { readFileSync } from "node:fs";
import { createServer, type Server } from "node:http";

type Row = Record<string, any>;

/** The real server's tool definitions. */
const TOOLS: Row[] = JSON.parse(readFileSync(new URL("../../../shared/tools.json", import.meta.url), "utf8"));

export const TEACHER_TOKEN = "tok-teacher";
export const CLASS_ID = "00000000-0000-4000-8000-00000000b1a0";
export const OLD_TOUR_ID = "tour-old";

export class FakeKiko {
  readonly base = "https://kiko.test";
  readonly quizSets = new Map<string, Row>();
  readonly tours = new Map<string, Row>([[OLD_TOUR_ID, { id: OLD_TOUR_ID, title: "An older tour", level: "A2", stops: [] }]]);
  /** Every tool call that reached the server (refused ones never do). */
  readonly calls: { tool: string; args: Row }[] = [];
  private server: Server | null = null;
  private next = 1;

  async start(): Promise<string> {
    this.server = createServer((req, res) => {
      let raw = "";
      req.on("data", (chunk) => (raw += chunk));
      req.on("end", () => {
        const send = (status: number, body?: unknown, headers: Record<string, string> = {}) => {
          res.writeHead(status, body === undefined ? headers : { "Content-Type": "application/json", ...headers });
          res.end(body === undefined ? undefined : JSON.stringify(body));
        };
        if (req.url !== "/mcp") return send(404, { error: "not found" });
        if (req.headers.authorization !== `Bearer ${TEACHER_TOKEN}`) {
          return send(401, { error: "invalid_token" }, { "WWW-Authenticate": 'Bearer error="invalid_token"' });
        }
        if (req.method === "DELETE") return send(200, {});
        if (req.method !== "POST") return send(405, { error: "method not allowed" }); // no server-sent stream
        const body = JSON.parse(raw);
        const answers = (Array.isArray(body) ? body : [body]).map((m: Row) => this.answer(m)).filter(Boolean);
        if (!answers.length) return send(202);
        send(200, Array.isArray(body) ? answers : answers[0]);
      });
    });
    await new Promise<void>((resolve) => this.server!.listen(0, "127.0.0.1", resolve));
    return `http://127.0.0.1:${(this.server.address() as { port: number }).port}/mcp`;
  }

  stop(): void {
    this.server?.close();
  }

  /** One JSON-RPC message → its answer (null for notifications). */
  private answer(message: Row): Row | null {
    if (message.id === undefined) return null;
    const ok = (result: Row) => ({ jsonrpc: "2.0", id: message.id, result });
    switch (message.method) {
      case "initialize":
        return ok({
          protocolVersion: message.params?.protocolVersion ?? "2025-06-18",
          capabilities: { tools: { listChanged: false } },
          serverInfo: { name: "kiko-server (pretend)", version: "0.0.0" },
          instructions: "Pretend classroom tools for tests.",
        });
      case "ping":
        return ok({});
      case "tools/list":
        return ok({ tools: TOOLS.map(({ name, description, inputSchema, annotations }) => ({ name, description, inputSchema, annotations })) });
      case "tools/call": {
        const { name, arguments: args = {} } = message.params ?? {};
        this.calls.push({ tool: name, args });
        try {
          return ok({ content: [{ type: "text", text: JSON.stringify(this.call(name, args)) }] });
        } catch (error) {
          return ok({ isError: true, content: [{ type: "text", text: String(error instanceof Error ? error.message : error) }] });
        }
      }
      default:
        return { jsonrpc: "2.0", id: message.id, error: { code: -32601, message: `No method ${message.method}` } };
    }
  }

  private id(kind: string): string {
    return `${kind}-${this.next++}`;
  }

  private call(tool: string, args: Row): unknown {
    switch (tool) {
      case "who_am_i":
        return { username: "teacher", name: "Test Teacher", role: "teacher" };
      case "list_classes":
        return { classes: [{ id: CLASS_ID, name: "B1 Mornings", target_level: "B1" }] };
      case "list_quiz_sets":
        return { quiz_sets: [...this.quizSets.values()].map(({ id, name, link }) => ({ id, name, link })) };
      case "list_tours":
        return { tours: [...this.tours.values()].map(({ id, title }) => ({ id, title, link: this.tourLink(id) })) };
      case "create_quiz_set": {
        const input = args.quiz_set;
        const id = this.id("set");
        const quizzes = (input.quizzes as Row[][]).map((questions, i) => ({
          quiz: i + 1,
          questions: questions.map((q, position) => ({ ...q, id: this.id("q"), quiz: i + 1, position: position + 1 })),
        }));
        this.quizSets.set(id, { id, name: input.name, class_id: input.class_id, quizzes, link: `${this.base}/quiz/${id}` });
        return this.quizSets.get(id);
      }
      case "get_quiz_set":
        return this.set(args.set_id);
      case "change_quiz_question": {
        for (const set of this.quizSets.values()) {
          for (const quiz of set.quizzes) {
            const question = quiz.questions.find((q: Row) => q.id === args.question_id);
            if (question) {
              Object.assign(question, args.change);
              return set;
            }
          }
        }
        throw new Error("No such question.");
      }
      case "create_tour": {
        const id = this.id("tour");
        const stops = (args.tour.stops as Row[]).map((stop) => ({ ...stop, id: this.id("stop") }));
        this.tours.set(id, { ...args.tour, id, stops });
        return { ...this.tours.get(id), link: this.tourLink(id) };
      }
      case "get_tour":
        return { ...this.tour(args.tour_id), link: this.tourLink(args.tour_id) };
      case "change_tour":
        Object.assign(this.tour(args.tour_id), args.change);
        return { ...this.tour(args.tour_id), link: this.tourLink(args.tour_id) };
      default:
        throw new Error(`The pretend server doesn't do ${tool}.`);
    }
  }

  private set(id: string): Row {
    const set = this.quizSets.get(id);
    if (!set) throw new Error("No such quiz set.");
    return set;
  }

  private tour(id: string): Row {
    const tour = this.tours.get(id);
    if (!tour) throw new Error("No such tour.");
    return tour;
  }

  private tourLink(id: string): string {
    return `${this.base}/tour?tour=${id}`;
  }
}

/** A pretend Langfuse: keeps the spans sent to it (OTLP/HTTP JSON) with their attributes flattened. */
export class FakeLangfuse {
  readonly spans: { traceId: string; spanId: string; parentSpanId?: string; name: string; attrs: Record<string, string> }[] = [];
  readonly authHeaders: string[] = [];

  fetch = (async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const request = new Request(input, init);
    this.authHeaders.push(request.headers.get("authorization") ?? "");
    if (new URL(request.url).pathname === "/api/public/otel/v1/traces") {
      const body = (await request.json()) as Row;
      for (const rs of body.resourceSpans ?? []) {
        for (const ss of rs.scopeSpans ?? []) {
          for (const span of ss.spans ?? []) {
            const attrs: Record<string, string> = {};
            for (const a of span.attributes ?? []) attrs[a.key] = String(a.value.stringValue ?? a.value.intValue ?? a.value.doubleValue ?? a.value.boolValue);
            this.spans.push({ traceId: span.traceId, spanId: span.spanId, parentSpanId: span.parentSpanId || undefined, name: span.name, attrs });
          }
        }
      }
      return new Response("{}", { status: 200 });
    }
    return new Response(JSON.stringify({ data: [{ id: "proj-1" }] }), { status: 200 });
  }) as typeof fetch;
}
