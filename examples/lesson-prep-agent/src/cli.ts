/**
 * The command line:
 *
 *   npm run plan -- "Prepare Thursday's B1 Mornings class on the past perfect, with a short tour of the old town."
 *   npm run plan -- --out plan.md "…"     also save the plan to a file
 *   npm run login                          sign in in the browser now (later runs reuse it)
 *   npm run plan -- --logout               forget the saved sign-in
 *
 * Settings come from the environment or the .env file next to package.json (see .env.example).
 */

import { existsSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { runLessonAgent } from "./agent.js";
import { getAccessToken, logout } from "./login.js";
import { MAX_SPEND_USD, MAX_TURNS } from "./settings.js";

const envFile = fileURLToPath(new URL("../.env", import.meta.url));
if (existsSync(envFile)) process.loadEnvFile(envFile);

const args = process.argv.slice(2);
const say = (line: string) => console.error(line);

async function main(): Promise<number> {
  if (args.includes("--logout")) {
    logout();
    say("Signed out.");
    return 0;
  }
  if (args.includes("--login")) {
    await getAccessToken(process.env, say);
    say("Signed in. Now run: npm run plan -- \"your goal\"");
    return 0;
  }
  const outAt = args.indexOf("--out");
  const outFile = outAt >= 0 ? args[outAt + 1] : undefined;
  const goal = args.filter((a, i) => !a.startsWith("--") && !(outAt >= 0 && i === outAt + 1)).join(" ").trim();
  if (!goal) {
    say('Give the agent a goal, e.g.\n  npm run plan -- "Prepare Thursday\'s B1 Mornings class on the past perfect, with a short tour of the old town."');
    return 2;
  }
  if (!process.env.ANTHROPIC_API_KEY) say("Note: ANTHROPIC_API_KEY isn't set, so the model may not be reachable.");

  const accessToken = await getAccessToken(process.env, say);
  say(`Working on it (at most ${MAX_TURNS} turns, $${MAX_SPEND_USD}).`);
  const result = await runLessonAgent({
    goal,
    accessToken,
    langfuse: {
      publicKey: process.env.LANGFUSE_PUBLIC_KEY,
      secretKey: process.env.LANGFUSE_SECRET_KEY,
      baseUrl: process.env.LANGFUSE_BASE_URL,
    },
    onProgress: say,
  });

  console.log(result.plan);
  if (outFile) writeFileSync(outFile, result.plan);
  say(
    `\n${result.turns} turns, $${result.costUsd.toFixed(2)}.` +
      (result.traceSent ? ` Trace: ${result.traceUrl}` : " (No Langfuse trace: set LANGFUSE_PUBLIC_KEY and LANGFUSE_SECRET_KEY.)") +
      (outFile ? ` Saved to ${outFile}.` : ""),
  );
  return result.stopped ? 1 : 0;
}

main().then(
  (code) => process.exit(code),
  (error: unknown) => {
    say(`✗ ${error instanceof Error ? error.message : String(error)}`);
    process.exit(1);
  },
);
