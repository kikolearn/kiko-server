import { describe, expect, it } from "vitest";
import { Trace } from "../src/tracing.js";

const KEYS = { publicKey: "pk-lf-1", secretKey: "sk-lf-1", baseUrl: "https://langfuse.test" };

describe("the trace link", () => {
  it("includes the project, which Langfuse's pages need", async () => {
    const trace = new Trace(KEYS, { name: "t", input: "goal" });
    const asked: string[] = [];
    const fetchFn = (async (url: string, init?: RequestInit) => {
      asked.push(`${url} ${new Headers(init?.headers).get("authorization")}`);
      return new Response(JSON.stringify({ data: [{ id: "proj-123", name: "Kiko" }] }), { status: 200 });
    }) as typeof fetch;
    expect(await trace.link(fetchFn)).toBe(`https://langfuse.test/project/proj-123/traces/${trace.traceId}`);
    expect(asked).toEqual([`https://langfuse.test/api/public/projects Basic ${btoa("pk-lf-1:sk-lf-1")}`]);
  });

  it("falls back to the short link if Langfuse can't say", async () => {
    const trace = new Trace(KEYS, { name: "t", input: "goal" });
    const down = (async () => new Response("no", { status: 500 })) as typeof fetch;
    expect(await trace.link(down)).toBe(`https://langfuse.test/trace/${trace.traceId}`);
  });
});
