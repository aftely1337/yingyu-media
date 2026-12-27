// 主题系统：管理 <html data-theme> 属性 + localStorage 缓存。
//
// 配色偏好（preference）：
//   - auto（默认）：实时跟随系统 prefers-color-scheme，系统切换时立即更新；
//   - light / dark：手动覆盖，直到用户切回「跟随系统」。
//
// 流程：
//   1. index.html 内联脚本在挂载前把偏好解析为 <html data-theme>，避免首屏闪烁。
//   2. main.tsx 调 initThemePreference()，安装系统配色变化监听并同步偏好。
//   3. 顶栏配色菜单或管理后台调 applyThemePreference()/applyTheme()，立刻生效。

import { client } from "../client";
import type { Theme } from "@91/client/types";
export type { Theme } from "@91/client/types";

export type ThemePreference = "auto" | "light" | "dark";

export const THEMES: Theme[] = ["dark", "light"];
export const THEME_PREFERENCES: ThemePreference[] = ["auto", "light", "dark"];
const STORAGE_KEY = "video-site:theme";
const PREF_STORAGE_KEY = "video-site:theme-pref";
const PREF_EVENT = "video-site:theme-pref-change";
const DARK_QUERY = "(prefers-color-scheme: dark)";

export function isTheme(value: unknown): value is Theme {
  return value === "dark" || value === "light";
}

export function isThemePreference(value: unknown): value is ThemePreference {
  return value === "auto" || value === "light" || value === "dark";
}

/** 当前系统配色；无 matchMedia（如测试环境）时按浅色处理。 */
export function getSystemTheme(): Theme {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return "light";
  }
  try {
    return window.matchMedia(DARK_QUERY).matches ? "dark" : "light";
  } catch {
    return "light";
  }
}

export function getThemePreference(): ThemePreference {
  if (typeof window === "undefined") return "auto";
  try {
    const raw = window.localStorage.getItem(PREF_STORAGE_KEY);
    if (isThemePreference(raw)) return raw;
  } catch {
    // 隐私模式 / 禁用存储：保持默认跟随系统
  }
  return "auto";
}

export function resolveTheme(pref: ThemePreference): Theme {
  return pref === "auto" ? getSystemTheme() : pref;
}

/**
 * 拿到当前 DOM 上生效的主题。如果 <html data-theme> 没设，返回解析后的系统主题。
 */
export function getCurrentTheme(): Theme {
  if (typeof document === "undefined") return "dark";
  const v = document.documentElement.getAttribute("data-theme");
  if (isTheme(v)) return v;
  return resolveTheme(getThemePreference());
}

function writeDomTheme(theme: Theme, pref: ThemePreference): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  root.setAttribute("data-theme", theme);
  root.setAttribute("data-theme-pref", pref);
}

function emitPreferenceChange(pref: ThemePreference, theme: Theme): void {
  if (typeof window === "undefined" || typeof window.dispatchEvent !== "function") return;
  try {
    window.dispatchEvent(new CustomEvent(PREF_EVENT, { detail: { pref, theme } }));
  } catch {
    // 老环境没有 CustomEvent：忽略，下次挂载会重新读取
  }
}

/** 应用配色偏好并持久化。 */
export function applyThemePreference(pref: ThemePreference): Theme {
  const nextPref: ThemePreference = isThemePreference(pref) ? pref : "auto";
  const theme = resolveTheme(nextPref);
  writeDomTheme(theme, nextPref);
  try {
    localStorage.setItem(PREF_STORAGE_KEY, nextPref);
    if (nextPref !== "auto") {
      localStorage.setItem(STORAGE_KEY, theme);
    } else {
      localStorage.removeItem(STORAGE_KEY);
    }
  } catch {
    // 隐私模式 / quota 用尽：忽略
  }
  emitPreferenceChange(nextPref, theme);
  return theme;
}

/**
 * 立即把主题应用到 <html data-theme> 并写入 localStorage。
 * 作为显式手动覆盖（管理后台切换沿用此入口）。
 */
export function applyTheme(theme: Theme | string | undefined | null): void {
  if (!isTheme(theme)) {
    return;
  }
  applyThemePreference(theme);
}

export function subscribeThemePreference(listener: (pref: ThemePreference) => void): () => void {
  if (typeof window === "undefined") return () => {};
  const onChange = () => listener(getThemePreference());
  window.addEventListener(PREF_EVENT, onChange);
  window.addEventListener("storage", onChange);
  return () => {
    window.removeEventListener(PREF_EVENT, onChange);
    window.removeEventListener("storage", onChange);
  };
}

let initialized = false;
let mediaQuery: MediaQueryList | null = null;

/** 启动时调用一次：解析偏好、写入 DOM，并安装系统配色实时监听。 */
export function initThemePreference(): Theme {
  const pref = getThemePreference();
  const theme = resolveTheme(pref);
  writeDomTheme(theme, pref);

  if (!initialized && typeof window !== "undefined" && typeof window.matchMedia === "function") {
    try {
      mediaQuery = window.matchMedia(DARK_QUERY);
      const onSystemChange = () => {
        if (getThemePreference() !== "auto") return;
        const next = resolveTheme("auto");
        writeDomTheme(next, "auto");
        emitPreferenceChange("auto", next);
      };
      if (typeof mediaQuery.addEventListener === "function") {
        mediaQuery.addEventListener("change", onSystemChange);
      } else if (typeof mediaQuery.addListener === "function") {
        mediaQuery.addListener(onSystemChange);
      }
      initialized = true;
    } catch {
      // 无 matchMedia 支持：保持一次性解析
    }
  }
  return theme;
}

/**
 * 从公开端点 /api/settings/theme 拉服务端配置的主题，覆盖本地。
 * 失败时不抛错，只是保持本地缓存的值。
 */
export async function syncThemeFromServer(): Promise<Theme> {
  try {
    const data = await client.settings.theme();
    if (isTheme(data.theme)) {
      applyTheme(data.theme);
      return data.theme;
    }
  } catch {
    // 网络失败：保留 localStorage / data-theme 的现状
  }
  return getCurrentTheme();
}
