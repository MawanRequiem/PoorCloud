import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";

export type Theme = "dark" | "light" | "system";
type Resolved = "dark" | "light";

const ThemeContext = createContext<{
  theme: Theme;
  resolved: Resolved;
  setTheme: (t: Theme) => void;
  previewTheme: (t: Theme | null) => void;
}>({
  theme: "dark",
  resolved: "dark",
  setTheme: () => {},
  previewTheme: () => {},
});

function systemPrefersLight(): boolean {
  return typeof window !== "undefined" && window.matchMedia?.("(prefers-color-scheme: light)").matches;
}

function apply(theme: Theme): Resolved {
  const resolved: Resolved = theme === "system" ? (systemPrefersLight() ? "light" : "dark") : theme;
  document.documentElement.dataset.theme = resolved;
  return resolved;
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<Theme>(
    () => (localStorage.getItem("lc-theme") as Theme) || "dark",
  );
  const [preview, setPreview] = useState<Theme | null>(null);
  const activeTheme = preview ?? theme;
  const [resolved, setResolved] = useState<Resolved>(() => apply(activeTheme));

  useEffect(() => {
    setResolved(apply(activeTheme));

    if (activeTheme !== "system") return;
    // Follow the OS live while on System.
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const onChange = () => setResolved(apply("system"));
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [activeTheme]);

  const setTheme = useCallback((t: Theme) => {
    localStorage.setItem("lc-theme", t);
    setThemeState(t);
    setPreview(null);
  }, []);

  const previewTheme = useCallback((t: Theme | null) => {
    setPreview(t);
  }, []);

  return (
    <ThemeContext.Provider value={{ theme, resolved, setTheme, previewTheme }}>
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme() {
  return useContext(ThemeContext);
}
