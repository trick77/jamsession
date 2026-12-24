import { useEffect } from "react";

// Colours the page: every colour derives from --hue on the root. null hands back the stylesheet's default,
// undefined leaves the page as it is (nothing known yet).
export function useHue(hue: number | null | undefined) {
  useEffect(() => {
    if (hue === undefined) return;
    const root = document.documentElement;
    if (hue === null) root.style.removeProperty("--hue");
    else root.style.setProperty("--hue", String(hue));
  }, [hue]);
}
