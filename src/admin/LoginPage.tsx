import { BrandMark, pageTitle, siteName } from "@/brand";
import { useEffect, useState } from "react";
import { Navigate, useLocation, useNavigate } from "react-router";
import "@/styles/admin-controls.css";
import "@/styles/login.css";
import { useAuth } from "./AuthContext";
import { AuthUnavailable } from "./AuthUnavailable";
import { useToast } from "@/components/ToastContext";
import * as api from "./api";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import { newPasswordError } from "./newPassword";
import { PasswordInput } from "./PasswordInput";
import { loginErrorMessage } from "./loginError";

function loginReturnPath(state: unknown, fallback: string): string {
  const from = (state as { from?: unknown } | null)?.from;
  if (typeof from === "string" && from.startsWith("/") && !from.startsWith("//")) return from;
  return fallback;
}

export function LoginPage() {
  const preview = useIsolatedPreview();
  const { status, login, refresh } = useAuth();
  const [u, setU] = useState("");
  const [p, setP] = useState("");
  const [p2, setP2] = useState("");
  const [setupRequired, setSetupRequired] = useState<boolean | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const navigate = useNavigate();
  const location = useLocation();
  const { show } = useToast();
  const passwordMismatch = setupRequired === true && p2.length > 0 && p !== p2;

  useEffect(() => {
    document.title = pageTitle("登录");
    let active = true;
    api.setupStatus()
      .then((res) => {
        if (active) setSetupRequired(res.required);
      })
      .catch((e) => {
        if (active) {
          setSetupRequired(false);
          setErr(e instanceof Error ? e.message : "初始化状态检查失败");
        }
      });
    return () => {
      active = false;
    };
  }, []);

  if (status === "loading" || setupRequired === null || (setupRequired && preview.status === "unknown")) {
    return (
      <div className="admin-loading-screen">
        <div className="admin-loading-screen__inner" role="status">
          <BrandMark className="v8-brand-mark v8-brand-mark--lg" />
          <span>检查登录状态...</span>
        </div>
      </div>
    );
  }

  if (setupRequired && preview.isolated) {
    return <div className="admin-loading-screen" role="status">隔离预览需要预先创建登录账号，请联系管理员。</div>;
  }

  if (status === "unavailable") {
    return <AuthUnavailable />;
  }

  // 已登录：受保护路由回到来源页，直接登录默认去视频首页
  if (status === "authed") {
    return <Navigate to={loginReturnPath(location.state, "/")} replace />;
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setErr(null);
    if (setupRequired && p !== p2) {
      setErr("两次输入的密码不一致");
      return;
    }
    if (setupRequired) {
      const message = newPasswordError(p);
      if (message) {
        setErr(message);
        return;
      }
    }
    setLoading(true);
    try {
      if (setupRequired) {
        await api.setupAdmin(u, p);
        await refresh();
        setSetupRequired(false);
        show("管理员账号已设置", "success");
        navigate(loginReturnPath(location.state, "/admin"), { replace: true });
        return;
      } else {
        await login(u, p);
        show("登录成功", "success");
        // Protected routes return to their original path (for both roles);
        // a direct /login visit keeps the video home landing.
        navigate(loginReturnPath(location.state, "/"), { replace: true });
        return;
      }
    } catch (e) {
      setErr(loginErrorMessage(e, setupRequired === true));
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="admin-login">
      <form className="admin-login__card" onSubmit={handleSubmit}>
        <div className="admin-login__brand">
          <BrandMark className="v8-brand-mark v8-brand-mark--lg" />
          <div className="admin-login__copy">
            <h1 className="admin-login__title">
              {siteName} · {setupRequired ? "初始化管理员账号" : "登录"}
            </h1>
            <p className="admin-login__subtitle">
              {setupRequired ? "首次使用，请设置管理员用户名和密码" : "使用账号登录私人媒体库"}
            </p>
          </div>
        </div>
        <div className="admin-form">
          <div className="admin-form__row">
            <label htmlFor="admin-login-username">用户名</label>
            <input
              id="admin-login-username"
              autoFocus
              value={u}
              onChange={(e) => setU(e.target.value)}
              autoComplete="username"
            />
          </div>
          <div className="admin-form__row">
            <label htmlFor="admin-login-password">密码</label>
            <PasswordInput
              id="admin-login-password"
              value={p}
              onChange={(e) => setP(e.target.value)}
              autoComplete={setupRequired ? "new-password" : "current-password"}
            />
          </div>
          {setupRequired && (
            <div className="admin-form__row">
              <label htmlFor="admin-login-password-confirm">确认密码</label>
              <PasswordInput
                id="admin-login-password-confirm"
                value={p2}
                onChange={(e) => setP2(e.target.value)}
                autoComplete="new-password"
                className={passwordMismatch ? "is-invalid" : undefined}
                aria-invalid={passwordMismatch ? "true" : undefined}
                aria-describedby={passwordMismatch ? "admin-login-password-confirm-error" : undefined}
              />
              {passwordMismatch && (
                <div className="admin-form__error" id="admin-login-password-confirm-error">
                  密码不一致
                </div>
              )}
            </div>
          )}
          <button
            className="admin-btn is-primary"
            type="submit"
            disabled={loading || !u || !p || (setupRequired && (!p2 || passwordMismatch))}
          >
            {loading
              ? setupRequired
                ? "保存中..."
                : "登录中..."
              : setupRequired
              ? "保存并进入"
              : "登录"}
          </button>
          {err && <div className="admin-login__error">{err}</div>}
        </div>
      </form>
    </div>
  );
}
