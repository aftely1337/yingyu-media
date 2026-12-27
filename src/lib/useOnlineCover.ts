import { useCallback, useEffect, useRef, useState } from "react";

type Retry = { due: number; start: () => void; running: boolean };
const retries = new Set<Retry>();
let timer: ReturnType<typeof setTimeout> | undefined;
let nextStart = 0;

function pumpRetries() {
  clearTimeout(timer);
  timer = undefined;
  if (document.hidden || navigator.onLine === false) return;
  const pending = [...retries].filter((retry) => !retry.running).sort((a, b) => a.due - b.due);
  if (!pending.length || [...retries].filter((retry) => retry.running).length >= 3) return;
  const retry = pending[0];
  const wait = Math.max(retry.due, nextStart) - Date.now();
  timer = setTimeout(() => {
    if (document.hidden || navigator.onLine === false) return;
    retry.running = true;
    nextStart = Date.now() + 750;
    retry.start();
    pumpRetries();
  }, Math.max(0, wait));
}

function queueRetry(start: () => void, delay: number) {
  const retry = { due: Date.now() + delay, start, running: false };
  if (!retries.size) {
    window.addEventListener("online", pumpRetries);
    document.addEventListener("visibilitychange", pumpRetries);
  }
  retries.add(retry);
  pumpRetries();
  return () => {
    retries.delete(retry);
    pumpRetries();
    if (!retries.size) {
      window.removeEventListener("online", pumpRetries);
      document.removeEventListener("visibilitychange", pumpRetries);
    }
  };
}

export function useOnlineCover(url: string | undefined, inView: boolean) {
  const imageRef = useRef<HTMLImageElement | null>(null);
  const pending = useRef(false);
  const [failure, setFailure] = useState({ url: "", attempts: 0 });
  const attempts = failure.url === url ? failure.attempts : 0;
  const ref = useCallback((image: HTMLImageElement | null) => {
    if (!image || !url) return;
    imageRef.current = image;
    const loaded = () => {
      pending.current = false;
      setFailure({ url, attempts: 0 });
    };
    const failed = () => {
      pending.current = false;
      setFailure((previous) => ({ url, attempts: previous.url === url ? previous.attempts + 1 : 1 }));
    };
    image.addEventListener("load", loaded);
    image.addEventListener("error", failed);
    // Restore src after React 19's ref replay; plain unmount does not abort Chromium's request.
    if (image.getAttribute("src") !== url) image.setAttribute("src", url);
    return () => {
      image.removeEventListener("load", loaded);
      image.removeEventListener("error", failed);
      image.removeAttribute("src");
      imageRef.current = null;
      pending.current = false;
    };
  }, [url]);

  useEffect(() => {
    if (!url || !attempts || !inView) return;
    const image = imageRef.current;
    if (!image) return;
    // Keep probing without online events (switching proxy nodes may not emit one).
    const delay = Math.min(5_000 * 2 ** Math.min(attempts - 1, 4), 60_000) + Math.random() * 1_000;
    const cancel = queueRetry(() => {
      pending.current = true;
      image.removeAttribute("src");
      image.setAttribute("src", url);
    }, delay);
    return () => {
      if (pending.current) {
        image.removeAttribute("src");
        pending.current = false;
      }
      cancel();
    };
  }, [url, attempts, inView]);

  return { ref, failed: attempts > 0 };
}
