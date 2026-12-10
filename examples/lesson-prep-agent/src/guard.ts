/**
 * The agent may only change what it made in this run.
 *
 * Deleting tools are never offered to the model (settings.ts), but "change" tools can still
 * overwrite: change_tour with `stops` replaces every stop. So before each change we check that
 * the quiz set, question or tour is one this run created. A teacher's older quizzes and tours
 * are read-only to the agent.
 *
 * It learns what it made from the tool results (results of create_quiz_set and create_tour, and
 * the question ids inside them).
 */

import { shortToolName } from "./settings.js";

type Row = Record<string, any>;

export class OwnershipGuard {
  readonly quizSets = new Set<string>();
  readonly questions = new Set<string>();
  readonly tours = new Set<string>();

  /** Note what a finished tool call made or showed. `result` is the tool's JSON answer. */
  record(toolName: string, result: Row | null): void {
    if (!result) return;
    const tool = shortToolName(toolName);
    if (tool === "create_quiz_set" && result.id) this.quizSets.add(String(result.id));
    if (tool === "create_tour" && result.id) this.tours.add(String(result.id));
    // A set we made: remember its question ids (they come back from create, add and get).
    if (["create_quiz_set", "add_quiz_questions", "get_quiz_set"].includes(tool) && this.quizSets.has(String(result.id))) {
      for (const quiz of result.quizzes ?? []) for (const q of quiz.questions ?? []) if (q.id) this.questions.add(String(q.id));
    }
  }

  /** null if the call may go ahead, else why not (the model reads this and carries on). */
  problem(toolName: string, input: Row): string | null {
    const tool = shortToolName(toolName);
    const notOurs = (what: string) =>
      `Not allowed: this ${what} was not made in this run. Only change what you made today; leave the teacher's older work as it is.`;
    switch (tool) {
      case "add_quiz_questions":
      case "update_quiz_set":
        return this.quizSets.has(String(input.set_id)) ? null : notOurs("quiz set");
      case "change_quiz_question":
        return this.questions.has(String(input.question_id)) ? null : notOurs("question");
      case "change_tour":
      case "add_tour_stop":
      case "change_tour_stop":
      case "reorder_tour_stops":
        return this.tours.has(String(input.tour_id)) ? null : notOurs("tour");
      default:
        return null;
    }
  }
}

/** A tool result as JSON: from the MCP result's text, or null if it isn't JSON (e.g. an error). */
export function resultJson(response: unknown): Row | null {
  const text = resultText(response);
  try {
    const value = JSON.parse(text);
    return value && typeof value === "object" && !Array.isArray(value) ? (value as Row) : null;
  } catch {
    return null;
  }
}

/** The text of a tool result, whatever shape it comes in (a string, MCP content blocks, …). */
export function resultText(response: unknown): string {
  if (typeof response === "string") return response;
  if (Array.isArray(response)) return response.map(resultText).join("");
  if (response && typeof response === "object") {
    const r = response as Row;
    if (typeof r.text === "string") return r.text;
    if (r.content !== undefined) return resultText(r.content);
    if (r.structuredContent) return JSON.stringify(r.structuredContent);
  }
  return "";
}
