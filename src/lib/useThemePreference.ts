import { useCallback, useEffect, useState } from "react";
import {
  applyThemePreference,
  getThemePreference,
  type ThemePreference,
} from "@/lib/theme";

/** 订阅配色偏好（auto / light / dark），并提供手动切换函数。 */
export function useThemePreference(): {
  pref: ThemePreference;
  setPref: (pref: ThemePreference) => void;
} {
  const [pref, setPrefState] = useState<ThemePreference>(getThemePreference);

  useEffect(() => {
    const sync = () => setPrefState(getThemePreference());
    const onCustom = () => sync();
    const onStorage = () => sync();
    window.addEventListener("video-site:theme-pref-change", onCustom);
    window.addEventListener("storage", onStorage);
    sync();
    return () => {
      window.removeEventListener("video-site:theme-pref-change", onCustom);
      window.removeEventListener("storage", onStorage);
    };
  }, []);

  const setPref = useCallback((next: ThemePreference) => {
    applyThemePreference(next);
    setPrefState(next);
  }, []);

  return { pref, setPref };
}
