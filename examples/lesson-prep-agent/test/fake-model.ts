/**
 * A pretend model for tests: a small web server that speaks the Messages API (streamed), so the
 * real Agent SDK runs its real loop without spending anything. Each answer is a step of a fixed
 * script; a step can read the conversation so far (e.g. the id of the quiz set it just made).
 */

import { createServer, type Server } from "node:http";

type Row = Record<string, any>;
export type Block = { type: "text"; text: string } | { type: "tool_use"; name: string; input: Row };
export type Step = (conversation: Conversation) => Block[];

/** What a step can read from the request. */
export class Conversation {
  constructor(readonly body: Row) {}

  /** Every tool result so far, newest last, as JSON where it is JSON. */
  results(): { tool: string; isError: boolean; text: string; json: Row | null }[] {
    const names = new Map<string, string>();
    const out: { tool: string; isError: boolean; text: string; json: Row | null }[] = [];
    for (const message of this.body.messages ?? []) {
      if (!Array.isArray(message.content)) continue;
      for (const block of message.content) {
        if (block.type === "tool_use") names.set(block.id, block.name);
        if (block.type === "tool_result") {
          const text = typeof block.content === "string" ? block.content : (block.content ?? []).map((c: Row) => c.text ?? "").join("");
          let json: Row | null = null;
          try {
            json = JSON.parse(text);
          } catch {
            json = null;
          }
          out.push({ tool: names.get(block.tool_use_id) ?? "", isError: !!block.is_error, text, json });
        }
      }
    }
    return out;
  }

  /** The newest successful result of one tool. */
  last(tool: string): Row | null {
    return this.results().filter((r) => r.tool.endsWith(`__${tool}`) && !r.isError).at(-1)?.json ?? null;
  }
}

export class FakeModel {
  /** Every request the agent sent (body as JSON). */
  readonly requests: Row[] = [];
  private server: Server | null = null;
  private step = 0;

  constructor(
    private readonly script: Step[],
    readonly usage = { input: 1200, cacheRead: 800, output: 300 },
  ) {}

  async start(): Promise<string> {
    this.server = createServer((req, res) => {
      let raw = "";
      req.on("data", (chunk) => (raw += chunk));
      req.on("end", () => {
        if (req.method !== "POST" || !req.url?.startsWith("/v1/messages") || req.url.includes("count_tokens")) {
          res.writeHead(404, { "Content-Type": "application/json" }).end(JSON.stringify({ type: "error", error: { type: "not_found_error", message: "no" } }));
          return;
        }
        const body = JSON.parse(raw) as Row;
        this.requests.push(body);
        // Side requests (no classroom tools) get a short text; the script is for the main loop.
        const main = (body.tools ?? []).some((t: Row) => String(t.name).startsWith("mcp__kiko__"));
        const step = main ? this.script[this.step++] : undefined;
        const blocks = step ? step(new Conversation(body)) : [{ type: "text" as const, text: "ok" }];
        this.stream(res, body.model, blocks);
      });
    });
    await new Promise<void>((resolve) => this.server!.listen(0, "127.0.0.1", resolve));
    const address = this.server.address() as { port: number };
    return `http://127.0.0.1:${address.port}`;
  }

  stop(): void {
    this.server?.close();
  }

  /** The script's steps used so far. */
  get stepsUsed(): number {
    return this.step;
  }

  private stream(res: import("node:http").ServerResponse, model: string, blocks: Block[]): void {
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const send = (event: string, data: Row) => res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
    const id = `msg_${Math.random().toString(36).slice(2)}`;
    send("message_start", {
      type: "message_start",
      message: {
        id,
        type: "message",
        role: "assistant",
        model,
        content: [],
        stop_reason: null,
        stop_sequence: null,
        usage: { input_tokens: this.usage.input, cache_read_input_tokens: this.usage.cacheRead, cache_creation_input_tokens: 0, output_tokens: 1 },
      },
    });
    blocks.forEach((block, index) => {
      if (block.type === "text") {
        send("content_block_start", { type: "content_block_start", index, content_block: { type: "text", text: "" } });
        send("content_block_delta", { type: "content_block_delta", index, delta: { type: "text_delta", text: block.text } });
      } else {
        const toolId = `toolu_${Math.random().toString(36).slice(2)}`;
        send("content_block_start", { type: "content_block_start", index, content_block: { type: "tool_use", id: toolId, name: block.name, input: {} } });
        send("content_block_delta", { type: "content_block_delta", index, delta: { type: "input_json_delta", partial_json: JSON.stringify(block.input) } });
      }
      send("content_block_stop", { type: "content_block_stop", index });
    });
    const usesTools = blocks.some((b) => b.type === "tool_use");
    send("message_delta", { type: "message_delta", delta: { stop_reason: usesTools ? "tool_use" : "end_turn", stop_sequence: null }, usage: { output_tokens: this.usage.output } });
    send("message_stop", { type: "message_stop" });
    res.end();
  }
}

export const tool = (name: string, input: Row = {}): Block => ({ type: "tool_use", name: `mcp__kiko__${name}`, input });
export const text = (value: string): Block => ({ type: "text", text: value });
