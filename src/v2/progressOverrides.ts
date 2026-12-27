import type { V2VideoListItem, V2VideoProgress } from "@91/client";

// Recently saved playback progress kept in memory so the home grid shows the
// updated resume badge immediately after closing the player, even before the
// next feed refresh returns the server copy.
const overrides = new Map<string, V2VideoProgress>();

function keyOf(workId: string, itemId: string): string {
  return `${workId}\u0000${itemId}`;
}

export function recordProgressOverride(progress: V2VideoProgress): void {
  if (!progress.workId || !progress.itemId || !progress.saved) return;
  overrides.set(keyOf(progress.workId, progress.itemId), { ...progress });
}

export function clearProgressOverride(workId: string, itemId: string, maxRevision = Number.POSITIVE_INFINITY): void {
  const key = keyOf(workId, itemId);
  const current = overrides.get(key);
  if (!current) return;
  if (current.revision <= maxRevision) overrides.delete(key);
}

export function applyProgressOverrides(items: V2VideoListItem[]): V2VideoListItem[] {
  let changed = false;
  const next = items.map((item) => {
    const override = overrides.get(keyOf(item.workId, item.itemId));
    if (!override || !override.saved) return item;
    // Server progress advances monotonically per work; keep the override only
    // while it is at least as new as the fetched row.
    if (override.revision < item.progress.revision) return item;
    if (
      override.revision === item.progress.revision
      && override.positionMs === item.progress.positionMs
      && override.finished === item.progress.finished
      && override.saved === item.progress.saved
    ) {
      return item;
    }
    changed = true;
    return {
      ...item,
      durationMs: override.durationMs > 0 ? override.durationMs : item.durationMs,
      durationState: override.durationMs > 0 ? "ready" : item.durationState,
      progress: override,
    };
  });
  return changed ? next : items;
}

export function resetProgressOverridesForTests(): void {
  overrides.clear();
}
