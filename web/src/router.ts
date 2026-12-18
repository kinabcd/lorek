// Hash routing (spec §5.1). A route is the part of location.hash after "#/",
// split into decoded path segments plus the query string.

export interface Route {
  // decoded path segments, e.g. ["series", "範例小說"]
  parts: string[];
  query: URLSearchParams;
}

export function currentRoute(): Route {
  const hash = location.hash.replace(/^#\/?/, "");
  const q = hash.indexOf("?");
  const path = q < 0 ? hash : hash.slice(0, q);
  const query = new URLSearchParams(q < 0 ? "" : hash.slice(q + 1));
  const parts = path
    .split("/")
    .filter((p) => p !== "")
    .map((p) => {
      try {
        return decodeURIComponent(p);
      } catch {
        return p;
      }
    });
  return { parts, query };
}

// href builds a hash link from raw path segments, encoding each of them.
// File names may contain "%" escapes (spec §2.3), so every segment must be
// encoded again here.
export function href(...parts: string[]): string {
  return "#/" + parts.map(encodeURIComponent).join("/");
}

export function navigate(...parts: string[]): void {
  location.hash = href(...parts);
}

// In-app history depth, kept in history.state so that it survives reloads and
// tells back from forward: an entry without one is new, one deeper than the
// entry before it. The back button only calls history.back() when there is an
// earlier entry of this app to go to.
//
// Each entry also gets a key of its own, under which its scroll position is
// kept when it is left, to be restored on coming back to it.
let depth = 0;
let key = "";
let initialized = false;
let replacing = false;

interface EntryState {
  lorekDepth?: unknown;
  lorekKey?: unknown;
}

// trackHistory records the entry now current. It reports whether the entry
// was seen before: reached with back or forward, or reloaded.
export function trackHistory(): boolean {
  const st = history.state as EntryState | null;
  if (typeof st?.lorekDepth === "number") {
    depth = st.lorekDepth;
    if (typeof st.lorekKey === "string") {
      key = st.lorekKey;
      return true;
    }
    key = newKey();
    history.replaceState({ ...st, lorekKey: key }, "");
    return true;
  }
  if (initialized && !replacing) depth += 1;
  replacing = false;
  initialized = true;
  key = newKey();
  history.replaceState({ ...(st as object | null), lorekDepth: depth, lorekKey: key }, "");
  return false;
}

function newKey(): string {
  return "k" + Date.now().toString(36) + Math.random().toString(36).slice(2, 8);
}

// Scroll positions by entry key, in sessionStorage so that they survive
// reloads. Only the latest ones are kept.
const scrollStore = "lorek.scroll";
const scrollKeep = 100;

function positions(): Record<string, number> {
  try {
    const p: unknown = JSON.parse(sessionStorage.getItem(scrollStore) ?? "{}");
    return p && typeof p === "object" ? (p as Record<string, number>) : {};
  } catch {
    return {};
  }
}

// saveScroll keeps the scroll position of the current entry.
export function saveScroll(): void {
  if (!key) return;
  const p = positions();
  delete p[key];
  p[key] = Math.round(scrollY);
  const keys = Object.keys(p);
  for (const k of keys.slice(0, Math.max(0, keys.length - scrollKeep))) delete p[k];
  try {
    sessionStorage.setItem(scrollStore, JSON.stringify(p));
  } catch {
    // storage full or unavailable: positions are a convenience
  }
}

// savedScroll is the scroll position kept for the current entry, if any.
export function savedScroll(): number | undefined {
  const y = positions()[key];
  return typeof y === "number" ? y : undefined;
}

// goBack returns to the previous page, or replaces this one with fallback when
// the app was opened here directly.
export function goBack(fallback: string): void {
  if (depth > 0) history.back();
  else replaceRoute(fallback);
}

// replaceRoute moves to hash without adding a history entry, e.g. between
// chapters, so that the back button leaves the reader.
export function replaceRoute(hash: string): void {
  if (location.hash === hash) return;
  replacing = true;
  location.replace(hash);
}

// replaceURL changes the address of the current entry without a hashchange,
// keeping its history depth.
export function replaceURL(hash: string): void {
  history.replaceState(history.state, "", hash);
}
