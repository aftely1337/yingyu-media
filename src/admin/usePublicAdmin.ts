import { useLayoutEffect, useState } from "react";
import { createPublicAdmin } from "../client";
import { useOptionalToast } from "../components/ToastContext";
import { useAuth } from "./AuthContext";

export function usePublicAdmin() {
  const { status, identity, userId, isAdmin } = useAuth();
  const toast = useOptionalToast();
  const owner = status === "authed" && identity === "confirmed" && isAdmin ? userId : null;
  const [scope, setScope] = useState<ReturnType<typeof createPublicAdmin> | null>(null);

  useLayoutEffect(() => {
    if (!owner) return;
    const controller = new AbortController();
    setScope(createPublicAdmin(owner, controller.signal, () => {
      toast?.show("账号或权限已变化，已停止管理操作，请重新确认身份。", "error");
    }));
    return () => controller.abort();
  }, [owner, toast]);

  return scope && scope.owner === owner && !scope.signal.aborted ? scope : null;
}
