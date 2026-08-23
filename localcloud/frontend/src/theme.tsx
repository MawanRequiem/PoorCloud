import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

export type Theme = "dark" | "light" | "system";
type Resolved = "dark" | "light";

const ThemeContext = createContext<{ theme: Theme; resolved: Resolved; setTheme: (t: Theme) => void }>({
  theme: "dark",
  resolved: "dark",
  setTheme: () => {},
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
  const [resolved, setResolved] = useState<Resolved>(() => apply(theme));

  useEffect(() => {
    localStorage.setItem("lc-theme", theme);
    setResolved(apply(theme));

    if (theme !== "system") return;
    // Follow the OS live while on System.
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const onChange = () => setResolved(apply("system"));
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [theme]);

  const setTheme = (t: Theme) => setThemeState(t);

  return (
    <ThemeContext.Provider value={{ theme, resolved, setTheme }}>
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme() {
  return useContext(ThemeContext);
}
