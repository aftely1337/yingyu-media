import { useContext, useEffect, useMemo, useSyncExternalStore } from "react";
import { AdminPortal } from "./AdminPortal";
import { useOptionalAuth } from "./AuthContext";
import { AdminResource } from "./AdminResource";

type ResourceOptions<T> = {
  queryKey?: string;
  active: boolean;
  // The caller supplies the full visibility and connectivity state.
  managedActivity?: boolean;
  intervalMs: number | null | ((data: T) => number | null);
  retryOnError?: boolean;
  maxRetries?: number;
  initialData: T;
  onUnauthorized?: () => void;
};

export function useAdminResource<T>(load: (signal: AbortSignal) => Promise<T>, options: ResourceOptions<T>) {
  const guarded = useContext(AdminPortal) !== null;
  const auth = useOptionalAuth();
  const active = options.active && (!guarded || auth?.identity === "confirmed");
  const identity = options.queryKey ?? load;
  const resource = useMemo(() => new AdminResource(load, options.initialData), [identity]);
  resource.load = load;
  const state = useSyncExternalStore(resource.subscribe, resource.getSnapshot);
  const interval = typeof options.intervalMs === "function" ? options.intervalMs(state.data) : options.intervalMs;

  useEffect(() => { resource.setInterval(interval); }, [resource, interval]);
  useEffect(() => { resource.setRetryOnError(options.retryOnError ?? true, options.maxRetries); }, [resource, options.retryOnError, options.maxRetries]);
  useEffect(() => {
    if (!active) return;
    if (guarded || options.managedActivity) {
      resource.resume();
      return () => resource.pause();
    }
    // A tab switch can deliver visibilitychange and focus in either order.
    let previous: { type: string; timeStamp: number } | undefined;
    const clearPair = () => { previous = undefined; };
    const resume = (event?: Event) => {
      if (!document.hidden && (event?.type === "visibilitychange" || event?.type === "focus")) {
        const { type, timeStamp } = event;
        if (previous && previous.type !== type && Math.abs(timeStamp - previous.timeStamp) <= 50) {
          clearPair();
          return;
        }
        previous = { type, timeStamp };
      } else {
        clearPair();
      }
      if (document.hidden) resource.pause(); else resource.resume();
    };
    document.addEventListener("visibilitychange", resume);
    window.addEventListener("blur", clearPair);
    window.addEventListener("online", resume);
    window.addEventListener("focus", resume);
    resume();
    return () => {
      resource.pause();
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("blur", clearPair);
      window.removeEventListener("online", resume);
      window.removeEventListener("focus", resume);
    };
  }, [resource, active, guarded, options.managedActivity]);
  useEffect(() => {
    if (state.unauthorized) options.onUnauthorized?.();
  }, [state.unauthorized, options.onUnauthorized]);

  return { ...state, refresh: resource.refresh, invalidate: resource.invalidate, setData: resource.setData };
}
