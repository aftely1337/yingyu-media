import type { PlaybackSource } from "@91/client/playback";

// Keep opaque snapshot positions in this tab only. The server checks ownership
// and expiry when creating the next recommendation snapshot.
const MAX_SEEN = 64;
const POSITION = /^[0-9a-f]{32}:[1-9][0-9]{0,9}$/;

function storageKey(userId: number) {
  return "shorts:seen:" + userId;
}

export function shortsSeenHints(userId: number | null): string {
  if (!userId) return "";
  try {
    const raw = sessionStorage.getItem(storageKey(userId)) ?? "";
    return raw.split(",").filter(key => POSITION.test(key)).slice(-MAX_SEEN).join(",");
  } catch {
    return "";
  }
}

// Keep disjoint media-time ranges for this activation only. When fragmented,
// forget a short range rather than filling in a gap the viewer skipped.
function addRange(ranges: [number, number][], start: number, end: number) {
  let first = 0;
  while (first < ranges.length && ranges[first][1] < start) first++;
  let next = first;
  while (next < ranges.length && ranges[next][0] <= end) {
    start = Math.min(start, ranges[next][0]);
    end = Math.max(end, ranges[next][1]);
    next++;
  }
  ranges.splice(first, next - first, [start, end]);
  if (ranges.length > 128) {
    const lengths = ranges.map(([a, b]) => b - a);
    ranges.splice(lengths.indexOf(Math.min(...lengths)), 1);
  }
}

export function observeShortsPlayback(
  video: HTMLVideoElement,
  userId: number,
  position: string,
  report?: (action: "seen" | "complete") => void,
  interrupted?: () => boolean,
  source?: () => Pick<PlaybackSource, "protocol" | "durationMs" | "startSeconds"> | null
) {
  let sent = false;
  const ranges: [number, number][] = [];
  let watched = 0;
  let lastTime = 0;
  let lastMedia: number | undefined;
  const reset = () => { lastMedia = undefined; };
  const sample = () => {
    if (interrupted?.() || document.visibilityState !== "visible" || video.paused || video.seeking ||
        video.ended || video.readyState < 3 || video.playbackRate <= 0) {
      reset();
      return;
    }
    const active = source?.();
    const media = video.currentTime + (active?.startSeconds ?? 0);
    const now = performance.now();
    const elapsed = (now - lastTime) / 1000;
    if (lastMedia !== undefined && elapsed > 0 && elapsed <= 1) {
      const played = (media - lastMedia) / video.playbackRate;
      if (played > 0 && played <= elapsed + 0.15) {
        const valid = Math.min(played, elapsed);
        watched += valid;
        addRange(ranges, lastMedia, media);
      }
    }
    lastTime = now;
    lastMedia = media;
    if (watched < 5) return;
    // HLS duration can be just the current playlist prefix. Only the probe
    // knows the full runtime, even when the media element has a finite value.
    const duration = active?.protocol === "hls" ? (active.durationMs ?? 0) / 1000 : video.duration;
    const covered = ranges.reduce((sum, [start, end]) =>
      sum + Math.max(0, Math.min(duration, end) - Math.max(0, start)), 0);
    const complete = (!source || !!active) && Number.isFinite(duration) && duration > 0 && covered >= duration * 0.8;
    if (complete || !report) stop();
    if (complete) report?.("complete");
    if (sent) return;
    sent = true;
    if (!complete) report?.("seen");
    const recent = shortsSeenHints(userId).split(",").filter(key => key && key !== position);
    recent.push(position);
    try {
      sessionStorage.setItem(storageKey(userId), recent.slice(-MAX_SEEN).join(","));
    } catch {
      // Private browsing can disable storage. Playback is independent of it.
    }
  };
  const interruptions = ["pause", "waiting", "seeking", "emptied", "ratechange"];
  function stop() {
    video.removeEventListener("playing", sample);
    video.removeEventListener("timeupdate", sample);
    document.removeEventListener("visibilitychange", reset);
    for (const event of interruptions) video.removeEventListener(event, reset);
  }
  video.addEventListener("playing", sample);
  video.addEventListener("timeupdate", sample);
  document.addEventListener("visibilitychange", reset);
  for (const event of interruptions) video.addEventListener(event, reset);
  return stop;
}
