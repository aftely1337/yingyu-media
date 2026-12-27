import { useLayoutEffect, useRef, type ImgHTMLAttributes } from "react";

export function whenMediaIdle(run: () => void) {
  let idle: number | undefined;
  const start = () => {
    if (document.hidden || Array.from(document.querySelectorAll("video")).some((video) => !video.paused)) return;
    run();
  };
  const timer = window.setTimeout(() => {
    if (window.requestIdleCallback) idle = window.requestIdleCallback(start);
    else start();
  }, 300);
  return () => {
    window.clearTimeout(timer);
    if (idle !== undefined) window.cancelIdleCallback(idle);
  };
}

function load(image: HTMLImageElement, priority: "high" | "low") {
  image.fetchPriority = image.dataset.retry || image.closest(".v2-viewer__thumbs") ? "low" : priority;
  if (image.hasAttribute("src")) return;
  const small = image.dataset.thumbnail && image.clientWidth * window.devicePixelRatio <= 256;
  image.dataset.requestStart = String(performance.now());
  image.src = image.dataset.url! + (small ? "?size=small" : "");
}

let observer: IntersectionObserver | undefined;
let cancelPrefetch: (() => void) | undefined;

function onVisibility(entries: IntersectionObserverEntry[]) {
  for (const entry of entries) {
    const image = entry.target as HTMLImageElement;
    if (!image.isConnected) continue;
    if (entry.isIntersecting) load(image, "high");
    else if (!image.complete) image.removeAttribute("src");
  }
  const grid = entries.find((entry) => entry.isIntersecting)?.target.closest(".v2-vhome-grid");
  if (!grid) return;
  cancelPrefetch?.();
  cancelPrefetch = whenMediaIdle(() => {
    if (!grid.isConnected || grid.querySelector("[data-previewing=true]")) return;
    const images = grid.querySelectorAll<HTMLImageElement>("img[data-url]");
    for (const image of images) if (image.hasAttribute("src") && !image.complete) return;
    let remaining = 2;
    for (const image of images) {
      if (image.hasAttribute("src")) continue;
      const top = image.getBoundingClientRect().top;
      if (top > window.innerHeight + 320) break;
      if (top < window.innerHeight) continue;
      load(image, "low");
      if (--remaining === 0) break;
    }
  });
}

type Props = ImgHTMLAttributes<HTMLImageElement> & { src: string; thumbnail?: boolean };

// Native lazy loading can start several screens of expensive server decodes.
export function ViewportImage({ src, thumbnail, ...props }: Props) {
  const ref = useRef<HTMLImageElement>(null);
  useLayoutEffect(() => {
    const image = ref.current!;
    if (typeof IntersectionObserver === "undefined") load(image, "high");
    else {
      observer ??= new IntersectionObserver(onVisibility);
      observer.observe(image);
    }
    return () => {
      observer?.unobserve(image);
      image.removeAttribute("src");
    };
  }, [src, thumbnail]);
  return <img {...props} ref={ref} data-url={src} data-thumbnail={thumbnail || undefined} loading="eager" />;
}
