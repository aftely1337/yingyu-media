import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { Check, Home, Loader2, LogOut, Moon, RefreshCw, Sun } from "lucide-react";
import { type ThemePreference } from "@/lib/theme";
import { useCurrentTheme } from "@/lib/useCurrentTheme";
import { useThemePreference } from "@/lib/useThemePreference";
import { useNativeBackHandler } from "@/lib/useNativeBack";

type ThemeOption = {
  value: ThemePreference;
  label: string;
  desc: string;
};

const THEME_OPTIONS: ThemeOption[] = [
  { value: "auto", label: "跟随系统", desc: "随系统外观实时切换" },
  { value: "light", label: "白色", desc: "中性白底、黑字" },
  { value: "dark", label: "黑色", desc: "中性黑底、白字" },
];

type AdminGlobalActionsProps = {
  checkingUpdate: boolean;
  loggingOut: boolean;
  isolated?: boolean;
  onCheckUpdate: () => void;
  onLogout: () => void;
};

/**
 * 后台布局级操作区。侧边栏只保留后台页面导航，返回主站、主题、更新和退出等
 * 全局操作统一放在这里，避免桌面端与移动端维护两套行为。
 *
 * 主题与前台共用同一套本地偏好（跟随系统 / 白色 / 黑色），不再在进入后台时
 * 用服务端旧主题覆盖本机偏好，也不改写全站访客的主题设置。
 */
export function AdminGlobalActions({
  checkingUpdate,
  loggingOut,
  isolated = false,
  onCheckUpdate,
  onLogout,
}: AdminGlobalActionsProps) {
  const actionsRef = useRef<HTMLDivElement>(null);
  const themeTriggerRef = useRef<HTMLButtonElement>(null);
  const [themeMenuOpen, setThemeMenuOpen] = useState(false);
  const theme = useCurrentTheme();
  const { pref: themePref, setPref: setThemePref } = useThemePreference();
  useNativeBackHandler(themeMenuOpen, () => {
    setThemeMenuOpen(false);
    themeTriggerRef.current?.focus();
  }, "menu");

  useEffect(() => {
    if (!themeMenuOpen) return;

    function handlePointerDown(event: PointerEvent) {
      if (!actionsRef.current?.contains(event.target as Node)) {
        setThemeMenuOpen(false);
      }
    }

    function handleKeyDown(event: KeyboardEvent) {
      if (event.key !== "Escape") return;
      setThemeMenuOpen(false);
      themeTriggerRef.current?.focus();
    }

    document.addEventListener("pointerdown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("pointerdown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [themeMenuOpen]);

  function chooseTheme(next: ThemePreference) {
    setThemePref(next);
    setThemeMenuOpen(false);
  }

  const themeLabel = themePref === "auto" ? "自动" : themePref === "light" ? "白色" : "黑色";
  const themeTitle = `主题外观：${themePref === "auto" ? "跟随系统" : themeLabel}`;

  return (
    <div
      ref={actionsRef}
      className="admin-global-actions"
      role="toolbar"
      aria-label="后台全局操作"
    >
      <Link
        to="/"
        className="admin-global-action"
        title="返回主站"
        aria-label="返回主站"
      >
        <Home size={18} aria-hidden="true" />
      </Link>

      <button
        ref={themeTriggerRef}
        type="button"
        className={`admin-global-action${themeMenuOpen ? " is-active" : ""}`}
        onClick={() => setThemeMenuOpen((open) => !open)}
        title="主题外观"
        aria-label={themeTitle}
        aria-haspopup="menu"
        aria-expanded={themeMenuOpen}
        aria-controls="admin-theme-menu"
      >
        {theme === "dark" ? (
          <Moon size={18} aria-hidden="true" />
        ) : (
          <Sun size={18} aria-hidden="true" />
        )}
      </button>

      {!isolated && (
        <button
          type="button"
          className="admin-global-action"
          onClick={onCheckUpdate}
          disabled={checkingUpdate}
          title={checkingUpdate ? "正在检查更新" : "检查更新"}
          aria-label={checkingUpdate ? "正在检查更新" : "检查更新"}
        >
          {checkingUpdate ? (
            <Loader2 className="admin-global-action__spin" size={18} aria-hidden="true" />
          ) : (
            <RefreshCw size={18} aria-hidden="true" />
          )}
        </button>
      )}

      <button
        type="button"
        className="admin-global-action admin-global-action--danger"
        onClick={onLogout}
        disabled={loggingOut}
        title={loggingOut ? "正在退出" : "退出登录"}
        aria-label={loggingOut ? "正在退出" : "退出登录"}
      >
        {loggingOut ? (
          <Loader2 className="admin-global-action__spin" size={18} aria-hidden="true" />
        ) : (
          <LogOut size={18} aria-hidden="true" />
        )}
      </button>

      {themeMenuOpen && (
        <div
          className="v8-theme-menu admin-theme-menu"
          id="admin-theme-menu"
          role="menu"
          aria-label="选择全站主题"
        >
          <p className="v8-theme-menu__head">配色</p>
          {THEME_OPTIONS.map((option) => {
            const active = themePref === option.value;
            const desc = option.value === "auto"
              ? `当前系统为${theme === "dark" ? "黑色" : "白色"}，系统切换时实时跟随`
              : option.desc;
            return (
              <button
                key={option.value}
                type="button"
                role="menuitemradio"
                aria-checked={active}
                className={`v8-theme-opt${active ? " is-on" : ""}`}
                data-theme-pref={option.value}
                onClick={() => chooseTheme(option.value)}
              >
                <span className="v8-theme-opt__txt">
                  <b>{option.label}</b>
                  <small>{desc}</small>
                </span>
                <span className="v8-theme-opt__check" aria-hidden="true">
                  {active ? <Check size={15} /> : null}
                </span>
              </button>
            );
          })}
          <p className="v8-theme-menu__note">布局与尺寸完全一致，只换颜色。</p>
        </div>
      )}
    </div>
  );
}
