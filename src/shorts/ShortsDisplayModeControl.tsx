import { Expand, Shrink } from "lucide-react";
import { ShortsControlButton } from "./ShortsControlButton";

export type ShortsDisplayMode = "original" | "fit";

const DISPLAY_MODE_LABEL: Record<ShortsDisplayMode, string> = {
  original: "原始大小",
  fit: "适应窗口",
};

export function ShortsDisplayModeControl({
  mode,
  onChange,
}: {
  mode: ShortsDisplayMode;
  onChange: (mode: ShortsDisplayMode) => void;
}) {
  return (
    <div
      className="shorts-display-mode"
      role="group"
      aria-label="画面大小"
      onPointerDownCapture={(event) => event.stopPropagation()}
      onTouchStartCapture={(event) => event.stopPropagation()}
      onMouseDownCapture={(event) => event.stopPropagation()}
      onClick={(event) => event.stopPropagation()}
    >
      <button
        type="button"
        className="shorts-display-mode__button"
        aria-label="原始大小"
        title="原始大小"
        aria-pressed={mode === "original"}
        onClick={() => onChange("original")}
      >
        <Shrink size={18} aria-hidden="true" />
      </button>
      <button
        type="button"
        className="shorts-display-mode__button"
        aria-label="适应窗口"
        title="适应窗口"
        aria-pressed={mode === "fit"}
        onClick={() => onChange("fit")}
      >
        <Expand size={18} aria-hidden="true" />
      </button>
    </div>
  );
}

/**
 * 控件栏里的单按钮形态：一个按钮在「原始大小」和「适应窗口」之间来回切换。
 * 桌面端整条顶栏是隐藏的，切换入口只能落在播放控件栏里。
 */
export function ShortsDisplayModeToggle({
  mode,
  onChange,
}: {
  mode: ShortsDisplayMode;
  onChange: (mode: ShortsDisplayMode) => void;
}) {
  const label = DISPLAY_MODE_LABEL[mode];
  return (
    <ShortsControlButton
      type="button"
      aria-label={label}
      tooltip={`画面大小：${label}`}
      onClick={() => onChange(mode === "original" ? "fit" : "original")}
    >
      {mode === "original" ? (
        <Shrink size={20} aria-hidden="true" />
      ) : (
        <Expand size={20} aria-hidden="true" />
      )}
    </ShortsControlButton>
  );
}
