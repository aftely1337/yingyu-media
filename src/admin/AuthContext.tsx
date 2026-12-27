import {
  ReactNode,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { flushSync } from "react-dom";
import * as api from "./api";
import { applyTelegramEnabled, resetTelegramAvailability } from "./telegram/availability";

type AuthStatus = "loading" | "authed" | "guest" | "unavailable";

type AuthCtx = {
  status: AuthStatus;
  role: string;
  userId: number | null;
  username: string;
  isAdmin: boolean;
  login: (username: string, password: string) => Promise<string | undefined>;
  logout: () => Promise<void>;
  refresh: (backgroundOwner?: number) => Promise<void>;
  identity: "pending" | "confirmed" | "failed";
  verifyIdentity: () => void;
  invalidateSession: () => void;
};

const Ctx = createContext<AuthCtx | null>(null);

// Marker kept for the rest of this document session after an explicit logout,
// so a route guard reached by Back does not send the next account to the
// previous account's page (for example a playing video). A fresh navigation
// clears it so bookmarks still land where they point after login.
const LOGGED_OUT_MARKER = "91:auth:logged-out";

if (typeof window !== "undefined" && typeof performance !== "undefined") {
  try {
    const [navigation] = performance.getEntriesByType("navigation") as PerformanceNavigationTiming[];
    if (navigation && navigation.type === "navigate") {
      window.sessionStorage.removeItem(LOGGED_OUT_MARKER);
    }
  } catch {
    // Storage or navigation timing may be unavailable in embedded contexts.
  }
}

export function hasExplicitLogoutMarker(): boolean {
  try {
    return window.sessionStorage.getItem(LOGGED_OUT_MARKER) === "1";
  } catch {
    return false;
  }
}

function setExplicitLogoutMarker() {
  try {
    window.sessionStorage.setItem(LOGGED_OUT_MARKER, "1");
  } catch {
    // Ignore storage failures; RequireAuth simply keeps its normal redirect.
  }
}

function clearExplicitLogoutMarker() {
  try {
    window.sessionStorage.removeItem(LOGGED_OUT_MARKER);
  } catch {
    // Ignore storage failures.
  }
}

const SESSION_CHANGE = "91:auth:changed";
const BACKGROUND_CHECK_TIMEOUT_MS = 10_000;

function notifySessionChange(channel: BroadcastChannel | null) {
  const id = String(Math.random());
  try {
    channel?.postMessage(id);
  } catch {
    // A closed or restricted channel must not prevent the storage notification.
  }
  try {
    window.localStorage.setItem(SESSION_CHANGE, id);
  } catch {
    // Storage may be disabled independently of BroadcastChannel.
  }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>("loading");
  const [role, setRole] = useState<string>("");
  const [userId, setUserId] = useState<number | null>(null);
  const [username, setUsername] = useState<string>("");

  const [identity, setIdentity] = useState<AuthCtx["identity"]>("pending");
  const channel = useRef<BroadcastChannel | null>(null);
  const checking = useRef<{ controller: AbortController; background: boolean } | null>(null);
  const cancelCheck = useCallback(() => {
    checking.current?.controller.abort();
    checking.current = null;
  }, []);

  const invalidateSession = useCallback(() => {
    cancelCheck();
    setIdentity("pending");
    resetTelegramAvailability();
    setStatus("guest");
    setRole("");
    setUserId(null);
    setUsername("");
  }, [cancelCheck]);

  const refresh = useCallback(async (backgroundOwner?: number) => {
    if (backgroundOwner !== undefined && checking.current) return;
    cancelCheck();
    const controller = new AbortController();
    const background = backgroundOwner !== undefined;
    checking.current = { controller, background };
    const expire = () => {
      if (checking.current?.controller !== controller) return;
      cancelCheck();
      flushSync(() => setIdentity("failed"));
    };
    const deadline = performance.now() + BACKGROUND_CHECK_TIMEOUT_MS;
    const timeout = background ? window.setTimeout(expire, BACKGROUND_CHECK_TIMEOUT_MS) : undefined;
    try {
      const r = await api.me(controller.signal);
      if (controller.signal.aborted) return;
      // A throttled timer may run after the response arrives.
      if (background && performance.now() >= deadline) return expire();
      if (!r.authenticated) {
        invalidateSession();
        return;
      }
      if (backgroundOwner !== undefined && r.userId === backgroundOwner && r.role === "admin") return;
      applyTelegramEnabled(r.role === "admin" && r.telegramEnabled === true);
      setIdentity("confirmed");
      setStatus("authed");
      setRole(r.role ?? "");
      setUserId(typeof r.userId === "number" && r.userId > 0 ? r.userId : null);
      setUsername(typeof r.username === "string" ? r.username : "");
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof api.APIResponseError && [401, 403].includes(error.status)) {
        invalidateSession();
        return;
      }
      setIdentity("failed");
      // A transport or server failure says nothing about whether the session is
      // valid. Keep an already authenticated screen usable, and use a distinct
      // state during initial loading so route guards do not redirect to login.
      setStatus((current) =>
        current === "authed" ? current : "unavailable"
      );
    } finally {
      window.clearTimeout(timeout);
      if (checking.current?.controller === controller) checking.current = null;
    }
  }, [cancelCheck, invalidateSession]);

  const verifyIdentity = useCallback(() => {
    if (checking.current?.background) cancelCheck();
    setIdentity("pending");
    if (!document.hidden && navigator.onLine && !checking.current) void refresh();
  }, [refresh, cancelCheck]);

  useEffect(() => {
    void refresh();
    return cancelCheck;
  }, [refresh, cancelCheck]);

  useEffect(() => {
    if (status !== "loading" && status !== "unavailable" && identity === "confirmed") return;
    const retry = () => {
      if (!document.hidden && !checking.current) void refresh();
    };
    window.addEventListener("online", retry);
    return () => window.removeEventListener("online", retry);
  }, [status, identity, refresh]);

  // A session can change in another tab while this one stays open. Re-check
  // identity when the tab regains focus so per-user V2 views can discard the
  // previous account's data before rendering again.
  useEffect(() => {
    let lastVisible = -Infinity;
    let offline = !navigator.onLine;
    const protect = () => {
      cancelCheck();
      // Remove sensitive views before a hidden or frozen page can be restored.
      flushSync(() => setIdentity("pending"));
    };
    const onSessionChange = () => {
      cancelCheck();
      flushSync(() => {
        setIdentity("pending");
        setStatus("loading");
      });
      verifyIdentity();
    };
    // The transports can deliver the same change in different orders. Legacy
    // senders used null, so only deduplicate messages with an event ID.
    const recent: string[] = [];
    const onNotice = (id: unknown) => {
      if (typeof id === "string") {
        if (recent.includes(id)) return;
        recent.push(id);
        if (recent.length > 16) recent.shift();
      }
      protect();
      verifyIdentity();
    };
    const onStorage = (event: StorageEvent) => {
      if (event.key === SESSION_CHANGE) onNotice(event.newValue);
    };
    const onVisibility = () => {
      if (document.hidden) return protect();
      lastVisible = performance.now();
      verifyIdentity();
    };
    const onOnline = () => {
      lastVisible = performance.now();
      if (offline && !document.hidden && !checking.current) flushSync(verifyIdentity);
      offline = false;
    };
    const onFocus = () => {
      if (!document.hidden && performance.now() - lastVisible > 50 && (!checking.current || checking.current.background)) {
        flushSync(verifyIdentity);
      }
    };
    const onOffline = () => {
      offline = true;
      protect();
    };
    window.addEventListener("storage", onStorage);
    try {
      if (window.BroadcastChannel) {
        channel.current = new window.BroadcastChannel(SESSION_CHANGE);
        channel.current.onmessage = (event) => onNotice(event.data);
      }
    } catch {
      // Some browsers expose the constructor but deny access in this context.
    }
    window.addEventListener("admin-session-changed", onSessionChange);
    window.addEventListener("online", onOnline);
    window.addEventListener("focus", onFocus);
    window.addEventListener("pagehide", protect);
    window.addEventListener("offline", onOffline);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      channel.current?.close();
      channel.current = null;
      window.removeEventListener("storage", onStorage);
      window.removeEventListener("admin-session-changed", onSessionChange);
      window.removeEventListener("online", onOnline);
      window.removeEventListener("focus", onFocus);
      window.removeEventListener("pagehide", protect);
      window.removeEventListener("offline", onOffline);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [refresh, verifyIdentity, cancelCheck]);

  // The back/forward cache can restore a page painted for an account that has
  // since logged out. Hide it and re-check the server session before rendering
  // again, so back never shows the previous account's data.
  useEffect(() => {
    const onPageShow = (event: PageTransitionEvent) => {
      if (!event.persisted) return;
      setIdentity("pending");
      setStatus("loading");
      if (navigator.onLine && !checking.current) void refresh();
    };
    window.addEventListener("pageshow", onPageShow);
    return () => window.removeEventListener("pageshow", onPageShow);
  }, [refresh]);

  const login = useCallback(async (u: string, p: string) => {
    cancelCheck();
    const result = await api.login(u, p);
    notifySessionChange(channel.current);
    cancelCheck();
    setIdentity("confirmed");
    clearExplicitLogoutMarker();
    applyTelegramEnabled(result.role === "admin" && result.telegramEnabled === true);
    setStatus("authed");
    setRole(result.role ?? "");
    setUserId(typeof result.userId === "number" && result.userId > 0 ? result.userId : null);
    setUsername(typeof result.username === "string" ? result.username : "");
    return result.role;
  }, [cancelCheck]);

  const logout = useCallback(async () => {
    cancelCheck();
    setIdentity("pending");
    setExplicitLogoutMarker();
    try {
      await api.logout();
      notifySessionChange(channel.current);
    } finally {
      invalidateSession();
    }
  }, [invalidateSession, cancelCheck]);

  const isAdmin = role === "admin";

  const value = useMemo(
    () => ({ status, role, userId, username, isAdmin, login, logout, refresh, identity, verifyIdentity, invalidateSession }),
    [status, role, userId, username, isAdmin, login, logout, refresh, identity, verifyIdentity, invalidateSession]
  );

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useAuth(): AuthCtx {
  const ctx = useContext(Ctx);
  if (!ctx) throw new Error("useAuth must be used inside <AuthProvider>");
  return ctx;
}

export function useAdminIdentityCheck() {
  const { identity, isAdmin, userId: owner, refresh } = useAuth();
  const confirmed = identity === "confirmed" && isAdmin;
  // If both notice paths fail, a second visible window may never receive a
  // visibilitychange. Check quietly so an unchanged owner keeps the editor.
  useEffect(() => {
    if (!confirmed || !owner) return;
    const timer = window.setInterval(() => {
      if (!document.hidden && navigator.onLine) void refresh(owner);
    }, 30_000);
    return () => window.clearInterval(timer);
  }, [confirmed, owner, refresh]);
}

// Optional variant for shared components (for example UserDataProvider) that
// unit tests also render without an AuthProvider.
export function useOptionalAuth(): AuthCtx | null {
  return useContext(Ctx);
}
