// Public preview policy reader. The legacy site's hover preview is gated by
// /api/settings/preview; the V2 home card preview uses the same switch so
// deployments that disabled previews never load extra video data on hover.
let cached: boolean | null = null;
let inflight: Promise<boolean> | null = null;

export function getPreviewEnabled(): boolean {
  return cached === true;
}

export function loadPreviewEnabled(): Promise<boolean> {
  if (cached !== null) return Promise.resolve(cached);
  if (typeof window === "undefined" || typeof fetch !== "function") {
    cached = false;
    return Promise.resolve(false);
  }
  if (inflight) return inflight;
  inflight = fetch("/api/settings/preview", { credentials: "include", cache: "no-store" })
    .then(async (response) => {
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      const payload: unknown = await response.json();
      cached = Boolean(payload && typeof payload === "object" && (payload as { previewEnabled?: unknown }).previewEnabled === true);
      return cached;
    })
    .catch(() => {
      cached = false;
      return false;
    })
    .finally(() => {
      inflight = null;
    });
  return inflight;
}

export function resetPreviewSettingForTests(): void {
  cached = null;
  inflight = null;
}
