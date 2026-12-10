/**
 * Every limit and setting of the lesson-prep agent, in one place.
 *
 * Nothing here is a secret: keys, passwords and tokens come from environment variables (or the
 * `.env` file next to package.json, which git ignores) or from signing in. See README.md.
 */

// ===========================================================================
// Limits and settings
// ===========================================================================

/** The model that plans the lesson and writes the quizzes and tours. */
export const MODEL = "claude-opus-5-5";
/** How hard it thinks: "low" | "medium" | "high" | "xhigh" | "max". Quizzes need care, so "high". */
export const EFFORT = "high" as const;

/** At most this many model turns per goal (each turn may call several tools at once). */
export const MAX_TURNS = 30;
/** The run stops once it has spent this much on the model, in US dollars. */
export const MAX_SPEND_USD = 3;
/** The run stops after this many minutes. Must stay under the sign-in token's life (1 hour). */
export const MAX_RUN_MINUTES = 15;

/** Your kiko-server's MCP address when KIKO_MCP_URL isn't set: the docker compose quick start. */
export const DEFAULT_MCP_URL = "http://localhost:8080/mcp";
/** Langfuse (EU cloud) unless LANGFUSE_BASE_URL says otherwise. */
export const DEFAULT_LANGFUSE_URL = "https://cloud.langfuse.com";

/** What the model costs, US dollars per million tokens (for the cost of each turn in Langfuse).
 * Cache writes are 1.25 x input, cache reads 0.05 x input (the provider's price list). */
export const PRICES_PER_MTOK: Record<string, { input: number; output: number; cacheWrite: number; cacheRead: number }> = {
  "claude-opus-5-5": { input: 4, output: 20, cacheWrite: 5, cacheRead: 0.2 },
};

// ---- Which classroom tools the agent may use ---------------------------------------------

/** The name the kiko-server MCP server has inside the agent (tool names become mcp__kiko__<tool>). */
export const SERVER_NAME = "kiko";

/** Looking things up. */
export const READ_TOOLS = ["who_am_i", "list_classes", "list_quiz_sets", "get_quiz_set", "list_tours", "get_tour"] as const;
/** Making and fixing. The changing ones only work on what this run made (see guard.ts). */
export const MAKE_TOOLS = [
  "create_quiz_set",
  "add_quiz_questions",
  "change_quiz_question",
  "update_quiz_set",
  "create_tour",
  "add_tour_stop",
  "change_tour",
  "change_tour_stop",
  "reorder_tour_stops",
] as const;
/** Never offered to the model: deleting needs the teacher's OK, students' writing stays out of reach,
 * and starting a live game is the teacher's job in class. */
export const BLOCKED_TOOLS = [
  "delete_quiz_set",
  "delete_tour",
  "remove_quiz_question",
  "remove_tour_stop",
  "save_marked_essays",
  "add_marked_essays",
  "mark_essay",
  "get_marking_guide",
  "list_class_sets",
  "get_class_set",
  "start_game",
  "get_game_results",
  "remove_question",
  "delete_question_set",
  "share_question_set",
  "copy_question_set",
] as const;

/** Tools whose inputs and results may go to Langfuse. The others (who_am_i has the teacher's
 * name) are traced with sizes only. Students' names and writing never reach these tools. */
export const TRACE_CONTENT_TOOLS = new Set<string>([
  "list_quiz_sets",
  "get_quiz_set",
  "list_tours",
  "get_tour",
  ...MAKE_TOOLS,
]);
/** Longest tool input or result sent to Langfuse, in characters. */
export const MAX_TRACE_TEXT = 4000;

// ===========================================================================

/** The MCP address of your kiko-server: KIKO_MCP_URL, else the local quick start. */
export const mcpUrl = (env: NodeJS.ProcessEnv = process.env): string => env.KIKO_MCP_URL?.trim() || DEFAULT_MCP_URL;

/** "create_tour" → "mcp__kiko__create_tour", the name the model sees. */
export const fullToolName = (tool: string): string => `mcp__${SERVER_NAME}__${tool}`;
/** "mcp__kiko__create_tour" → "create_tour" (other names unchanged). */
export const shortToolName = (name: string): string => name.replace(`mcp__${SERVER_NAME}__`, "");
