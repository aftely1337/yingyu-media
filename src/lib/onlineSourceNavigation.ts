import type { Location } from "react-router";

export type OnlineSourceReturn = { key: string; href: string };

export function readOnlineSourceReturn(state: unknown, target: "from" | "list"): OnlineSourceReturn | null {
  if (!state || typeof state !== "object" || !("onlineSource" in state)) return null;
  const navigation = state.onlineSource;
  if (!navigation || typeof navigation !== "object") return null;
  const value = target === "from"
    ? ("from" in navigation ? navigation.from : null)
    : ("list" in navigation ? navigation.list : null);
  if (!value || typeof value !== "object" || !("key" in value) || !("href" in value)) return null;
  if (typeof value.key !== "string" || typeof value.href !== "string") return null;
  if (!value.href.startsWith("/sources?")) return null;
  return { key: value.key, href: value.href };
}

export function onlineSourceNavigationState(location: Location) {
  const from = { key: location.key, href: `${location.pathname}${location.search}` };
  const list = new URLSearchParams(location.search).get("item")
    ? readOnlineSourceReturn(location.state, "list")
    : from;
  return { onlineSource: { from, list } };
}
