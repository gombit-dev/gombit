// Runs the generated SPA's API client (src/api/client.ts), as Vite serves it,
// against a fake server: which answers to POST /auth/refresh end the session.
// Run from the app's frontend directory, after npm install, with "jwt" or
// "cookie".
import assert from "node:assert/strict";
import { createServer } from "vite";

const cookie = process.argv[2] === "cookie";
const origin = "http://app.test";
process.env.VITE_API_URL = origin; // Node's Request takes no relative URL

const json = (status, body) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const failure = (status, message) => json(status, { error: { code: "test", message } });
const renewed = () => {
  server.renewed = true;
  return json(200, { data: cookie ? { ok: true } : { access_token: "a2", refresh_token: "r2" } });
};
const offline = () => {
  throw new TypeError("network down");
};
const csrfToken = () => json(200, { data: { csrf_token: "fresh" } });

let server; // the fake one: the answers, in order, and what it was asked
globalThis.fetch = async (input, init) => {
  const request = new Request(input, init);
  const path = new URL(request.url).pathname;
  if (path === "/api/v1/auth/csrf") {
    return server.csrf();
  }
  if (path === "/api/v1/auth/refresh") {
    server.refreshes.push(cookie ? request.headers.get("X-CSRF-Token") : (await request.json()).refresh_token);
    await new Promise((resolve) => setTimeout(resolve, 5)); // for the others to join
    return server.refresh.shift()();
  }
  return server.renewed ? json(200, { data: [] }) : failure(401, "expired");
};

const vite = await createServer({
  server: { middlewareMode: true, hmr: false, ws: false },
  appType: "custom",
  logLevel: "error",
  optimizeDeps: { noDiscovery: true },
});
try {
  const { createAppClient } = await vite.ssrLoadModule("/src/api/client.ts");
  const { unwrap } = await vite.ssrLoadModule("/src/api/generated/client.ts");
  const session = await vite.ssrLoadModule("/src/auth/session.ts");

  const signIn = () =>
    cookie
      ? session.setAuthenticated(true)
      : session.applyTokenPair({ access_token: "a1", refresh_token: "r1" });
  const signedIn = () => (cookie ? session.isAuthenticated() : session.getRefreshToken() !== undefined);

  // run makes n requests at once, whose access token has expired, and returns
  // the status and message each fails with ("ok" for one that does not).
  async function run(refresh, { n = 1, csrf = csrfToken } = {}) {
    session.clearSession();
    signIn();
    server = { refresh, csrf, refreshes: [], renewed: false };
    const client = createAppClient();
    const get = async () => {
      try {
        await unwrap(await client.GET("/api/v1/products", {}));
        return "ok";
      } catch (err) {
        return `${err.status ?? "none"} ${err.message}`;
      }
    };
    const results = await Promise.all(Array.from({ length: n }, get));
    return { results, get };
  }

  // The refresh is rejected: the session is over.
  let got = await run([() => failure(401, "revoked")]);
  assert.deepEqual(got.results, ["401 expired"]);
  assert.equal(signedIn(), false, "a 401 ends the session");

  // It fails: the session stays, every request that waited for it gets the
  // failure, and the next one refreshes with the same credential.
  const failures = [
    ["a 500", () => failure(500, "database down"), "500 database down"],
    ["a gateway's 503", () => new Response("<h1>busy</h1>", { status: 503, statusText: "Busy" }), "503 Busy"],
    ["an empty 502", () => new Response(null, { status: 502, statusText: "Bad" }), "502 Bad"],
    ["a 429", () => failure(429, "slow down"), "429 slow down"],
    ["a network error", offline, "none network down"],
  ];
  for (const [name, answer, want] of failures) {
    got = await run([answer, renewed], { n: 3 });
    assert.deepEqual(got.results, [want, want, want], name);
    assert.equal(server.refreshes.length, 1, `${name}: one refresh`);
    assert.equal(signedIn(), true, `${name} keeps the session`);
    const first = server.refreshes[0];
    assert.equal(await got.get(), "ok", `after ${name}`);
    assert.deepEqual(server.refreshes, [first, first], `${name}: the same credential`);
  }

  if (cookie) {
    // The refresh is behind CSRF: a 403 is retried once with a fresh token.
    got = await run([() => failure(403, "csrf"), () => failure(503, "busy")]);
    assert.deepEqual(got.results, ["503 busy"]);
    assert.equal(signedIn(), true, "a 503 after the CSRF retry keeps the session");

    got = await run([() => failure(403, "csrf"), () => failure(403, "csrf")]);
    assert.deepEqual(got.results, ["401 expired"]);
    assert.equal(signedIn(), false, "a 403 with a fresh token ends the session");

    // With no fresh token the second 403 says nothing about the session.
    got = await run([() => failure(403, "csrf"), () => failure(403, "csrf")], {
      csrf: () => failure(503, "busy"),
    });
    assert.deepEqual(got.results, ["403 csrf"]);
    assert.equal(signedIn(), true, "a failed GET /auth/csrf keeps the session");

    got = await run([], { csrf: offline });
    assert.deepEqual(got.results, ["none network down"]);
    assert.equal(signedIn(), true, "an unreachable GET /auth/csrf keeps the session");
  } else {
    // An answer without tokens has spent the refresh token.
    got = await run([() => new Response(null, { status: 204 })]);
    assert.deepEqual(got.results, ["401 expired"]);
    assert.equal(signedIn(), false, "a refresh without tokens ends the session");
  }
  console.log("ok");
} finally {
  await vite.close();
}
