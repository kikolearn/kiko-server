/**
 * Signing in, against a pretend tools server and a pretend Supabase Auth (OAuth 2.1 server).
 * The "browser" follows the sign-in address to the pretend Supabase, which (as if the teacher
 * tapped Allow) sends it back to our localhost page with a code.
 */

import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getAccessToken } from "../src/login.js";

const MCP = "https://mcp.test/mcp";
const AUTH = "https://auth.test/auth/v1";
const realFetch = globalThis.fetch;

type Row = Record<string, any>;

class FakeAuth {
  clients = new Map<string, Row>();
  codes = new Map<string, { challenge: string; clientId: string; redirect: string }>();
  refreshTokens = new Set<string>(["never-issued"]);
  passwordLogins: Row[] = [];
  registrations = 0;

  fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const request = new Request(input, init);
    const url = new URL(request.url);
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
    if (url.hostname === "localhost" || url.hostname === "127.0.0.1") return realFetch(input, init);
    if (url.href === "https://mcp.test/.well-known/oauth-protected-resource/mcp") return json({ resource: MCP, authorization_servers: [AUTH] });
    if (url.href === "https://auth.test/.well-known/oauth-authorization-server/auth/v1") {
      return json({
        issuer: AUTH,
        authorization_endpoint: `${AUTH}/oauth/authorize`,
        token_endpoint: `${AUTH}/oauth/token`,
        registration_endpoint: `${AUTH}/oauth/clients/register`,
      });
    }
    if (url.pathname === "/auth/v1/oauth/clients/register") {
      const body = (await request.json()) as Row;
      this.registrations++;
      const id = `client-${this.registrations}`;
      this.clients.set(id, body);
      return json({ client_id: id, ...body }, 201);
    }
    if (url.pathname === "/auth/v1/oauth/authorize") {
      // The teacher signs in and taps Allow; Supabase sends the browser back with a code.
      const p = url.searchParams;
      const client = this.clients.get(p.get("client_id")!);
      if (!client || !client.redirect_uris.includes(p.get("redirect_uri")) || p.get("code_challenge_method") !== "S256") return json({ error: "bad" }, 400);
      const code = `code-${Math.random()}`;
      this.codes.set(code, { challenge: p.get("code_challenge")!, clientId: p.get("client_id")!, redirect: p.get("redirect_uri")! });
      return new Response(null, { status: 302, headers: { Location: `${p.get("redirect_uri")}?code=${code}&state=${p.get("state")}` } });
    }
    if (url.pathname === "/auth/v1/oauth/token") {
      const form = new URLSearchParams(await request.text());
      if (form.get("grant_type") === "authorization_code") {
        const saved = this.codes.get(form.get("code")!);
        const challenge = createHash("sha256").update(form.get("code_verifier") ?? "").digest("base64url");
        if (!saved || saved.challenge !== challenge || saved.clientId !== form.get("client_id")) return json({ error: "invalid_grant" }, 400);
        this.codes.delete(form.get("code")!);
        return json(this.issue());
      }
      if (form.get("grant_type") === "refresh_token" && this.refreshTokens.delete(form.get("refresh_token")!)) return json(this.issue());
      return json({ error: "invalid_grant" }, 400);
    }
    if (url.pathname === "/auth/v1/token" && url.searchParams.get("grant_type") === "password") {
      const body = (await request.json()) as Row;
      this.passwordLogins.push({ ...body, apikey: request.headers.get("apikey") });
      return body.password === "right" ? json({ access_token: "tok-password" }) : json({ msg: "Invalid login credentials" }, 400);
    }
    return json({ error: "not found" }, 404);
  };

  private issue() {
    const refresh = `refresh-${Math.random()}`;
    this.refreshTokens.add(refresh);
    return { access_token: `tok-${Math.random()}`, refresh_token: refresh, token_type: "bearer" };
  }
}

let auth: FakeAuth;
let dir: string;

beforeEach(() => {
  auth = new FakeAuth();
  dir = mkdtempSync(join(tmpdir(), "kiko-login-"));
  vi.stubEnv("KIKO_LOGIN_FILE", join(dir, "login.json"));
  vi.stubGlobal("fetch", auth.fetch);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

/** A pretend browser: open the address, follow Supabase's redirect back to our localhost page. */
const browser = (url: string) => {
  void (async () => {
    const answer = await auth.fetch(url, { redirect: "manual" });
    await realFetch(answer.headers.get("location")!);
  })();
};
const quiet = () => undefined;

describe("signing in", () => {
  it("signs in in the browser with OAuth + PKCE, then reuses the saved sign-in", async () => {
    const token = await getAccessToken({}, quiet, MCP, browser);
    expect(token).toMatch(/^tok-/);
    expect(auth.registrations).toBe(1);
    expect(auth.clients.get("client-1")).toMatchObject({ token_endpoint_auth_method: "none", redirect_uris: ["http://localhost:8765/callback"] });

    const saved = JSON.parse(readFileSync(join(dir, "login.json"), "utf8"));
    expect(saved.clientId).toBe("client-1");
    if (process.platform !== "win32") expect(statSync(join(dir, "login.json")).mode & 0o777).toBe(0o600);

    // Next run: no browser, no new registration; the refresh token is swapped for a new one.
    const opened: string[] = [];
    const again = await getAccessToken({}, quiet, MCP, (u) => opened.push(u));
    expect(again).toMatch(/^tok-/);
    expect(again).not.toBe(token);
    expect(opened).toEqual([]);
    expect(auth.registrations).toBe(1);
    expect(JSON.parse(readFileSync(join(dir, "login.json"), "utf8")).refreshToken).not.toBe(saved.refreshToken);
  });

  it("signs in with an email and password, sending the server's publishable key", async () => {
    const env = { KIKO_LOGIN: " teacher@example.com ", KIKO_PASSWORD: "right", KIKO_PUBLISHABLE_KEY: "pk-test" };
    expect(await getAccessToken(env, quiet, MCP)).toBe("tok-password");
    expect(auth.passwordLogins[0]!.email).toBe("teacher@example.com");
    expect(auth.passwordLogins[0]!.apikey).toBe("pk-test");
    await expect(getAccessToken({ ...env, KIKO_PASSWORD: "wrong" }, quiet, MCP)).rejects.toThrow(/didn't work/);
    await expect(getAccessToken({ KIKO_LOGIN: "teacher@example.com", KIKO_PASSWORD: "right" }, quiet, MCP)).rejects.toThrow(/KIKO_PUBLISHABLE_KEY/);
  });
});
