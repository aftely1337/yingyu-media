// Capture the deployment's initial title before route effects set page titles.
export const siteName = (typeof document !== "undefined" && document.title.trim()) || "映屿";
export const attribution = "基于 91 二次开发 · MIT © 2026 nianzhibai";

export function pageTitle(title: string) {
  return title + " · " + siteName;
}

export function BrandMark({ className }: { className: string }) {
  return (
    <span className={className} aria-hidden="true">
      映
    </span>
  );
}
