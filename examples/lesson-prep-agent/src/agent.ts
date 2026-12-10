/**
 * The agent loop: one teacher's goal in, a lesson plan out.
 *
 * The Claude Agent SDK runs the loop (model turn → tool calls → model turn …). We give it:
 * - ONE remote MCP server, your kiko-server, reached over HTTP with the teacher's sign-in token, so every
 *   tool call acts as that teacher and the database's row-level security applies;
 * - no built-in tools at all (no files, no shell, no web): only the classroom tools in
 *   settings.ts, and the deleting ones are not even shown to the model;
 * - a guard (guard.ts) so it can only change what it made in this run;
 * - limits: turns, dollars and minutes (settings.ts). The server's own daily limits apply too.
 *
 * Every model turn and tool call is traced to Langfuse as one trace (tracing.ts).
 */

import { query, type HookCallback, type Options, type SDKMessage } from "@anthropic-ai/claude-agent-sdk";
import { OwnershipGuard, resultJson, resultText } from "./guard.js";
import { SYSTEM_PROMPT, firstMessage } from "./prompt.js";
import {
  BLOCKED_TOOLS,
  EFFORT,
  MAKE_TOOLS,
  MAX_RUN_MINUTES,
  MAX_SPEND_USD,
  MAX_TURNS,
  MODEL,
  READ_TOOLS,
  SERVER_NAME,
  TRACE_CONTENT_TOOLS,
  fullToolName,
  mcpUrl,
  shortToolName,
} from "./settings.js";
import { Trace, type LangfuseKeys, type TurnUsage } from "./tracing.js";

type Row = Record<string, any>;

export interface RunInput {
  goal: string;
  /** The teacher's sign-in token (see login.ts). */
  accessToken: string;
  langfuse?: LangfuseKeys;
  /** Another MCP server address (default: KIKO_MCP_URL, else the local quick start). */
  mcpUrl?: string;
  /** Extra environment for the agent's process (tests point ANTHROPIC_BASE_URL at a pretend model). */
  env?: Record<string, string>;
  /** Shows progress, e.g. "→ create_quiz_set". */
  onProgress?: (line: string) => void;
  /** Tests: where the trace is sent. */
  fetchFn?: typeof fetch;
  now?: Date;
}

export interface Made {
  kind: "quiz set" | "tour";
  id: string;
  title: string;
  link: string;
}

export interface RunResult {
  /** The lesson plan (Markdown), with a link to everything made. */
  plan: string;
  made: Made[];
  costUsd: number;
  turns: number;
  /** Why the run stopped early, if it did (turn limit, spend limit, time limit, error). */
  stopped?: string;
  traceId: string;
  traceUrl: string;
  /** Did Langfuse accept the trace? (false when the keys aren't set) */
  traceSent: boolean;
}

/** Everything the SDK is told. Exported so the tests can check the tool lists. */
export function agentOptions(input: RunInput, guard: OwnershipGuard, abort: AbortController, hooks: Options["hooks"]): Options {
  return {
    model: MODEL,
    effort: EFFORT,
    systemPrompt: SYSTEM_PROMPT,
    maxTurns: MAX_TURNS,
    maxBudgetUsd: MAX_SPEND_USD,
    abortController: abort,
    // No built-in tools (no files, shell or web) and none of the computer's own settings or MCP servers.
    tools: [],
    settingSources: [],
    strictMcpConfig: true,
    persistSession: false,
    includePartialMessages: true,
    mcpServers: {
      [SERVER_NAME]: {
        type: "http",
        url: input.mcpUrl ?? mcpUrl(),
        headers: { Authorization: `Bearer ${input.accessToken}` },
        alwaysLoad: true,
      },
    },
    // Only these run; anything else is refused without asking ("dontAsk").
    allowedTools: [...READ_TOOLS, ...MAKE_TOOLS].map(fullToolName),
    disallowedTools: BLOCKED_TOOLS.map(fullToolName),
    permissionMode: "dontAsk",
    hooks,
    env: {
      ...stringEnv(process.env),
      CLAUDE_AGENT_SDK_CLIENT_APP: "kiko-lesson-agent/0.1",
      CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
      ...input.env,
    },
  };
}

export async function runLessonAgent(input: RunInput): Promise<RunResult> {
  const say = input.onProgress ?? (() => undefined);
  const guard = new OwnershipGuard();
  const trace = new Trace(input.langfuse ?? {}, {
    name: "lesson-agent",
    input: input.goal,
    userId: userIdFromToken(input.accessToken),
    metadata: { model: MODEL, effort: EFFORT, max_turns: MAX_TURNS, max_spend_usd: MAX_SPEND_USD },
  });
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), MAX_RUN_MINUTES * 60_000);

  // ---- Hooks: the guard runs before each tool, and learns from each result ----------------
  const beforeTool: HookCallback = async (hook) => {
    if (hook.hook_event_name !== "PreToolUse") return {};
    const problem = guard.problem(hook.tool_name, (hook.tool_input ?? {}) as Row);
    if (!problem) return {};
    say(`  ✋ refused ${shortToolName(hook.tool_name)}: not made in this run`);
    return { hookSpecificOutput: { hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: problem } };
  };
  const afterTool: HookCallback = async (hook) => {
    if (hook.hook_event_name === "PostToolUse") guard.record(hook.tool_name, resultJson(hook.tool_response));
    return {};
  };
  const hooks: Options["hooks"] = {
    PreToolUse: [{ matcher: `mcp__${SERVER_NAME}__.*`, hooks: [beforeTool] }],
    PostToolUse: [{ matcher: `mcp__${SERVER_NAME}__.*`, hooks: [afterTool] }],
  };

  // ---- Follow the run ------------------------------------------------------------------------
  const made = new Map<string, Made>();
  const toolNames = new Map<string, string>(); // tool_use id → tool
  let boundary = new Date(); // when the next model turn started (run start, or the last tool result)
  let turn: { start: Date; usage: TurnUsage; stop?: string | null } | null = null;
  let turns = 0;
  let plan = "";
  let costUsd = 0;
  let stopped: string | undefined;

  try {
    for await (const message of query({ prompt: firstMessage(input.goal, input.now), options: agentOptions(input, guard, abort, hooks) })) {
      handle(message);
    }
  } catch (error) {
    stopped ??= abort.signal.aborted ? `stopped after ${MAX_RUN_MINUTES} minutes` : `error: ${String(error)}`;
  } finally {
    clearTimeout(timer);
  }

  function handle(message: SDKMessage): void {
    // At the start: are the classroom tools there? Without them a run would only waste money.
    if (message.type === "system" && message.subtype === "init") {
      const server = message.mcp_servers.find((s) => s.name === SERVER_NAME);
      // "pending" = still connecting (slow start): carry on; the tools arrive a moment later.
      if (!server || !["connected", "pending"].includes(server.status)) {
        stopped = `couldn't reach the classroom tools (${server?.status ?? "not found"}); check the internet connection, or sign in again`;
        say(`  ✗ ${stopped}`);
        abort.abort();
      }
      return;
    }
    if (message.type === "stream_event" && message.parent_tool_use_id === null) {
      const event = message.event as Row;
      if (event.type === "message_start") {
        const u = event.message?.usage ?? {};
        turn = {
          start: boundary,
          usage: {
            model: event.message?.model ?? MODEL,
            inputTokens: u.input_tokens ?? 0,
            outputTokens: u.output_tokens ?? 0,
            cacheReadTokens: u.cache_read_input_tokens ?? 0,
            cacheWriteTokens: u.cache_creation_input_tokens ?? 0,
          },
        };
      } else if (event.type === "message_delta" && turn) {
        const u = event.usage ?? {};
        if (u.output_tokens != null) turn.usage.outputTokens = u.output_tokens;
        if (u.input_tokens != null) turn.usage.inputTokens = u.input_tokens;
        if (u.cache_read_input_tokens != null) turn.usage.cacheReadTokens = u.cache_read_input_tokens;
        if (u.cache_creation_input_tokens != null) turn.usage.cacheWriteTokens = u.cache_creation_input_tokens;
        turn.stop = event.delta?.stop_reason ?? turn.stop;
      } else if (event.type === "message_stop" && turn) {
        turns++;
        const end = new Date();
        trace.generation(`turn ${turns}`, turn.start, end, turn.usage, { stopReason: turn.stop });
        boundary = end;
        turn = null;
      }
      return;
    }
    if (message.type === "assistant" && message.parent_tool_use_id === null) {
      for (const block of message.message.content as Row[]) {
        if (block.type !== "tool_use") continue;
        const tool = shortToolName(block.name);
        toolNames.set(block.id, tool);
        say(`  → ${tool}`);
        trace.toolStart(block.id, tool, TRACE_CONTENT_TOOLS.has(tool) ? block.input : undefined);
      }
      return;
    }
    if (message.type === "user" && message.parent_tool_use_id === null && Array.isArray(message.message.content)) {
      for (const block of message.message.content as Row[]) {
        if (block.type !== "tool_result") continue;
        const tool = toolNames.get(block.tool_use_id) ?? "";
        const text = resultText(block.content);
        trace.toolEnd(block.tool_use_id, {
          ...(TRACE_CONTENT_TOOLS.has(tool) ? { text } : { size: text.length }),
          ...(block.is_error ? { error: text || "tool error" } : {}),
        });
        if (!block.is_error) noteMade(tool, resultJson(block.content));
        boundary = new Date();
      }
      return;
    }
    if (message.type === "result") {
      costUsd = message.total_cost_usd;
      if (message.subtype === "success") plan = message.result;
      else stopped = stopReason(message.subtype, message.errors);
    }
  }

  /** Keep the newest title and link of each quiz set and tour this run made. */
  function noteMade(tool: string, result: Row | null): void {
    if (!result?.id || !result.link) return;
    const id = String(result.id);
    if (guard.quizSets.has(id)) made.set(id, { kind: "quiz set", id, title: result.name ?? "Quiz set", link: result.link });
    if (guard.tours.has(id)) made.set(id, { kind: "tour", id, title: result.title ?? "Tour", link: result.link });
  }

  const madeList = [...made.values()];
  const finalPlan = withLinks(plan || "(The agent stopped before writing a plan.)", madeList, stopped);
  trace.finish(finalPlan, { cost_usd: costUsd, turns, made: madeList.map((m) => `${m.kind}: ${m.link}`), stopped }, stopped);
  const sent = await trace.send(input.fetchFn);
  if (!sent.ok && trace.enabled) say(`  (Langfuse didn't take the trace: ${sent.status ?? ""} ${sent.problem ?? ""})`);

  return { plan: finalPlan, made: madeList, costUsd, turns, stopped, traceId: trace.traceId, traceUrl: await trace.link(input.fetchFn), traceSent: sent.ok };
}

/** The plan, plus a "Made in this run" list for any link the model left out, and why it stopped early. */
export function withLinks(plan: string, made: Made[], stopped?: string): string {
  const missing = made.filter((m) => !plan.includes(m.link));
  let out = plan.trim();
  if (missing.length) out += `\n\n## Made in this run\n\n${missing.map((m) => `- ${m.kind}: [${m.title}](${m.link})`).join("\n")}`;
  if (stopped) out += `\n\n> ⚠️ The run stopped early (${stopped}). Check what was made before using it.`;
  return `${out}\n`;
}

function stopReason(subtype: string, errors: string[] = []): string {
  if (subtype === "error_max_turns") return `reached ${MAX_TURNS} turns`;
  if (subtype === "error_max_budget_usd") return `reached the $${MAX_SPEND_USD} spend limit`;
  return errors.length ? errors.join("; ") : subtype;
}

/** The user id (`sub`) inside the token, for the trace. The token's signature is the server's job. */
export function userIdFromToken(token: string): string | undefined {
  try {
    const payload = JSON.parse(Buffer.from(token.split(".")[1] ?? "", "base64url").toString("utf8"));
    return typeof payload.sub === "string" ? payload.sub : undefined;
  } catch {
    return undefined;
  }
}

function stringEnv(env: NodeJS.ProcessEnv): Record<string, string> {
  return Object.fromEntries(Object.entries(env).filter((e): e is [string, string] => typeof e[1] === "string"));
}
