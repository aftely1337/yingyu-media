import { createClient } from "@91/client";

// An async operation started in this document must never adopt a different
// administrator's cookie, even if a cross-tab notification arrives late.
let owner: number | undefined;
let session: AbortController | undefined;

export function bindAdmin(userId: number) {
  if (owner !== undefined && owner !== userId) return false;
  owner = userId;
  session = new AbortController();
  return true;
}

export function suspendAdmin() {
  session?.abort();
}

// Retire pending work but keep the expected owner for late admin callbacks.
export function leaveAdmin() {
  suspendAdmin();
  session = undefined;
}

export const client = createClient({
  fetch(input, init) {
    const path = String(input);
    if (owner === undefined || !(path.startsWith("/admin/api/") || path.startsWith("/api/upload"))) {
      return fetch(input, init);
    }
    return adminFetch(owner, input, init, session?.signal);
  },
});

// Public routes can mount without RequireAdmin. Bind each action to the
// confirmed owner captured by its UI, independent of the admin route client.
export function createPublicAdmin(owner: number, signal: AbortSignal, rejected: () => void) {
  const { admin, videos, http } = createClient({
    fetch: (input, init) => adminFetch(owner, input, init, signal, rejected),
  });
  return { owner, signal, admin, videos, http };
}

async function adminFetch(
  owner: number,
  input: RequestInfo | URL,
  init?: RequestInit,
  scope?: AbortSignal,
  rejected?: () => void,
) {
  const headers = new Headers(init?.headers);
  headers.set("X-Admin-User", String(owner));
  const signal = scope && init?.signal ? AbortSignal.any([init.signal, scope]) : scope ?? init?.signal;
  signal?.throwIfAborted();
  const response = await fetch(input, { ...init, headers, signal });
  signal?.throwIfAborted();
  if (response.headers.get("X-Admin-Recheck")) {
    rejected?.();
    window.dispatchEvent(new Event("admin-session-changed"));
    throw new DOMException("Session changed", "AbortError");
  }
  return response;
}
