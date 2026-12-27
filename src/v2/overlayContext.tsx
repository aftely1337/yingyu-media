import { createContext, useContext, useEffect } from "react";

export type V2OverlayContextValue = {
  playerOrigin?: { key: string; label: string; href: string };
  setPageInert: (inert: boolean) => void;
  openLocalLibraryManage?: (triggerId?: string) => void;
};

export const V2OverlayContext = createContext<V2OverlayContextValue>({
  setPageInert: () => {},
});

export function useV2OverlayContext(): V2OverlayContextValue {
  return useContext(V2OverlayContext);
}

export function useSetPageInert(active: boolean): void {
  const { setPageInert } = useV2OverlayContext();
  useEffect(() => {
    if (!active) return;
    setPageInert(true);
    return () => setPageInert(false);
  }, [active, setPageInert]);
}
