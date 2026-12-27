import type { OnlineSourceCookieStatus } from "./api";

export function onlineSourceCookieLabel(status: OnlineSourceCookieStatus) {
  if (!status.configured) return "未配置";
  if (status.validation === "valid") return "验证通过";
  if (status.validation === "failed") return "验证未通过";
  return "已配置，待验证";
}

export function onlineSourceCookieTone(status: OnlineSourceCookieStatus) {
  if (!status.configured) return "muted";
  if (status.validation === "valid") return "ok";
  if (status.validation === "failed") return "error";
  return "info";
}

