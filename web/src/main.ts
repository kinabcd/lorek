import { css, html, LitElement } from "lit";
import { customElement, state } from "lit/decorators.js";
import { loadConfig } from "./config.ts";
import { currentRoute, savedScroll, saveScroll, trackHistory, type Route } from "./router.ts";
import "./pages/comic-reader.ts";
import "./pages/explore.ts";
import "./pages/history.ts";
import "./pages/remote-series.ts";
import "./pages/novel-editor.ts";
import "./pages/novel-reader.ts";
import "./pages/page-editor.ts";
import "./pages/series.ts";
import "./pages/settings.ts";
import "./pages/shelf.ts";

interface Guarded extends Element {
  dirty?: boolean;
}

// The app shell: picks the page for the current hash route (spec §5.1).
@customElement("lorek-app")
export class LorekApp extends LitElement {
  @state()
  accessor route: Route = currentRoute();

  private hash = location.hash;

  static override styles = css`
    :host {
      display: block;
      min-height: 100dvh;
    }
    .missing {
      padding: 60px 16px;
      text-align: center;
      color: var(--c-muted);
    }
    a {
      color: var(--c-link);
    }
  `;

  private onHashChange = () => {
    if (location.hash === this.hash) return;
    // Pages with unsaved changes expose "dirty".
    const page = this.renderRoot.firstElementChild as Guarded | null;
    if (page?.dirty && !confirm("有未儲存的變更，確定要離開嗎？")) {
      history.replaceState(history.state, "", this.hash);
      return;
    }
    this.stopRestore?.();
    // Still the key of the entry being left: the new page is not rendered yet.
    saveScroll();
    const seen = trackHistory();
    const before = currentRouteKey(this.hash);
    this.hash = location.hash;
    this.route = currentRoute();
    const y = seen ? savedScroll() : undefined;
    if (y !== undefined && !ownsScroll(this.route)) this.restoreScroll(y);
    else if (currentRouteKey(this.hash) !== before) window.scrollTo(0, 0);
  };

  private onPageHide = () => saveScroll();

  override connectedCallback(): void {
    super.connectedCallback();
    // The app puts the scroll position back itself: pages load their content
    // after the browser would, which then finds them too short and stays at
    // the top.
    history.scrollRestoration = "manual";
    // Brings the theme up to date with the settings, which another device
    // may have changed; pages that need the settings show their own errors.
    loadConfig().catch(() => {});
    const seen = trackHistory();
    const y = seen ? savedScroll() : undefined;
    if (y !== undefined && !ownsScroll(this.route)) this.restoreScroll(y);
    window.addEventListener("hashchange", this.onHashChange);
    window.addEventListener("pagehide", this.onPageHide);
  }

  override disconnectedCallback(): void {
    this.stopRestore?.();
    window.removeEventListener("hashchange", this.onHashChange);
    window.removeEventListener("pagehide", this.onPageHide);
    super.disconnectedCallback();
  }

  private stopRestore?: () => void;

  // restoreScroll scrolls back to y once the page is tall enough for it. The
  // page loads its content after rendering, so it tries again each time the
  // app grows, until it gets there, the reader scrolls on their own, or a
  // few seconds pass.
  private restoreScroll(y: number) {
    this.stopRestore?.();
    const cancel = ["wheel", "touchstart", "pointerdown"];
    const ro = new ResizeObserver(() => attempt());
    // Only keys that scroll stop it: the key that went back, such as the
    // "c" of lorek-nav, may still repeat.
    const onKey = (e: KeyboardEvent) => {
      if (scrollKeys.has(e.key)) stop();
    };
    const stop = () => {
      ro.disconnect();
      clearTimeout(timer);
      for (const ev of cancel) window.removeEventListener(ev, stop);
      window.removeEventListener("keydown", onKey);
      if (this.stopRestore === stop) this.stopRestore = undefined;
    };
    const attempt = () => {
      const max = document.documentElement.scrollHeight - innerHeight;
      window.scrollTo(0, Math.min(y, Math.max(0, max)));
      if (max >= y) stop();
    };
    const timer = window.setTimeout(stop, 5000);
    for (const ev of cancel) window.addEventListener(ev, stop, { passive: true });
    window.addEventListener("keydown", onKey, { passive: true });
    this.stopRestore = stop;
    this.updateComplete.then(() => {
      if (this.stopRestore !== stop) return;
      attempt();
      if (this.stopRestore === stop) ro.observe(this);
    });
  }

  override updated(): void {
    // Readers and editors set their own titles.
    const [p] = this.route.parts;
    if (!p) document.title = "Lorek";
  }

  override render() {
    const [p0, p1, p2, p3, p4] = this.route.parts;
    const q = this.route.query;
    switch (p0) {
      case undefined:
        return html`<lorek-shelf .source=${q.get("source") ?? ""}></lorek-shelf>`;
      case "settings":
        return html`<lorek-settings></lorek-settings>`;
      case "history":
        return html`<lorek-history></lorek-history>`;
      case "series":
        if (p1) return html`<lorek-series-page .sid=${p1} .startManage=${q.has("manage")}></lorek-series-page>`;
        break;
      case "read":
        if (p1 === "novel" && p2 && p3 && p4) return html`<lorek-novel-reader .sid=${p2} .bid=${p3} .uid=${p4}></lorek-novel-reader>`;
        if (p1 === "comic" && p2 && p3 && p4)
          return html`<lorek-comic-reader .sid=${p2} .bid=${p3} .uid=${p4} .startPage=${q.get("page") ?? ""}></lorek-comic-reader>`;
        break;
      case "explore":
        return html`<lorek-explore .rid=${p1 ?? ""} .query=${q}></lorek-explore>`;
      case "remote":
        if (p1 && p2 === "series" && p3) return html`<lorek-remote-series .rid=${p1} .sid=${p3}></lorek-remote-series>`;
        if (p1 && p2 === "novel" && p3 && p4) return html`<lorek-novel-reader .remote=${p1} .sid=${p3} .uid=${p4}></lorek-novel-reader>`;
        if (p1 && p2 === "read" && p3 && p4)
          return html`<lorek-comic-reader .remote=${p1} .sid=${p3} .bid=${"-"} .uid=${p4} .startPage=${q.get("page") ?? ""}></lorek-comic-reader>`;
        break;
      case "edit":
        if (p1 === "novel" && p2 && p3 && p4) return html`<lorek-novel-editor .sid=${p2} .bid=${p3} .uid=${p4}></lorek-novel-editor>`;
        if (p1 === "comic" && p2 && p3 && p4) return html`<lorek-page-editor .sid=${p2} .bid=${p3} .uid=${p4}></lorek-page-editor>`;
        break;
    }
    return html`<div class="missing">找不到這個頁面。<br /><br /><a href="#/">回書架</a></div>`;
  }
}

// scrollKeys are the keys that scroll the page.
const scrollKeys = new Set(["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "]);

// ownsScroll tells the readers, which put back the reading position
// themselves.
function ownsScroll(r: Route): boolean {
  const [p0, p1, p2] = r.parts;
  return p0 === "read" || (p0 === "remote" && (p2 === "novel" || p2 === "read") && !!p1);
}

// currentRouteKey is the path of a hash without its query, so that a reader
// changing ?page= does not count as a new page.
function currentRouteKey(hash: string): string {
  return hash.replace(/\?.*$/, "");
}
