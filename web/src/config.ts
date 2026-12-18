import * as api from "./api.ts";
import type { Config } from "./api.ts";

// The server configuration, loaded once and shared by the readers.

let pending: Promise<Config> | null = null;

export function loadConfig(): Promise<Config> {
  pending ??= api.getConfig().catch((e) => {
    pending = null;
    throw e;
  });
  return pending;
}

export function setConfig(c: Config): void {
  pending = Promise.resolve(c);
}

export type NovelSettings = Config["novel"];

const novelKey = "lorek.novel";

// novelSettings returns this device's reader settings, falling back to the
// server defaults (spec §5.5).
export function novelSettings(c: Config): NovelSettings {
  try {
    const local = JSON.parse(localStorage.getItem(novelKey) ?? "null");
    if (local) return { ...c.novel, ...local };
  } catch {
    // ignore broken data
  }
  return { ...c.novel };
}

export function saveNovelSettings(s: NovelSettings): void {
  localStorage.setItem(novelKey, JSON.stringify(s));
}
