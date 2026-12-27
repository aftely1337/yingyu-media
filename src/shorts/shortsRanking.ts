function rankingKey(userId: number) {
  return "shorts:liked-last:" + userId;
}

export function readLikedLast(userId: number | null): boolean {
  if (!userId || !Number.isSafeInteger(userId) || userId < 1) return false;
  try {
    return localStorage.getItem(rankingKey(userId)) === "1";
  } catch {
    return false;
  }
}

export function saveLikedLast(userId: number | null, enabled: boolean): boolean {
  if (!userId || !Number.isSafeInteger(userId) || userId < 1) return false;
  try {
    if (enabled) localStorage.setItem(rankingKey(userId), "1");
    else localStorage.removeItem(rankingKey(userId));
    return true;
  } catch {
    return false;
  }
}
