import { Inbox, SearchX } from "lucide-react";

type AdminEmptyVisualProps = {
  variant: "empty" | "no-results";
  text: string;
  className?: string;
};

/** 后台空态：沿用 V8 前台的克制中性：中性描边图标 + 一行说明，不使用插画贴图。 */
export function AdminEmptyVisual({ variant, text, className = "" }: AdminEmptyVisualProps) {
  const Icon = variant === "no-results" ? SearchX : Inbox;

  return (
    <div className={`admin-empty-visual${className ? ` ${className}` : ""}`}>
      <span className="admin-empty-visual__media" aria-hidden="true">
        <Icon size={22} strokeWidth={1.6} />
      </span>
      <span className="admin-empty-visual__text">{text}</span>
    </div>
  );
}
