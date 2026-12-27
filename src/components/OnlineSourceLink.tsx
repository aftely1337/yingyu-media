import { Link, useLocation, type LinkProps } from "react-router";
import { onlineSourceNavigationState } from "@/lib/onlineSourceNavigation";

export function OnlineSourceLink(props: Omit<LinkProps, "state" | "replace">) {
  const location = useLocation();
  const state = props.to === `${location.pathname}${location.search}`
    ? location.state
    : onlineSourceNavigationState(location);
  return <Link {...props} state={state} preventScrollReset />;
}
