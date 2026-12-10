/**
 * Signing in as the teacher. The agent never uses a service key: the classroom tools server
 * checks this token with Supabase and acts as this teacher, so row-level security applies.
 *
 * Two ways:
 *
 * 1. Browser (default): OAuth 2.1 with PKCE, the same flow Claude and ChatGPT use.
 *    a. Ask the tools server where to sign in (/.well-known/oauth-protected-resource/mcp, RFC 9728)
 *       → Supabase Auth; read Supabase's own address book (RFC 8414).
 *    b. Register this program once as an OAuth client (dynamic client registration, RFC 7591),
 *       with a localhost address to come back to.
 *    c. Open the browser: the teacher signs in to the app and taps Allow on /oauth/consent.
 *    d. The browser comes back to http://localhost:<port>/callback with a one-time code; we swap
 *       it (plus the PKCE secret only we know) for a token.
 *    The refresh token is kept in a file in the teacher's home folder (only they can read it),
 *    so later runs don't open the browser again.
 *
 * 2. Password: KIKO_LOGIN (the teacher's email), KIKO_PASSWORD and KIKO_PUBLISHABLE_KEY in the environment.
 *
 * A fresh token is fetched at the start of every run; a run is shorter than the token's life
 * (MAX_RUN_MINUTES in settings.ts).
 */

import { createHash, randomBytes } from "node:crypto";
import { spawn } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { mcpUrl as defaultMcpUrl } from "./settings.js";

// ===========================================================================
// Settings
// ===========================================================================

/** The localhost port the browser comes back to. */
export const CALLBACK_PORT = 8765;
/** How long to wait for the teacher to tap Allow, in minutes. */
export const LOGIN_WAIT_MINUTES = 5;
/** Where the sign-in is kept between runs (outside the repo). KIKO_LOGIN_FILE can move it. */
export const LOGIN_FILE = join(homedir(), ".kiko-lesson-agent", "login.json");
/** This program's name on the "Allow access?" page. */
export const CLIENT_NAME = "Kiko lesson-prep agent";

// ===========================================================================

const loginFile = (): string => process.env.KIKO_LOGIN_FILE || LOGIN_FILE;

interface SavedLogin {
  issuer: string;
  tokenEndpoint: string;
  clientId: string;
  redirectUri: string;
  refreshToken: string;
}

interface AuthServer {
  issuer: string;
  authorization_endpoint: string;
  token_endpoint: string;
  registration_endpoint?: string;
}

/** A fresh access token: password if KIKO_PASSWORD is set, else the saved browser sign-in, else the browser. */
export async function getAccessToken(
  env: NodeJS.ProcessEnv = process.env,
  say: (s: string) => void = console.error,
  mcpUrl = defaultMcpUrl(env),
  open: (url: string) => void = openBrowser,
): Promise<string> {
  if (env.KIKO_ACCESS_TOKEN) return env.KIKO_ACCESS_TOKEN; // e.g. a token copied for a quick test
  if (env.KIKO_PASSWORD) {
    if (!env.KIKO_LOGIN) throw new Error("Set KIKO_LOGIN (your teacher account's email) as well as KIKO_PASSWORD.");
    if (!env.KIKO_PUBLISHABLE_KEY) throw new Error("Set KIKO_PUBLISHABLE_KEY (your server's PUBLISHABLE_KEY from its .env) to sign in with a password.");
    return passwordSignIn(env.KIKO_LOGIN, env.KIKO_PASSWORD, env.KIKO_PUBLISHABLE_KEY, mcpUrl);
  }
  const saved = readSaved();
  if (saved) {
    try {
      return await refresh(saved);
    } catch {
      say("Your saved sign-in has run out. Opening the browser to sign in again…");
    }
  }
  return browserSignIn(say, mcpUrl, open);
}

/** Forget the saved browser sign-in. */
export function logout(): void {
  if (existsSync(loginFile())) rmSync(loginFile());
}

// ---- 1. Browser (OAuth 2.1 + PKCE) ------------------------------------------------------------

export async function browserSignIn(say: (s: string) => void, mcpUrl = defaultMcpUrl(), open: (url: string) => void = openBrowser): Promise<string> {
  const server = await discover(mcpUrl);
  const redirectUri = `http://localhost:${CALLBACK_PORT}/callback`;
  const clientId = await register(server, redirectUri);

  // PKCE: a random secret (verifier) that only we know; Supabase sees only its hash (challenge).
  const verifier = randomBytes(32).toString("base64url");
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  const state = randomBytes(16).toString("base64url");
  const url = new URL(server.authorization_endpoint);
  url.search = new URLSearchParams({
    response_type: "code",
    client_id: clientId,
    redirect_uri: redirectUri,
    code_challenge: challenge,
    code_challenge_method: "S256",
    state,
    resource: mcpUrl,
  }).toString();

  const codePromise = waitForCode(state);
  say(`Sign in and tap Allow in your browser. If it doesn't open, go to:\n${url}\n`);
  open(url.toString());
  const code = await codePromise;

  const tokens = await tokenRequest(server.token_endpoint, {
    grant_type: "authorization_code",
    code,
    redirect_uri: redirectUri,
    client_id: clientId,
    code_verifier: verifier,
    resource: mcpUrl,
  });
  save({ issuer: server.issuer, tokenEndpoint: server.token_endpoint, clientId, redirectUri, refreshToken: tokens.refresh_token });
  return tokens.access_token;
}

/** The tools server → its sign-in server → that server's addresses. */
async function discover(mcpUrl: string): Promise<AuthServer> {
  const origin = new URL(mcpUrl).origin;
  const resource = await getJson(`${origin}/.well-known/oauth-protected-resource${new URL(mcpUrl).pathname}`);
  const issuer = String(resource.authorization_servers?.[0] ?? "");
  if (!issuer) throw new Error("The tools server didn't say where to sign in.");
  const { origin: authOrigin, pathname } = new URL(issuer);
  const path = pathname.replace(/\/$/, "");
  // RFC 8414 puts the issuer's path after the well-known part; some servers also serve it under the path.
  for (const candidate of [
    `${authOrigin}/.well-known/oauth-authorization-server${path}`,
    `${issuer.replace(/\/$/, "")}/.well-known/oauth-authorization-server`,
    `${issuer.replace(/\/$/, "")}/.well-known/openid-configuration`,
  ]) {
    try {
      const meta = await getJson(candidate);
      if (meta.authorization_endpoint && meta.token_endpoint) return meta as AuthServer;
    } catch {
      // try the next address
    }
  }
  throw new Error(`Couldn't read the sign-in server's details at ${issuer}.`);
}

/** Register once per computer; the client id is kept with the saved sign-in. */
async function register(server: AuthServer, redirectUri: string): Promise<string> {
  const saved = readSaved();
  if (saved && saved.issuer === server.issuer && saved.redirectUri === redirectUri) return saved.clientId;
  if (!server.registration_endpoint) throw new Error("The sign-in server doesn't allow new apps to register.");
  const response = await fetch(server.registration_endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      client_name: CLIENT_NAME,
      redirect_uris: [redirectUri],
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      token_endpoint_auth_method: "none",
    }),
  });
  const body = (await response.json().catch(() => ({}))) as Record<string, any>;
  if (!response.ok || !body.client_id) throw new Error(`Registering with the sign-in server failed (${response.status}): ${JSON.stringify(body).slice(0, 200)}`);
  return String(body.client_id);
}

/** A tiny web server on localhost that waits for the browser to come back with the code. */
function waitForCode(state: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const page = (text: string) =>
      `<!doctype html><meta charset="utf-8"><title>Kiko</title><body style="font:18px system-ui;padding:40px">${text}</body>`;
    const server = createServer((req, res) => {
      const url = new URL(req.url ?? "/", `http://localhost:${CALLBACK_PORT}`);
      if (url.pathname !== "/callback") {
        res.writeHead(404).end();
        return;
      }
      const error = url.searchParams.get("error");
      const code = url.searchParams.get("code");
      const ok = !error && code && url.searchParams.get("state") === state;
      res.writeHead(ok ? 200 : 400, { "Content-Type": "text/html; charset=utf-8" });
      res.end(page(ok ? "✓ Signed in. You can close this tab and go back to the terminal." : "Sign-in didn't work. Please try again."));
      clearTimeout(timer);
      server.close();
      if (ok) resolve(code!);
      else reject(new Error(error ? `Sign-in refused: ${error}` : "Sign-in came back without a valid code."));
    });
    const timer = setTimeout(() => {
      server.close();
      reject(new Error(`No sign-in after ${LOGIN_WAIT_MINUTES} minutes.`));
    }, LOGIN_WAIT_MINUTES * 60_000);
    server.on("error", (e) => reject(new Error(`Couldn't listen on port ${CALLBACK_PORT}: ${String(e)}`)));
    server.listen(CALLBACK_PORT, "127.0.0.1");
  });
}

function openBrowser(url: string): void {
  const [cmd, args] =
    process.platform === "win32"
      ? ["rundll32", ["url.dll,FileProtocolHandler", url]]
      : process.platform === "darwin"
        ? ["open", [url]]
        : ["xdg-open", [url]];
  try {
    spawn(cmd, args, { stdio: "ignore", detached: true }).on("error", () => undefined).unref();
  } catch {
    // the address is printed too
  }
}

async function refresh(saved: SavedLogin): Promise<string> {
  const tokens = await tokenRequest(saved.tokenEndpoint, {
    grant_type: "refresh_token",
    refresh_token: saved.refreshToken,
    client_id: saved.clientId,
  });
  // Refresh tokens are single-use: keep the new one.
  save({ ...saved, refreshToken: tokens.refresh_token ?? saved.refreshToken });
  return tokens.access_token;
}

async function tokenRequest(endpoint: string, fields: Record<string, string>): Promise<{ access_token: string; refresh_token: string }> {
  const response = await fetch(endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json" },
    body: new URLSearchParams(fields).toString(),
  });
  const body = (await response.json().catch(() => ({}))) as Record<string, any>;
  if (!response.ok || !body.access_token) {
    throw new Error(`The sign-in server said no (${response.status}): ${body.error_description ?? body.error ?? body.msg ?? ""}`);
  }
  return body as { access_token: string; refresh_token: string };
}

function readSaved(): SavedLogin | null {
  try {
    return JSON.parse(readFileSync(loginFile(), "utf8")) as SavedLogin;
  } catch {
    return null;
  }
}

function save(login: SavedLogin): void {
  mkdirSync(dirname(loginFile()), { recursive: true });
  writeFileSync(loginFile(), JSON.stringify(login, null, 2), { mode: 0o600 });
  try {
    chmodSync(loginFile(), 0o600); // only you can read it (on Windows your user folder already is private)
  } catch {
    // not supported on this system
  }
}

// ---- 2. Password ----------------------------------------------------------------------------

/** Supabase Auth's password sign-in, with the teacher's email. The publishable key is the server's
 * PUBLISHABLE_KEY (safe to share: web pages ship it too). */
export async function passwordSignIn(login: string, password: string, publishableKey: string, mcpUrl = defaultMcpUrl()): Promise<string> {
  const resource = await getJson(`${new URL(mcpUrl).origin}/.well-known/oauth-protected-resource${new URL(mcpUrl).pathname}`);
  const authUrl = String(resource.authorization_servers?.[0] ?? "").replace(/\/$/, "");
  const email = login.trim();
  const response = await fetch(`${authUrl}/token?grant_type=password`, {
    method: "POST",
    headers: { "Content-Type": "application/json", apikey: publishableKey },
    body: JSON.stringify({ email, password }),
  });
  const body = (await response.json().catch(() => ({}))) as Record<string, any>;
  if (!response.ok || !body.access_token) {
    throw new Error(
      "That email or password didn't work. Check KIKO_LOGIN and KIKO_PASSWORD, or leave KIKO_PASSWORD empty to sign in in the browser.",
    );
  }
  return String(body.access_token);
}

async function getJson(url: string): Promise<Record<string, any>> {
  const response = await fetch(url, { headers: { Accept: "application/json" } });
  if (!response.ok) throw new Error(`${url} answered ${response.status}`);
  return (await response.json()) as Record<string, any>;
}
