import { createContext, useContext } from "react";

import {
  applyTokenPair,
  clearSession,
  getAccessToken,
  getRefreshToken,
} from "../auth/session";
import { rewriteAPIRequest } from "./apiPrefix";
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
 * Wire the generated openapi-fetch client. VITE_API_URL is public; empty
 * means same-origin so the Vite `/api` proxy used by `gombit dev` works.
 *
 * Typed calls use `/api/v1/...` OpenAPI path keys. rewriteAPIRequest maps
 * that default prefix to the live GOMBIT_API_PREFIX so changing `.env`
 * does not require regenerating frontend source.
 *
 * On 401, rotate the in-memory refresh token once and retry. Concurrent
 * 401s share that refresh instead of returning stale failures. Tokens are
 * never written to web storage. The retry rebuilds fetch() from buffered
 * body bytes so POST/PATCH JSON survives silent refresh.
 */
export function createAppClient(): ApiClient {
  const baseUrl = import.meta.env.VITE_API_URL ?? "";
  const client = createGombitClient({
    baseUrl,
    getAccessToken,
  });

  let refreshInFlight: Promise<RefreshResult> | null = null;
  const retryBodies = new WeakMap<Request, ArrayBuffer>();

  async function refreshSession(): Promise<RefreshResult> {
    if (refreshInFlight) {
      return refreshInFlight;
    }
    const currentRefresh = getRefreshToken();
    if (!currentRefresh) {
      return "rejected";
    }
    refreshInFlight = (async () => {
      try {
        const { data, error, response } = await client.POST("/api/v1/auth/refresh", {
          body: { refresh_token: currentRefresh },
        });
        if (response.status === 401 || (response.ok && !data)) {
          clearSession();
          return "rejected";
        }
        if (!data) {
          // The client has read the body, so build the answer again.
          const body = typeof error === "string" ? error : JSON.stringify(error);
          return new Response(body, response);
        }
        applyTokenPair(data.data);
        return "renewed";
      } finally {
        refreshInFlight = null;
      }
    })();
    return refreshInFlight;
  }

  client.use({
    async onRequest({ request }) {
      request = rewriteAPIRequest(request);
      await bufferRetryBody(request, retryBodies);
      return request;
    },
    async onResponse({ request, response }) {
      if (response.status !== 401 || isAuthURL(request.url)) {
        return response;
      }
      const refreshed = await refreshSession();
      if (refreshed instanceof Response) {
        return refreshed.clone(); // concurrent requests share it
      }
      if (refreshed === "rejected") {
        return response;
      }
      const headers = new Headers(request.headers);
      const access = getAccessToken();
      if (access) {
        headers.set("Authorization", `Bearer ${access}`);
      }
      return fetch(request.url, retryInit(request, headers, retryBodies.get(request)));
    },
  });
  return client;
}

export function useApiClient(): ApiClient {
  const client = useContext(ApiClientContext);
  if (client === null) {
    throw new Error("useApiClient must be used within AppProviders");
  }
  return client;
}

function isAuthURL(url: string): boolean {
  try {
    const path = new URL(url, "http://gombit.invalid").pathname;
    return (
      path.endsWith("/auth/login") ||
      path.endsWith("/auth/refresh") ||
      path.endsWith("/auth/logout") ||
      path.endsWith("/auth/register")
    );
  } catch {
    return url.includes("/auth/");
  }
}

