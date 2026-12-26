import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { STRINGS, type Lang, type Strings } from "./strings";

const LangContext = createContext<{ lang: Lang; t: Strings; setLang: (l: Lang) => void }>({
  lang: "en",
  t: STRINGS.en,
  setLang: () => {},
});

export function LangProvider({ children }: { children: ReactNode }) {
  const [lang, setLang] = useState<Lang>(
    () => localStorage.getItem("lc-lang") === "id" ? "id" : "en",
  );
  useEffect(() => { document.documentElement.lang = lang; }, [lang]);
  const change = (l: Lang) => {
    localStorage.setItem("lc-lang", l);
    setLang(l);
  };
  return (
    <LangContext.Provider value={{ lang, t: STRINGS[lang], setLang: change }}>
      {children}
    </LangContext.Provider>
  );
}

export function useT() {
  return useContext(LangContext).t;
}

export function useLang() {
  return useContext(LangContext);
}

export type { Lang, Strings };
