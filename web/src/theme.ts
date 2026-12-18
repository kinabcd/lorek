// The colours of the whole site, from the "theme" setting. They are the CSS
// variables of index.html, picked by the data-theme attribute of <html>.
// The theme is also kept in localStorage, only so that index.html applies it
// before the first paint; the setting itself lives in config.json.

export type Theme = "auto" | "light" | "dark" | "sepia";

const key = "lorek.theme";
const light = matchMedia("(prefers-color-scheme: light)");

let current: Theme = read();

function read(): Theme {
  try {
    const t = localStorage.getItem(key);
    if (t === "light" || t === "dark" || t === "sepia") return t;
  } catch {
    // storage may be unavailable
  }
  return "auto";
}

function apply() {
  const t = current === "auto" ? (light.matches ? "light" : "dark") : current;
  document.documentElement.dataset.theme = t;
}

light.addEventListener("change", apply);
apply();

export function currentTheme(): Theme {
  return current;
}

// applyTheme shows the site in theme t, and tells the pages showing it.
export function applyTheme(t: Theme): void {
  if (t === current) return;
  current = t;
  try {
    localStorage.setItem(key, t);
  } catch {
    // storage may be unavailable
  }
  apply();
  window.dispatchEvent(new Event("lorek-theme"));
}
