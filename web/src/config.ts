import * as api from "./api.ts";
import type { Config } from "./api.ts";
import { applyTheme, type Theme } from "./theme.ts";

// The server configuration, loaded once and shared by the pages. Its theme
// is applied to the whole site whenever it is loaded or changed.

let pending: Promise<Config> | null = null;

export function loadConfig(): Promise<Config> {
  pending ??= api.getConfig().then(
    (c) => {
      applyTheme(c.theme);
      return c;
    },
    (e) => {
      pending = null;
      throw e;
    },
  );
  return pending;
}

export function setConfig(c: Config): void {
  pending = Promise.resolve(c);
  applyTheme(c.theme);
}

// saveTheme shows the site in theme t at once and saves it as the setting;
// the theme goes back when saving fails.
export async function saveTheme(t: Theme): Promise<void> {
  const c = await loadConfig();
  applyTheme(t);
  try {
    setConfig(await api.putConfig({ ...c, theme: t }));
  } catch (e) {
    applyTheme(c.theme);
    throw e;
  }
}

export type NovelSettings = Config["novel"];

const novelKey = "lorek.novel";

// novelSettings returns this device's reader settings, falling back to the
// server defaults (spec §5.5).
export function novelSettings(c: Config): NovelSettings {
  try {
    const local = JSON.parse(localStorage.getItem(novelKey) ?? "null");
    if (local) {
      // The theme was once kept here; it is a setting of the whole site now.
      delete local.theme;
      return { ...c.novel, ...local };
    }
  } catch {
    // ignore broken data
  }
  return { ...c.novel };
}

export function saveNovelSettings(s: NovelSettings): void {
  localStorage.setItem(novelKey, JSON.stringify(s));
}
