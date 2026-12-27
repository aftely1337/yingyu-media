import { ReactNode, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Navigate } from "react-router";
import { bindAdmin, leaveAdmin, suspendAdmin } from "../client";
import { ToastProvider } from "../components/ToastContext";
import { useAdminIdentityCheck, useAuth } from "./AuthContext";
import { AuthUnavailable } from "./AuthUnavailable";
import { AdminPortal } from "./AdminPortal";

export function RequireAdmin({ children }: { children: ReactNode }) {
  const { status, isAdmin, userId } = useAuth();

  if (status === "loading") return null;
  if (status === "unavailable" || (isAdmin && userId === null)) return <AuthUnavailable />;
  if (!isAdmin || userId === null) return <Navigate to="/" replace />;

  return <AdminSession key={userId} owner={userId}>{children}</AdminSession>;
}

function AdminSession({ owner, children }: { owner: number; children: ReactNode }) {
  const { identity } = useAuth();
  const slot = useRef<HTMLDivElement>(null);
  const [host] = useState(() => {
    const element = document.createElement("div");
    element.className = "admin-session";
    return element;
  });
  const [mounted, setMounted] = useState(false);
  const confirmed = identity === "confirmed" && !document.hidden && navigator.onLine;

  useLayoutEffect(() => leaveAdmin, []);

  useAdminIdentityCheck();

  // Detach the entire subtree, including dialogs, without losing in-memory edits.
  useLayoutEffect(() => {
    if (!confirmed) return;
    if (!bindAdmin(owner)) {
      // A new document also retires callbacks that can issue follow-up writes.
      window.location.reload();
      return;
    }
    slot.current!.append(host);
    setMounted(true);
    return () => {
      host.remove();
      suspendAdmin();
    };
  }, [confirmed, host, owner]);

  return (
    <>
      <div ref={slot} style={{ display: "contents" }} />
      {mounted && createPortal(
        <AdminPortal.Provider value={host}>
          <ToastProvider target={host}>{children}</ToastProvider>
        </AdminPortal.Provider>, host
      )}
      {identity === "failed" && <AuthUnavailable />}
      {identity === "pending" && (
        <div role="status">{navigator.onLine ? "正在核对管理员身份…" : "等待联网并核对管理员身份…"}</div>
      )}
    </>
  );
}
