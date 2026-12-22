import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { clearSession } from "../auth/session";
import { formatCell, relationOptions } from "../fields";
import { spaDetailPath } from "./paths";
import { bootstrapCSRF, createAdminClient } from "./client";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function header(init: RequestInit | undefined, name: string): string | null {
  if (!init?.headers) {
    return null;
  }
  const headers = new Headers(init.headers);
  return headers.get(name);
}

describe("admin client silent refresh", () => {
  beforeEach(() => {
    clearSession();
  });

  afterEach(() => {
    clearSession();
    vi.unstubAllGlobals();
  });

  it("awaits CSRF bootstrap before POST /auth/refresh on 401", async () => {
    let releaseCSRF: () => void = () => undefined;
    const csrfHeld = new Promise<void>((resolve) => {
      releaseCSRF = resolve;
    });
    let meHits = 0;
    const refreshTokens: Array<string | null> = [];

    vi.stubGlobal(
      "fetch",
      async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
        const url = String(input);
        if (url.includes("/auth/csrf")) {
          await csrfHeld;
          return jsonResponse(200, { data: { csrf_token: "csrf-1" } });
        }
        if (url.includes("/auth/refresh")) {
          const token = header(init, "X-CSRF-Token");
          refreshTokens.push(token);
          if (token !== "csrf-1") {
            return jsonResponse(403, {
              error: { code: "authorization", message: "csrf token missing or invalid" },
            });
          }
          return jsonResponse(200, { data: { ok: true } });
        }
        if (url.includes("/me")) {
          meHits += 1;
          if (meHits === 1) {
            return jsonResponse(401, {
              error: { code: "authentication", message: "unauthorized" },
            });
          }
          return jsonResponse(200, { data: { id: 1, email: "a@b.c" } });
        }
        return jsonResponse(404, { error: { code: "not_found", message: url } });
      },
    );

    const client = createAdminClient();
    void bootstrapCSRF();
    const me = client.me();
    await Promise.resolve();
    await Promise.resolve();
    releaseCSRF();
    const envelope = await me;
    expect(envelope.data.email).toBe("a@b.c");
    expect(meHits).toBe(2);
    expect(refreshTokens).toEqual(["csrf-1"]);
  });

  it("starts CSRF bootstrap from refresh when providers have not", async () => {
    let meHits = 0;
    vi.stubGlobal(
      "fetch",
      async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
        const url = String(input);
        if (url.includes("/auth/csrf")) {
          return jsonResponse(200, { data: { csrf_token: "csrf-2" } });
        }
        if (url.includes("/auth/refresh")) {
          const token = header(init, "X-CSRF-Token");
          if (token !== "csrf-2") {
            return jsonResponse(403, {
              error: { code: "authorization", message: "csrf token missing or invalid" },
            });
          }
          return jsonResponse(200, { data: { ok: true } });
        }
        if (url.includes("/me")) {
          meHits += 1;
          if (meHits === 1) {
            return jsonResponse(401, {
              error: { code: "authentication", message: "unauthorized" },
            });
          }
          return jsonResponse(200, { data: { id: 1, email: "a@b.c" } });
        }
        return jsonResponse(404, { error: { code: "not_found", message: url } });
      },
    );

    const client = createAdminClient();
    const envelope = await client.me();
    expect(envelope.data.email).toBe("a@b.c");
    expect(meHits).toBe(2);
  });
});

describe("admin client CSRF cookie handling (#250)", () => {
  afterEach(() => {
    clearSession();
    vi.unstubAllGlobals(); // also restores any stubbed `document`
  });

  it("reads the token from document.cookie and skips bootstrap when the cookie is present", async () => {
    // This file runs under the node environment (no DOM); stub the JS-readable
    // cookie the SPA would read at request time.
    vi.stubGlobal("document", { cookie: "gombit_csrf=cookie-tok", querySelector: () => null });
    let csrfHits = 0;
    let sentToken: string | null = null;
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        csrfHits += 1;
        return jsonResponse(200, { data: { csrf_token: "should-not-be-used" } });
      }
      if (url.includes("/admin/resources/widgets")) {
        sentToken = header(init, "X-CSRF-Token");
        return jsonResponse(200, { data: { id: 1 } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    await client.create("widgets", { name: "x" });
    expect(sentToken).toBe("cookie-tok");
    expect(csrfHits).toBe(0); // cookie already present -> no bootstrap fetch, no rotation
  });

  it("re-bootstraps CSRF and retries once on a 403 from an unsafe request", async () => {
    let createHits = 0;
    let csrfHits = 0;
    const sentTokens: Array<string | null> = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        csrfHits += 1;
        return jsonResponse(200, { data: { csrf_token: `csrf-${csrfHits}` } });
      }
      if (url.includes("/admin/resources/widgets")) {
        createHits += 1;
        sentTokens.push(header(init, "X-CSRF-Token"));
        if (createHits === 1) {
          return jsonResponse(403, {
            error: { code: "authorization_error", message: "csrf token missing or invalid" },
          });
        }
        return jsonResponse(200, { data: { id: 1 } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    const env = await client.create("widgets", { name: "x" });
    expect(env.data).toEqual({ id: 1 });
    expect(createHits).toBe(2); // original + one retry
    expect(csrfHits).toBeGreaterThanOrEqual(2); // initial bootstrap + forced re-bootstrap after 403
    // The retry carried the freshly bootstrapped token, not the stale one.
    expect(sentTokens[0]).not.toEqual(sentTokens[1]);
  });

  it("does not retry a 403 on a safe method", async () => {
    let listHits = 0;
    vi.stubGlobal("fetch", async (input: RequestInfo | URL): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        return jsonResponse(200, { data: { csrf_token: "csrf-1" } });
      }
      if (url.includes("/admin/resources/widgets")) {
        listHits += 1;
        return jsonResponse(403, { error: { code: "authorization_error", message: "forbidden" } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    await expect(client.list("widgets")).rejects.toThrow();
    expect(listHits).toBe(1); // GET is not retried on 403
  });

  it("does not crash on a malformed gombit_csrf cookie and recovers via the server", async () => {
    // "gombit_csrf=%" would make decodeURIComponent throw before any request.
    const doc = { cookie: "gombit_csrf=%", querySelector: () => null };
    vi.stubGlobal("document", doc);
    let createHits = 0;
    const sentTokens: Array<string | null> = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        doc.cookie = "gombit_csrf=fresh-tok"; // server Set-Cookie replaces the bad value
        return jsonResponse(200, { data: { csrf_token: "fresh-tok" } });
      }
      if (url.includes("/admin/resources/widgets")) {
        createHits += 1;
        sentTokens.push(header(init, "X-CSRF-Token"));
        if (createHits === 1) {
          return jsonResponse(403, { error: { code: "authorization_error", message: "csrf" } });
        }
        return jsonResponse(200, { data: { id: 1 } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    const env = await client.create("widgets", { name: "x" }); // must not throw URIError
    expect(env.data).toEqual({ id: 1 });
    expect(sentTokens[0]).toBe("%"); // malformed value still reached the server (no crash)
    expect(sentTokens[1]).toBe("fresh-tok"); // retry used the server-replaced cookie
  });

  it("recovers a CSRF 403 on an auth endpoint (login) and retries once", async () => {
    const doc = { cookie: "gombit_csrf=stale", querySelector: () => null };
    vi.stubGlobal("document", doc);
    let loginHits = 0;
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        doc.cookie = "gombit_csrf=good";
        return jsonResponse(200, { data: { csrf_token: "good" } });
      }
      if (url.includes("/auth/login")) {
        loginHits += 1;
        if (header(init, "X-CSRF-Token") !== "good") {
          return jsonResponse(403, { error: { code: "authorization_error", message: "csrf" } });
        }
        return jsonResponse(200, { data: { id: 1, email: "a@b.c" } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    const env = await client.login("a@b.c", "secret");
    expect(env.data.email).toBe("a@b.c");
    expect(loginHits).toBe(2); // stale 403 on the auth endpoint + retry after recovery
  });

  it("sends mfa_code with the login only when given", async () => {
    const doc = { cookie: "gombit_csrf=good", querySelector: () => null };
    vi.stubGlobal("document", doc);
    const bodies: unknown[] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      if (String(input).includes("/auth/login")) {
        bodies.push(JSON.parse(String(init?.body)));
        return jsonResponse(200, { data: { id: 1, email: "a@b.c" } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: String(input) } });
    });
    const client = createAdminClient();
    await client.login("a@b.c", "secret");
    await client.login("a@b.c", "secret", "123456");
    expect(bodies).toEqual([
      { email: "a@b.c", password: "secret" },
      { email: "a@b.c", password: "secret", mfa_code: "123456" },
    ]);
  });

  it("retries /auth/refresh once when a stale CSRF cookie 403s it", async () => {
    const doc = { cookie: "gombit_csrf=stale", querySelector: () => null };
    vi.stubGlobal("document", doc);
    let meHits = 0;
    let refreshHits = 0;
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        doc.cookie = "gombit_csrf=good";
        return jsonResponse(200, { data: { csrf_token: "good" } });
      }
      if (url.includes("/auth/refresh")) {
        refreshHits += 1;
        if (header(init, "X-CSRF-Token") !== "good") {
          return jsonResponse(403, { error: { code: "authorization_error", message: "csrf" } });
        }
        return jsonResponse(200, { data: { ok: true } });
      }
      if (url.includes("/me")) {
        meHits += 1;
        if (meHits === 1) {
          return jsonResponse(401, { error: { code: "authentication", message: "unauthorized" } });
        }
        return jsonResponse(200, { data: { id: 1, email: "a@b.c" } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    const env = await client.me();
    expect(env.data.email).toBe("a@b.c");
    expect(refreshHits).toBe(2); // stale 403 on refresh + retry after forced bootstrap
  });

  it("recovers a CSRF 403 and then a session 401 on the same write (each once)", async () => {
    const doc = { cookie: "gombit_csrf=stale", querySelector: () => null };
    vi.stubGlobal("document", doc);
    let createHits = 0;
    let refreshHits = 0;
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      if (url.includes("/auth/csrf")) {
        doc.cookie = "gombit_csrf=good";
        return jsonResponse(200, { data: { csrf_token: "good" } });
      }
      if (url.includes("/auth/refresh")) {
        refreshHits += 1;
        return jsonResponse(200, { data: { ok: true } });
      }
      if (url.includes("/admin/resources/widgets")) {
        createHits += 1;
        if (createHits === 1) {
          // stale CSRF cookie
          return jsonResponse(403, { error: { code: "authorization_error", message: "csrf" } });
        }
        if (createHits === 2) {
          // CSRF fixed, but the session expired in the meantime
          return jsonResponse(401, { error: { code: "authentication", message: "expired" } });
        }
        return jsonResponse(200, { data: { id: 1, token: header(init, "X-CSRF-Token") } });
      }
      return jsonResponse(404, { error: { code: "not_found", message: url } });
    });

    const client = createAdminClient();
    const env = await client.create("widgets", { name: "x" });
    expect(env.data).toEqual({ id: 1, token: "good" });
    expect(createHits).toBe(3); // 403 -> CSRF-recover -> 401 -> refresh -> 200
    expect(refreshHits).toBe(1); // session recovered exactly once
  });
});

describe("admin client resource IDs", () => {
  afterEach(() => {
    clearSession();
    vi.unstubAllGlobals();
  });

  it("encodes slash and parent-directory PKs before new URL() normalizes the path", async () => {
    const seen: string[] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL): Promise<Response> => {
      const url = String(input);
      seen.push(url);
      if (url.includes("/auth/csrf")) {
        return jsonResponse(200, { data: { csrf_token: "csrf-id" } });
      }
      return jsonResponse(200, { data: { id: "ok" } });
    });
    const client = createAdminClient();
    await client.detail("items", "../widgets/1");
    await client.update("items", "foo/bar", { name: "x" });
    await client.remove("items", "a/b");

    const resourceURLs = seen.filter((url) => url.includes("/admin/resources/"));
    expect(resourceURLs).toHaveLength(3);
    expect(new URL(resourceURLs[0]).pathname).toBe("/api/v1/admin/resources/items/..%2Fwidgets%2F1");
    expect(new URL(resourceURLs[0]).pathname).not.toBe("/api/v1/admin/resources/widgets/1");
    expect(new URL(resourceURLs[1]).pathname).toBe("/api/v1/admin/resources/items/foo%2Fbar");
    expect(new URL(resourceURLs[2]).pathname).toBe("/api/v1/admin/resources/items/a%2Fb");
  });
});

describe("admin client integer precision", () => {
  afterEach(() => {
    clearSession();
    vi.unstubAllGlobals();
  });

  it("preserves adjacent unsafe integer IDs from the server", async () => {
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      if (String(input).includes("/admin/meta")) return jsonResponse(200, { data: { models: [{ slug: "bigs", pk: "id", fields: [{ name: "owner", type: "relation" }, { name: "related", type: "relation" }] }] } });
      return new Response(
        '{"data":[{"id":9007199254740992,"name":"keep"},{"id":9007199254740993,"name":"delete","owner":-9007199254740993,"related":[9007199254740993,5],"amount":42,"payload":{"n":9007199254740993}}],"meta":{"page":1,"per_page":20,"total":2}}',
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    });
    const client = createAdminClient();
    await client.catalog();
    const { data, meta } = await client.list("bigs");
    expect(data[1].payload).toEqual({ n: 9007199254740992 });
    expect(data[1].owner).toBe("-9007199254740993");
    expect(data[1].related).toEqual(["9007199254740993", 5]);
    expect(data[1].amount).toBe(42);
    expect(data.map((row) => String(row.id))).toEqual(["9007199254740992", "9007199254740993"]);
    expect(meta?.total).toBe(2);
    expect(data.map((row) => spaDetailPath("bigs", formatCell(row.id)))).toEqual([
      "/bigs/9007199254740992", "/bigs/9007199254740993",
    ]);
    expect(relationOptions(data, "id", "name")).toEqual([
      { value: "9007199254740992", label: "keep" },
      { value: "9007199254740993", label: "delete" },
    ]);
  });

  it("retains exact IDs in detail and create responses", async () => {
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      if (String(input).includes("/admin/meta")) {
        return jsonResponse(200, { data: { models: [{ slug: "bigs", pk: "uid", fields: [] }] } });
      }
      if (String(input).includes("/auth/csrf")) return jsonResponse(200, { data: { csrf_token: "test" } });
      return new Response('{"data":{"uid":9007199254740993,"name":"sample"}}', {
        status: 200, headers: { "Content-Type": "application/json" },
      });
    });
    const client = createAdminClient();
    await client.catalog();
    expect((await client.detail("bigs", "9007199254740993")).data.uid).toBe("9007199254740993");
    expect((await client.create("bigs", { name: "sample" })).data.uid).toBe("9007199254740993");
  });
});
