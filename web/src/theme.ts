// The colour theme: the system's, or one the person chose (remembered in
// this browser). The CSS reads data-theme on <html>; without it, the
// system's preference applies.

import { el } from "./ui";

export type Theme = "system" | "light" | "dark";

const KEY = "elmsley.theme";
const THEMES: Theme[] = ["system", "light", "dark"];

/** chosenTheme is the theme this browser chose, or null for none. */
export function chosenTheme(): Theme | null {
  try {
    const t = localStorage.getItem(KEY);
    return THEMES.includes(t as Theme) ? (t as Theme) : null;
  } catch {
    return null; // storage blocked: follow the system
  }
}

// The stack's default theme, shown until the person chooses their own.
let stackDefault: Theme = "system";

/** setStackTheme records the stack's default theme and, unless this browser
 *  chose one, shows it. */
export function setStackTheme(t: Theme): void {
  stackDefault = THEMES.includes(t) ? t : "system";
  if (chosenTheme() === null) applyTheme(stackDefault);
}

/** applyTheme shows t; "system" follows the system's preference. */
export function applyTheme(t: Theme): void {
  if (t === "system") document.documentElement.removeAttribute("data-theme");
  else document.documentElement.dataset.theme = t;
}

/** themeControl is the top bar's theme picker. */
export function themeControl(): HTMLSelectElement {
  const s = el(
    "select",
    { class: "input theme-pick", "aria-label": "Colour theme", title: "Colour theme" },
    el("option", { value: "system" }, "Default theme"),
    el("option", { value: "light" }, "Light"),
    el("option", { value: "dark" }, "Dark"),
  );
  s.value = chosenTheme() ?? "system";
  s.addEventListener("change", () => {
    const t = s.value as Theme;
    try {
      if (t === "system") localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, t);
    } catch {
      // not remembered, but still shown
    }
    applyTheme(t === "system" ? stackDefault : t);
  });
  return s;
}
