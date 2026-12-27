import { type ButtonHTMLAttributes } from "react";
import { ShortsTooltip } from "./ShortsTooltip";

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  tooltip: string;
  /** 没有对应按键时省略，提示里就不显示快捷键。 */
  shortcut?: string;
  tooltipAlign?: "center" | "end";
};

/** 控制栏共用的悬停提示，也支持键盘聚焦和 Escape 关闭。 */
export function ShortsControlButton({ tooltip, shortcut, tooltipAlign = "center", ...props }: Props) {
  return (
    <ShortsTooltip label={tooltip} shortcut={shortcut} align={tooltipAlign} disabled={props.disabled}>
      <button {...props} aria-keyshortcuts={shortcut} />
    </ShortsTooltip>
  );
}
