import { useEffect, useState } from "react";
import { Navigate, Outlet } from "react-router";

import { useApiClient } from "../api/client";
import { ContractError, unwrap } from "../api/generated/client";
import { isAuthenticated, setAuthenticated } from "./session";

/**
 * Cookie-mode session check (M5-3). Access/refresh tokens live in HttpOnly
 * cookies this code cannot read, so authentication is confirmed by calling
 * GET /me once per mount instead of checking an in-memory token. Only a 401
 * says there is no session; any other failure can be tried again.
 */
export function RequireAuth() {
  const client = useApiClient();
  const [status, setStatus] = useState<"checking" | "ok" | "unauthenticated" | "failed">(
    isAuthenticated() ? "ok" : "checking",
  );
  const [error, setError] = useState("");

  useEffect(() => {
    if (status !== "checking") {
      return;
    }
    let active = true;
    client
      .GET("/api/v1/me", {})
      .then((result) => unwrap(result))
      .then(() => {
        if (active) {
          setAuthenticated(true);
          setStatus("ok");
        }
      })
      .catch((err: unknown) => {
        if (!active) {
          return;
        }
        if (err instanceof ContractError && err.status === 401) {
          setStatus("unauthenticated");
          return;
        }
        setError(err instanceof Error ? err.message : "request failed");
        setStatus("failed");
      });
    return () => {
      active = false;
    };
  }, [client, status]);

  if (status === "checking") {
    return null;
  }
  if (status === "unauthenticated") {
    return <Navigate to="/login" replace />;
  }
  if (status === "failed") {
    return (
      <div role="alert">
        <p>Could not check your session: {error}</p>
        <button type="button" onClick={() => setStatus("checking")}>
          Try again
        </button>
      </div>
    );
  }
  return <Outlet />;
}
