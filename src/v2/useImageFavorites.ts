import { useCallback, useEffect, useRef, useState } from "react";
import { client } from "@/client";
import { fetchAllImageFavorites } from "./imageViewerModel";
import { notifyUserDataChanged } from "./userData";

export type ImageFavoritesStatus = "idle" | "loading" | "ready" | "error";

export type ImageFavoritesState = {
  favorites: Set<string>;
  status: ImageFavoritesStatus;
  pending: Set<string>;
  error: string | null;
  toggle: (workId: string, itemId: string) => Promise<void>;
  reload: () => void;
};

// Favorites are keyed by the stable image item id and loaded from the
// authenticated API. Mutations are optimistic but isolated per item so a late
// response for an image the user already navigated away from cannot flip the
// state of the image currently on screen.
export function useImageFavorites(enabled: boolean): ImageFavoritesState {
  const [favorites, setFavorites] = useState<Set<string>>(() => new Set());
  const [status, setStatus] = useState<ImageFavoritesStatus>(enabled ? "loading" : "idle");
  const [pending, setPending] = useState<Set<string>>(() => new Set());
  const [error, setError] = useState<string | null>(null);
  const opsRef = useRef<Map<string, number>>(new Map());
  const generationRef = useRef(0);

  const reload = useCallback(() => {
    const generation = ++generationRef.current;
    setStatus("loading");
    setError(null);
    fetchAllImageFavorites((page, pageSize) => client.v2.imageFavorites({ page, pageSize }))
      .then((items) => {
        if (generationRef.current !== generation) return;
        setFavorites(new Set(items.map((item) => item.itemId)));
        setStatus("ready");
      })
      .catch(() => {
        if (generationRef.current !== generation) return;
        setStatus("error");
        setError("收藏状态读取失败，请重试");
      });
  }, []);

  useEffect(() => {
    if (!enabled) {
      generationRef.current += 1;
      setFavorites(new Set());
      setPending(new Set());
      setStatus("idle");
      setError(null);
      return;
    }
    reload();
    return () => {
      generationRef.current += 1;
    };
  }, [enabled, reload]);

  const toggle = useCallback(async (workId: string, itemId: string) => {
    const wasFavorite = favorites.has(itemId);
    const op = (opsRef.current.get(itemId) ?? 0) + 1;
    opsRef.current.set(itemId, op);
    setPending((prev) => new Set(prev).add(itemId));
    setFavorites((prev) => {
      const next = new Set(prev);
      if (wasFavorite) next.delete(itemId);
      else next.add(itemId);
      return next;
    });
    try {
      if (wasFavorite) await client.v2.deleteImageFavorite(workId, itemId);
      else await client.v2.setImageFavorite(workId, itemId);
      notifyUserDataChanged();
      if (opsRef.current.get(itemId) === op) setError(null);
    } catch {
      if (opsRef.current.get(itemId) === op) {
        setFavorites((prev) => {
          const next = new Set(prev);
          if (wasFavorite) next.add(itemId);
          else next.delete(itemId);
          return next;
        });
        setError("收藏操作失败，请稍后重试");
      }
    } finally {
      if (opsRef.current.get(itemId) === op) {
        setPending((prev) => {
          const next = new Set(prev);
          next.delete(itemId);
          return next;
        });
      }
    }
  }, [favorites]);

  return { favorites, status, pending, error, toggle, reload };
}
