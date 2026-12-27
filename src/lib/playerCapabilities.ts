// Browser capability negotiation for adaptive playback.
//
// Only explicit capability hints enable adaptive HLS on the server; without
// them the API keeps its legacy whole-file compatibility pipeline. The hints
// are deliberately conservative: a token is only emitted when the current
// media element reports that it can decode the matching container/codec.

export const CONSERVATIVE_CAPS = "nohls";

function probeElement(video?: HTMLVideoElement | null): HTMLVideoElement | null {
  if (video) return video;
  if (typeof document === "undefined" || typeof document.createElement !== "function") return null;
  try {
    return document.createElement("video");
  } catch {
    return null;
  }
}

function canPlay(video: HTMLVideoElement | null, type: string): boolean {
  if (!video || typeof video.canPlayType !== "function") return false;
  try {
    return video.canPlayType(type) !== "";
  } catch {
    return false;
  }
}

function supportsMse(): boolean {
  if (typeof window === "undefined") return false;
  const source = (window as unknown as { MediaSource?: { isTypeSupported?: (type: string) => boolean } }).MediaSource;
  if (!source || typeof source.isTypeSupported !== "function") return false;
  try {
    return source.isTypeSupported('video/mp4; codecs="avc1.42E01E, mp4a.40.2"');
  } catch {
    return false;
  }
}

/**
 * Build the `caps` query value for the playback API. Ordering is stable so the
 * same browser produces the same cache key. `nohls` is always sent when neither
 * native HLS nor MSE is available, which keeps the legacy playbook intact.
 */
export function detectPlaybackCapabilities(video?: HTMLVideoElement | null): string {
  const element = probeElement(video);
  const mp4 = canPlay(element, "video/mp4") || canPlay(element, 'video/mp4; codecs="avc1.42E01E, mp4a.40.2"');
  const webm = canPlay(element, "video/webm") || canPlay(element, 'video/webm; codecs="vp8, vorbis"');
  const h264 = mp4 && (canPlay(element, "video/mp4") || canPlay(element, 'video/mp4; codecs="avc1.42E01E, mp4a.40.2"'));
  const h264High10 = canPlay(element, 'video/mp4; codecs="avc1.6E01E0"');
  const hevc = canPlay(element, 'video/mp4; codecs="hvc1.1.6.L93.B0"') || canPlay(element, 'video/mp4; codecs="hvc1.2.4.L120.B0"');
  const hevc10 = canPlay(element, 'video/mp4; codecs="hvc1.2.4.L120.B0"');
  const av1 = canPlay(element, 'video/mp4; codecs="av01.0.05M.08"') || canPlay(element, 'video/webm; codecs="av01.0.05M.08"');
  const vp8 = canPlay(element, 'video/webm; codecs="vp8, vorbis"') || canPlay(element, 'video/webm; codecs="vp8"');
  const vp9 = canPlay(element, 'video/webm; codecs="vp09.00.10.08"');
  const aac = canPlay(element, 'audio/mp4; codecs="mp4a.40.2"') || mp4;
  const ac3 = canPlay(element, 'audio/mp4; codecs="ac-3"') || canPlay(element, 'video/mp4; codecs="avc1.42E01E, ac-3"');
  const mp3 = canPlay(element, "audio/mpeg") || canPlay(element, "video/mp4");
  const opus = canPlay(element, 'audio/webm; codecs="opus"') || canPlay(element, "audio/ogg");
  const vorbis = canPlay(element, 'audio/webm; codecs="vorbis"');
  const flac = canPlay(element, "audio/flac") || canPlay(element, "audio/ogg; codecs=flac");
  const nativeHls = canPlay(element, "application/vnd.apple.mpegurl") || canPlay(element, "application/x-mpegURL");
  const hls = nativeHls || supportsMse();

  const tokens: string[] = [];
  if (mp4) tokens.push("mp4");
  if (webm) tokens.push("webm");
  tokens.push(hls ? "hls" : "nohls");
  if (h264) tokens.push("h264");
  if (h264High10) tokens.push("h26410");
  if (hevc) tokens.push("hevc");
  if (hevc10) tokens.push("hevc10");
  if (av1) tokens.push("av1");
  if (vp8) tokens.push("vp8");
  if (vp9) tokens.push("vp9");
  if (aac) tokens.push("aac");
  if (ac3) tokens.push("ac3");
  if (mp3) tokens.push("mp3");
  if (opus) tokens.push("opus");
  if (vorbis) tokens.push("vorbis");
  if (flac) tokens.push("flac");
  return tokens.join(",");
}

export function hasHlsCapability(caps: string): boolean {
  return caps.split(",").map((token) => token.trim()).includes("hls");
}
