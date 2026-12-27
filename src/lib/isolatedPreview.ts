import { useSyncExternalStore } from "react";

export type IsolatedPreviewState = {
  status: "unknown" | "ready";
  isolated: boolean;
};

const UNKNOWN_STATE: IsolatedPreviewState = { status: "unknown", isolated: false };

let state: IsolatedPreviewState = UNKNOWN_STATE;
let inflight: Promise<void> | null = null;
const listeners = new Set<() => void>();

function publish(next: IsolatedPreviewState): void {
  if (next.status === state.status && next.isolated === state.isolated) return;
  state = next;
  for (const listener of listeners) listener();
}

export function parseIsolatedPreviewPayload(payload: unknown): boolean {
  if (!payload || typeof payload !== "object") return false;
  return (payload as { isolatedPreview?: unknown }).isolatedPreview === true;
}

export function getIsolatedPreviewState(): IsolatedPreviewState {
  return state;
}

export function isIsolatedPreview(): boolean {
  return state.isolated;
}

export function applyIsolatedPreview(isolated: boolean): void {
  publish({ status: "ready", isolated });
}

export function subscribeIsolatedPreview(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/**
 * Read the public preview policy once. Until it resolves the UI treats the
 * legacy surface as hidden so an isolated deployment never opens legacy
 * routes or requests their APIs. A failed probe keeps the normal site intact.
 */
export function loadIsolatedPreview(): Promise<void> {
  if (inflight) return inflight;
  if (typeof window === "undefined" || typeof fetch !== "function") {
    publish({ status: "ready", isolated: false });
    return Promise.resolve();
  }
  inflight = fetch("/api/settings/preview", { credentials: "include", cache: "no-store" })
    .then(async (response) => {
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      const payload: unknown = await response.json();
      publish({ status: "ready", isolated: parseIsolatedPreviewPayload(payload) });
    })
    .catch(() => {
      publish({ status: "ready", isolated: false });
    });
  return inflight;
}

export function useIsolatedPreview(): IsolatedPreviewState {
  return useSyncExternalStore(
    subscribeIsolatedPreview,
    getIsolatedPreviewState,
    () => UNKNOWN_STATE,
  );
}

export function resetIsolatedPreviewForTests(): void {
  inflight = null;
  state = UNKNOWN_STATE;
  for (const listener of listeners) listener();
}
