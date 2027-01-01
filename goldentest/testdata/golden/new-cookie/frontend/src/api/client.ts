import { createContext, useContext } from "react";

import {
  clearSession,
  getCSRFToken,
  setAuthenticated,
  setCSRFToken,
} from "../auth/session";
import { apiPath, rewriteAPIRequest } from "./apiPrefix";
import { createGombitClient } from "./generated/client";
import { bufferRetryBody, retryInit } from "./retry";

export type ApiClient = ReturnType<typeof createGombitClient>;

export const ApiClientContext = createContext<ApiClient | null>(null);

export { apiPath, apiPrefix, DEFAULT_API_PREFIX, rewriteAPIRequest } from "./apiPrefix";

/**
 * How a refresh ended: the session is "renewed", or it is over ("rejected"),
 * or the server's answer does not say, such as a 503. The session then stays,
 * so that the next request can try again, and the one that needed the refresh
 * gets that answer. With no answer at all, refreshSession throws.
 */
type RefreshResult = "renewed" | "rejected" | Response;

/**
 * Wire the generated openapi-fetch client for cookie-mode session auth
 * (M5-3). Session cookies (HttpOnly) and the CSRF cookie are managed by the
 * browser on same-origin requests; this wiring adds the X-CSRF-Token
 * double-submit header (read from the gombit_csrf cookie at request time) on
 * state-changing requests, retries once after a silent cookie refresh on 401,
 * and retries once after re-bootstrapping CSRF on a 403. The retry rebuilds
 * fetch() from buffered body bytes so POST/PATCH JSON survives. See
 * docs/auth-cookie.md.
 *
 * The CSRF bootstrap and refresh calls below use fetch directly instead of
 * the typed client: they are session infrastructure, not part of the
 * generated application contract that `gombit client generate` produces.
 * Those URLs go through apiPath() so they follow GOMBIT_API_PREFIX.
 *
 * Typed openapi-fetch calls still use `/api/v1/...` path keys (placeholder
 * OpenAPI). rewriteAPIRequest maps that default prefix to the live one.
 */
export function createAppClient(): ApiClient {
  const baseUrl = import.meta.env.VITE_API_URL ?? "";
  const client = createGombitClient({ baseUrl });

  client.use({
    async onRequest({ request }) {
      request = rewriteAPIRequest(request);
      if (isUnsafeMethod(request.method)) {
        await bootstrapCSRF();
        // Read at request time from the JS-readable gombit_csrf cookie (the
        // authoritative double-submit value) so a cookie rotated/re-minted by
        // another tab or after expiry is always matched (#250).
        const token = currentCSRFToken();
        if (token) {
          request.headers.set("X-CSRF-Token", token);
        }
      }
      return request;
    },
  });

  let refreshInFlight: Promise<RefreshResult> | null = null;
  const retryBodies = new WeakMap<Request, ArrayBuffer>();

  async function refreshSession(): Promise<RefreshResult> {
    if (refreshInFlight) {
      return refreshInFlight;
    }
    refreshInFlight = (async () => {
      try {
        await bootstrapCSRF();
        let response = await fetch(baseUrl + apiPath("/auth/refresh"), {
          method: "POST",
          credentials: "same-origin",
          headers: csrfRequestHeaders(),
        });
        if (response.status === 403) {
          // /auth/refresh is itself CSRF-protected: a stale/rotated cookie 403s
          // it. Force a fresh CSRF pair and retry the refresh once before giving
          // up, so a bad cookie can't strand a still-valid session (#250).
          setCSRFToken(undefined);
          await bootstrapCSRF(true);
          response = await fetch(baseUrl + apiPath("/auth/refresh"), {
            method: "POST",
            credentials: "same-origin",
            headers: csrfRequestHeaders(),
          });
        }
        if (response.ok) {
          setAuthenticated(true);
          return "renewed";
        }
        // A 403 only counts with the fresh CSRF token: when GET /auth/csrf
        // failed there is none, and the refresh was never judged.
        if (response.status === 401 || (response.status === 403 && getCSRFToken())) {
          clearSession();
          return "rejected";
        }
        return response;
      } finally {
        refreshInFlight = null;
      }
    })();
    return refreshInFlight;
  }

  client.use({
    async onRequest({ request }) {
      await bufferRetryBody(request, retryBodies);
      return request;
    },
    async onResponse({ request, response }) {
      // Bounded recovery: a CSRF 403 (rotated/expired cookie) and a session 401
      // (expired access cookie) can each occur — and consecutively on the same
      // write, e.g. a 403 whose recovered retry then 401s. Recover each kind at
      // most once, in either order, re-evaluating after each retry and rebuilding
      // the request from the buffered body. CSRF recovery runs for auth endpoints
      // too (they are CSRF-protected); the auth-URL exclusion applies only to the
      // 401 refresh loop (#250).
      const replay = () => {
        const headers = new Headers(request.headers);
        const token = currentCSRFToken();
        if (token) {
          headers.set("X-CSRF-Token", token);
        }
        return fetch(request.url, retryInit(request, headers, retryBodies.get(request)));
      };
      let csrfRetried = false;
      let authRetried = false;
      for (let i = 0; i < 2; i++) {
        if (response.status === 403 && isUnsafeMethod(request.method) && !csrfRetried) {
          csrfRetried = true;
          setCSRFToken(undefined);
          await bootstrapCSRF(true);
          response = await replay();
          continue;
        }
        if (response.status === 401 && !isAuthURL(request.url) && !authRetried) {
          authRetried = true;
          const refreshed = await refreshSession();
          if (refreshed instanceof Response) {
            return refreshed.clone(); // concurrent requests share it
          }
          if (refreshed === "rejected") {
            break;
          }
          response = await replay();
          continue;
        }
        break;
      }
      return response;
    },
  });
  return client;
}

let csrfInFlight: Promise<void> | null = null;

/**
 * Ensures a CSRF cookie exists and mirrors its token in memory. Keys off the
 * JS-readable gombit_csrf cookie, not the in-memory token: if the cookie is
 * already present this is a no-op, so concurrent tabs converge on the one
 * shared cookie. GET /auth/csrf reuses a valid cookie server-side (#250), so
 * overlapping bootstraps no longer rotate it. Pass force=true to re-fetch even
 * when a cookie is present (403 recovery). Concurrent callers share one
 * in-flight promise; unsafe requests and silent refresh await this before POST.
 */
export function bootstrapCSRF(force = false): Promise<void> {
  if (!force && readCSRFCookie()) {
    return Promise.resolve();
  }
  if (csrfInFlight) {
    return csrfInFlight;
  }
  csrfInFlight = (async () => {
    try {
      const baseUrl = import.meta.env.VITE_API_URL ?? "";
      const response = await fetch(baseUrl + apiPath("/auth/csrf"), {
        credentials: "same-origin",
      });
      if (!response.ok) {
        return;
      }
      const body = (await response.json()) as { data?: { csrf_token?: string } };
      if (body.data?.csrf_token) {
        setCSRFToken(body.data.csrf_token);
      }
    } finally {
      csrfInFlight = null;
    }
  })();
  return csrfInFlight;
}

/**
 * Reads the JS-readable gombit_csrf cookie — the authoritative double-submit
 * value. The cookie is deliberately not HttpOnly so the SPA can echo it.
 */
function readCSRFCookie(): string {
  if (typeof document === "undefined") {
    return "";
  }
  const match = document.cookie.match(/(?:^|;\s*)gombit_csrf=([^;]*)/);
  if (!match) {
    return "";
  }
  // The server token is hex + "." (no encoding), but a malformed cookie such as
  // "gombit_csrf=%" would make decodeURIComponent throw a URIError before any
  // request is sent — stranding the tab before the server can replace the bad
  // cookie. Decode best-effort; fall back to the raw value so it still reaches
  // the server (which rejects it, triggering 403 recovery) instead of crashing.
  try {
    return decodeURIComponent(match[1]);
  } catch {
    return match[1];
  }
}

/** Current CSRF token: the live cookie wins over the in-memory mirror. */
function currentCSRFToken(): string {
  return readCSRFCookie() || getCSRFToken() || "";
}

function csrfRequestHeaders(): HeadersInit {
  const token = currentCSRFToken();
  return token ? { "X-CSRF-Token": token } : {};
}

export function useApiClient(): ApiClient {
  const client = useContext(ApiClientContext);
  if (client === null) {
    throw new Error("useApiClient must be used within AppProviders");
  }
  return client;
}

function isUnsafeMethod(method: string): boolean {
  return method !== "GET" && method !== "HEAD" && method !== "OPTIONS";
}

function isAuthURL(url: string): boolean {
  try {
    const path = new URL(url, "http://gombit.invalid").pathname;
    return (
      path.endsWith("/auth/login") ||
      path.endsWith("/auth/refresh") ||
      path.endsWith("/auth/logout") ||
      path.endsWith("/auth/register") ||
      path.endsWith("/auth/csrf")
    );
  } catch {
    return url.includes("/auth/");
  }
}

