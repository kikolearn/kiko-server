/**
 * The whole agent, end to end, with nothing real and nothing paid for:
 *
 *   real Agent SDK loop ──► pretend model (fake-model.ts: a fixed script)
 *          │
 *          └──► pretend kiko-server (fake-kiko.ts: MCP over HTTP, the server's real tool list)
 *
 * Our Langfuse trace goes to a pretend Langfuse.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { agentOptions, runLessonAgent, withLinks } from "../src/agent.js";
import { OwnershipGuard } from "../src/guard.js";
import { BLOCKED_TOOLS, DEFAULT_MCP_URL, MAX_SPEND_USD, MAX_TURNS, MODEL, mcpUrl } from "../src/settings.js";
import { CLASS_ID, FakeKiko, FakeLangfuse, OLD_TOUR_ID, TEACHER_TOKEN } from "./fake-kiko.js";
import { FakeModel, text, tool, type Step } from "./fake-model.js";

const LANGFUSE = { publicKey: "pk-lf-agent", secretKey: "sk-lf-agent", baseUrl: "https://langfuse.test" };

const QUESTIONS = [
  { level: "B1", kind: "choose", prompt: "When we arrived, the film ___ already started.", options: ["had", "has", "was", "did"], answer: 0, why: "Past perfect: had + past participle." },
  { level: "B1", kind: "right-wrong", prompt: "She had never saw the sea before.", options: ["Right", "Wrong"], answer: 1, why: "After had we use the past participle: seen." },
  { level: "B1", kind: "find-mistake", prompt: "I had already eat when Omar called.", options: ["had", "already", "eat", "called"], answer: 2, why: "had + eaten, not eat." },
];

const STOP = (name: string, lat: number, lng: number, code: string) => ({
  name,
  area: "Old town",
  at: { lat, lng },
  clue: `Find ${name}.`,
  backup_code: code,
  tasks: [{ kind: "write", prompt: "Write two sentences: what had happened here before you arrived?", word_target: 30 }],
});

/** What the pretend model does, turn by turn (like a real run, but fixed). */
const SCRIPT: Step[] = [
  () => [tool("who_am_i"), tool("list_classes"), tool("list_quiz_sets"), tool("list_tours")],
  () => [
    tool("create_quiz_set", { quiz_set: { name: "Past perfect", grammar: { B1: "past perfect" }, quizzes: [QUESTIONS], class_id: CLASS_ID } }),
    tool("create_tour", {
      tour: {
        title: "Old town: what had happened?",
        level: "B1",
        meeting_point: { name: "The market square", lat: 45.0, lng: 7.0 },
        aim: 2,
        stops: [STOP("The clock tower", 45.001, 7.001, "clock"), STOP("The old bridge", 45.002, 7.002, "bridge")],
        class_id: CLASS_ID,
      },
    }),
  ],
  // Read back the set, and try to change the teacher's OLD tour (the guard must refuse).
  (c) => [tool("get_quiz_set", { set_id: c.last("create_quiz_set")!.id }), tool("change_tour", { tour_id: OLD_TOUR_ID, change: { title: "Mine now" } })],
  // Fix one question of the new set (allowed: made in this run). Also try a blocked tool.
  (c) => [
    tool("change_quiz_question", { question_id: c.last("get_quiz_set")!.quizzes[0].questions[0].id, change: { why: "Past perfect = had + past participle (started)." } }),
    tool("delete_tour", { tour_id: OLD_TOUR_ID }),
  ],
  // The plan links the quiz set but "forgets" the tour, so the agent must add that link.
  (c) => [text(`# B1 Mornings: past perfect\n\n| Stage | Minutes | What happens |\n|---|---|---|\n| Quiz | 15 | [Quiz](${c.last("get_quiz_set")!.link}) |\n`)],
];

let kiko: FakeKiko;
let langfuse: FakeLangfuse;
let model: FakeModel;
let url: string;

beforeEach(async () => {
  vi.spyOn(console, "log").mockImplementation(() => {});
  vi.spyOn(console, "warn").mockImplementation(() => {});
  vi.spyOn(console, "error").mockImplementation(() => {});
  kiko = new FakeKiko();
  langfuse = new FakeLangfuse();
  model = new FakeModel(SCRIPT);
  url = await kiko.start();
});

afterEach(() => {
  model.stop();
  kiko.stop();
  vi.restoreAllMocks();
});

async function run(accessToken = TEACHER_TOKEN) {
  const modelUrl = await model.start();
  const progress: string[] = [];
  const result = await runLessonAgent({
    goal: "Prepare Thursday's B1 Mornings class on the past perfect, with a short tour of the old town.",
    accessToken,
    mcpUrl: url,
    langfuse: LANGFUSE,
    env: { ANTHROPIC_BASE_URL: modelUrl, ANTHROPIC_API_KEY: "sk-ant-test" },
    onProgress: (line) => progress.push(line),
    fetchFn: langfuse.fetch,
    now: new Date("2026-12-02T12:00:00Z"),
  });
  return { result, progress };
}

describe("the lesson agent, end to end", () => {
  it("makes a quiz set and a tour through the tools, and links both in the plan", async () => {
    const { result } = await run();

    expect(result.stopped).toBeUndefined();
    expect(model.stepsUsed).toBe(SCRIPT.length);
    expect(kiko.quizSets.size).toBe(1);
    expect(kiko.tours.size).toBe(2);

    const set = [...kiko.quizSets.values()][0]!;
    expect(set.class_id).toBe(CLASS_ID);
    const tour = [...kiko.tours.values()].find((t) => t.id !== OLD_TOUR_ID)!;
    expect(result.made.map((m) => m.link).sort()).toEqual([`https://kiko.test/quiz/${set.id}`, `https://kiko.test/tour?tour=${tour.id}`].sort());
    // The model linked the quiz set; the agent added the tour it forgot.
    expect(result.plan).toContain(`https://kiko.test/quiz/${set.id}`);
    expect(result.plan).toContain("## Made in this run");
    expect(result.plan).toContain(`[Old town: what had happened?](https://kiko.test/tour?tour=${tour.id})`);
  });

  it("can fix its own work but not the teacher's older work, and can't delete", async () => {
    const { result, progress } = await run();

    // Its own question was changed.
    const set = [...kiko.quizSets.values()][0]!;
    expect(set.quizzes[0].questions[0].why).toBe("Past perfect = had + past participle (started).");
    // The old tour is untouched and still there; neither call reached the server.
    expect(kiko.tours.get(OLD_TOUR_ID)!.title).toBe("An older tour");
    expect(kiko.calls.map((c) => c.tool)).not.toContain("change_tour");
    expect(kiko.calls.map((c) => c.tool)).not.toContain("delete_tour");
    expect(progress.some((l) => l.includes("refused change_tour"))).toBe(true);
    expect(result.made).toHaveLength(2);
  });

  it("only shows the model the allowed classroom tools", async () => {
    await run();
    const offered: string[] = model.requests[0]!.tools.map((t: { name: string }) => t.name);
    expect(offered).toContain("mcp__kiko__create_quiz_set");
    expect(offered).toContain("mcp__kiko__get_tour");
    for (const blocked of BLOCKED_TOOLS) expect(offered).not.toContain(`mcp__kiko__${blocked}`);
    // No built-in tools: no files, shell or web. (The SDK's DeferredToolPlaceholder does nothing.)
    expect(offered.filter((name) => !name.startsWith("mcp__kiko__") && name !== "DeferredToolPlaceholder")).toEqual([]);
    expect(model.requests[0]!.model).toBe(MODEL);
  });

  it("sends one Langfuse trace: the goal, each turn with tokens and cost, each tool call", async () => {
    const { result } = await run();
    expect(result.traceSent).toBe(true);

    const ours = langfuse.spans.filter((s) => s.traceId === result.traceId);
    const root = ours.find((s) => !s.parentSpanId)!;
    expect(root.attrs["langfuse.trace.name"]).toBe("lesson-agent");
    expect(root.attrs["langfuse.trace.input"]).toContain("past perfect");
    expect(root.attrs["langfuse.trace.output"]).toContain("# B1 Mornings");

    const turns = ours.filter((s) => s.attrs["langfuse.observation.type"] === "generation");
    expect(turns).toHaveLength(SCRIPT.length);
    expect(turns[0]!.attrs["langfuse.observation.model.name"]).toBe(MODEL);
    expect(JSON.parse(turns[0]!.attrs["langfuse.observation.usage_details"]!)).toMatchObject({ input: 1200, output: 300, cache_read_input_tokens: 800 });
    const cost = JSON.parse(turns[0]!.attrs["langfuse.observation.cost_details"]!);
    expect(cost.total).toBeCloseTo((1200 * 4 + 300 * 20 + 800 * 0.2) / 1e6, 8);

    const tools = ours.filter((s) => s.attrs["langfuse.observation.type"] === "tool").map((s) => s.name);
    expect(tools).toEqual(expect.arrayContaining(["who_am_i", "create_quiz_set", "create_tour", "get_quiz_set", "change_quiz_question"]));
    // The refused change is marked as an error.
    const refused = ours.find((s) => s.name === "change_tour")!;
    expect(refused.attrs["langfuse.observation.level"]).toBe("ERROR");
    // who_am_i's result (the teacher's name) is sent as a size only.
    const me = ours.find((s) => s.name === "who_am_i")!;
    expect(me.attrs["langfuse.observation.output"]).toBeUndefined();
    expect(Number(me.attrs["langfuse.observation.metadata.result_chars"])).toBeGreaterThan(0);
    // Sent with our own keys.
    expect(langfuse.authHeaders).toContain(`Basic ${btoa("pk-lf-agent:sk-lf-agent")}`);
  });
}, 120_000);

describe("settings", () => {
  it("passes the limits and the sign-in token to the SDK", () => {
    const options = agentOptions({ goal: "x", accessToken: "tok" }, new OwnershipGuard(), new AbortController(), {});
    expect(options.maxTurns).toBe(MAX_TURNS);
    expect(options.maxBudgetUsd).toBe(MAX_SPEND_USD);
    expect(options.tools).toEqual([]);
    expect(options.permissionMode).toBe("dontAsk");
    expect(options.mcpServers!.kiko).toMatchObject({ type: "http", headers: { Authorization: "Bearer tok" } });
  });

  it("reads the server address from KIKO_MCP_URL, else uses the local quick start", () => {
    expect(mcpUrl({})).toBe(DEFAULT_MCP_URL);
    expect(mcpUrl({ KIKO_MCP_URL: " https://kiko.example.org/mcp " })).toBe("https://kiko.example.org/mcp");
  });

  it("adds a stop warning and missing links to the plan", () => {
    const plan = withLinks("# Plan", [{ kind: "tour", id: "t", title: "T", link: "https://x/t" }], "reached 30 turns");
    expect(plan).toContain("- tour: [T](https://x/t)");
    expect(plan).toContain("stopped early (reached 30 turns)");
  });
});

describe("when the classroom tools can't be reached", () => {
  it("stops at once instead of planning without tools", async () => {
    const { result } = await run("tok-nobody-knows"); // the server refuses this token
    expect(result.stopped).toMatch(/couldn't reach the classroom tools/);
    expect(model.stepsUsed).toBe(0);
    expect(result.plan).toContain("stopped early");
  });
});
