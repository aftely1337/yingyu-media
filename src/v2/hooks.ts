import { pageTitle } from "@/brand";
import { useEffect, useRef, useState, type DependencyList } from "react";
import { APIResponseError, UnauthorizedError } from "@91/client";

export type AsyncState<T> = {
  data: T | null;
  loading: boolean;
  error: unknown;
};

export function errorMessage(error: unknown): string {
  if (error instanceof UnauthorizedError) return "登录状态已失效，请刷新页面后重新登录。";
  if (error instanceof APIResponseError) {
    if (error.status === 404) return "未找到该资源，或它不在当前可见范围内。";
    if (error.status === 400) return "筛选参数无效，请调整筛选条件后重试。";
    if (error.status === 503) return "资源库暂时不可用，请稍后再试。";
    return `读取失败（HTTP ${error.status}）：${error.message}`;
  }
  if (error instanceof Error && error.message) return `读取失败：${error.message}`;
  return "读取失败，请稍后重试。";
}

export function useAsyncData<T>(
  loader: () => Promise<T>,
  deps: DependencyList,
  enabled = true,
): AsyncState<T> & { reload: () => void } {
  const [state, setState] = useState<AsyncState<T>>({ data: null, loading: enabled, error: null });
  const [revision, setRevision] = useState(0);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;

  useEffect(() => {
    if (!enabled) {
      setState({ data: null, loading: false, error: null });
      return;
    }
    let cancelled = false;
    setState({ data: null, loading: true, error: null });
    loaderRef.current().then(
      (data) => {
        if (!cancelled) setState({ data, loading: false, error: null });
      },
      (error) => {
        if (!cancelled) setState({ data: null, loading: false, error });
      },
    );
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, enabled, revision]);

  return { ...state, reload: () => setRevision((value) => value + 1) };
}

export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
    return window.matchMedia(query).matches;
  });

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const media = window.matchMedia(query);
    const update = () => setMatches(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, [query]);

  return matches;
}

export function usePageTitle(title: string): void {
  useEffect(() => {
    const previous = document.title;
    document.title = pageTitle(title);
    return () => {
      document.title = previous;
    };
  }, [title]);
}
