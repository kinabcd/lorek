import { css, html, LitElement, nothing, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { keyed } from "lit/directives/keyed.js";
import { repeat } from "lit/directives/repeat.js";
import * as api from "../api.ts";
import type { Chapter, Config, Direction, RemoteSeries, Series, UnitRef, ViewMode } from "../api.ts";
import { menuDialog } from "../components/dialog.ts";
import { loadConfig } from "../config.ts";
import type { Crumb } from "../components/nav.ts";
import "../components/nav.ts";
import type { LorekReadProgress } from "../components/read-progress.ts";
import "../components/read-progress.ts";
import { fetchImage, type ImageProgress, progressText, remoteImage } from "../remote-image.ts";
import { href, replaceRoute, replaceURL } from "../router.ts";
import { theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";

const defaults: Config["comic"] = {
  defaultViewMode: "single",
  defaultDirection: "ltr",
  singlePreload: 2,
  webtoonKeepBefore: 3,
  webtoonKeepAfter: 5,
  webtoonMaxWidth: 800,
};

interface Pointer {
  x: number;
  y: number;
}

// holdPage is how long, in ms, the page before stays in single mode while the
// next one is not ready to paint: one fetched ahead takes a few frames, which
// would show as a flash.
const holdPage = 50;

// The comic reader with single-page and webtoon modes.
@customElement("lorek-comic-reader")
export class LorekComicReader extends LitElement {
  // remote is the online source ID when reading from one.
  @property() accessor remote = "";
  @property() accessor sid = "";
  @property() accessor bid = "";
  @property() accessor uid = "";
  // startPage is the ?page= value: 1-based, or "last".
  @property() accessor startPage = "";

  @state() accessor chapter: Chapter | null = null;
  @state() accessor series: Series | RemoteSeries | null = null;
  @state() accessor cfg: Config["comic"] = defaults;
  @state() accessor error = "";
  @state() accessor page = 0;
  @state() accessor mode: ViewMode = "single";
  @state() accessor readDir: Direction = "ltr";
  @state() accessor bars = false;
  @state() accessor slider = 0;
  // webtoon: pages that keep an <img>, and sizes learned from loaded images
  @state() accessor range: [number, number] = [0, -1];
  @state() accessor sizes: Map<number, [number, number]> = new Map();
  // the page addresses loaded, or that failed to: until then a page shows
  // that it is loading, not the page shown before in its place
  @state() accessor loaded: Map<string, boolean> = new Map();
  // how far the pages of an online source still loading are, by address
  @state() accessor fetched: Map<string, ImageProgress> = new Map();
  // single mode: the address of the page before, while it stays (holdPage)
  @state() accessor held = "";

  static override styles = [
    theme,
    css`
      :host {
        display: block;
        background: var(--c-bg);
        color: var(--c-text);
        min-height: 100dvh;
      }
      .stage {
        position: fixed;
        inset: 0;
        overflow: hidden;
        touch-action: none;
        user-select: none;
        -webkit-user-select: none;
        cursor: pointer;
      }
      .stage img {
        position: absolute;
        inset: 0;
        width: 100%;
        height: 100%;
        object-fit: contain;
        transform-origin: center;
        pointer-events: none;
        -webkit-user-drag: none;
      }
      /* above the new page, which may have another shape, until it goes */
      .stage img.held {
        z-index: 1;
      }
      .overlay-top,
      .overlay-bottom {
        position: fixed;
        left: 0;
        right: 0;
        background: color-mix(in srgb, var(--c-surface) 92%, transparent);
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 10px 14px;
        z-index: 10;
        transition: transform 0.2s;
      }
      .overlay-top {
        top: 0;
        padding-top: calc(10px + env(safe-area-inset-top));
      }
      .overlay-top.hide {
        transform: translateY(-100%);
      }
      .overlay-bottom {
        bottom: 0;
        flex-direction: column;
        align-items: stretch;
        padding-bottom: calc(10px + env(safe-area-inset-bottom));
      }
      .overlay-bottom.hide {
        transform: translateY(100%);
      }
      .overlay-top .t {
        flex: 1;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .overlay-top .t small {
        display: block;
        color: var(--c-muted);
        font-size: 11px;
        overflow: hidden;
        text-overflow: ellipsis;
      }
      .slider {
        display: flex;
        align-items: center;
        gap: 10px;
      }
      .slider input {
        flex: 1;
        min-width: 0;
      }
      .ob-row {
        display: flex;
        gap: 8px;
        justify-content: space-between;
        align-items: center;
        margin-top: 6px;
      }
      .ob-row .count {
        color: var(--c-muted);
        font-size: 12px;
      }
      .webtoon {
        width: min(100%, var(--wt-max, 800px));
        margin: 0 auto;
        overflow-anchor: auto;
      }
      .wt {
        display: block;
        position: relative;
        background: var(--c-raised);
      }
      .wt img {
        display: block;
        width: 100%;
        height: 100%;
        margin: 0;
      }
      .wt-end {
        padding: 40px 16px 80px;
        text-align: center;
        display: grid;
        gap: 12px;
        justify-items: center;
        color: var(--c-muted);
      }
      /* not fetched yet: browsers draw a frame around an image without address */
      img:not([src]) {
        visibility: hidden;
      }
      .loading {
        position: absolute;
        inset: 0;
        display: grid;
        place-items: center;
        color: var(--c-muted);
        font-size: 13px;
        pointer-events: none;
        /* a page loaded at once does not flash it */
        animation: appear 0s 0.15s both;
      }
      .loading > *,
      .loading.busy::after {
        grid-area: 1 / 1;
      }
      .loading.busy::after {
        content: "";
        width: 56px;
        height: 56px;
        border: 3px solid color-mix(in srgb, currentColor 25%, transparent);
        border-top-color: currentColor;
        border-radius: 50%;
        animation: spin 0.8s linear infinite;
      }
      @keyframes spin {
        to {
          transform: rotate(360deg);
        }
      }
      @keyframes appear {
        from {
          visibility: hidden;
        }
      }
      .msg.waiting {
        cursor: pointer;
      }
      /* a chapter that loads at once does not flash it */
      .msg.waiting > * {
        animation: appear 0s 0.15s both;
      }
      .msg {
        position: fixed;
        inset: 0;
        display: grid;
        place-items: center;
        color: var(--c-muted);
        text-align: center;
        padding: 20px;
      }
      @media (max-width: 640px) {
        .overlay-top {
          padding: 8px 10px;
          padding-top: calc(8px + env(safe-area-inset-top));
          gap: 8px;
        }
        .webtoon {
          width: 100%;
        }
      }
    `,
  ];

  // zoom state for single mode, applied to the image directly
  private scale = 1;
  private tx = 0;
  private ty = 0;
  private pointers = new Map<number, Pointer>();
  private gesture: {
    start: Pointer;
    time: number;
    moved: boolean;
    pinch?: { dist: number; scale: number; q: Pointer };
    pan?: { x: number; y: number; tx: number; ty: number };
  } | null = null;
  private lastTap = 0;
  private lastTapPos: Pointer = { x: 0, y: 0 };
  private tapTimer = 0;
  private holdTimer = 0;
  private wheelAt = 0;
  private preloads: HTMLImageElement[] = [];
  private preloading: AbortController | null = null; // of an online source
  private loading: AbortController | null = null; // of the chapter
  private barsAsked = false; // the bars were opened while the chapter loads

  private observer: IntersectionObserver | null = null;
  private endObserver: IntersectionObserver | null = null;
  private visible = new Set<number>();
  private restorePending = false;

  private saveTimer = 0;
  private lastSent = 0;
  private finishedSent = false;
  private position = 0;

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("keydown", this.onKey);
    window.addEventListener("scroll", this.onScroll, { passive: true });
    document.addEventListener("visibilitychange", this.onHide);
    window.addEventListener("pagehide", this.onHide);
  }

  override disconnectedCallback(): void {
    this.flush();
    this.loading?.abort();
    this.preloading?.abort();
    window.removeEventListener("keydown", this.onKey);
    window.removeEventListener("scroll", this.onScroll);
    document.removeEventListener("visibilitychange", this.onHide);
    window.removeEventListener("pagehide", this.onHide);
    this.observer?.disconnect();
    this.endObserver?.disconnect();
    clearTimeout(this.saveTimer);
    clearTimeout(this.tapTimer);
    clearTimeout(this.holdTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("remote") || changed.has("sid") || changed.has("bid") || changed.has("uid")) {
      if (this.chapter) this.flush();
      this.load();
    }
  }

  private async load() {
    const { remote, sid, bid, uid } = this;
    // A slow source must not keep the connections other requests need.
    this.loading?.abort();
    const { signal } = (this.loading = new AbortController());
    if (this.series && (this.series.id !== sid || ("source" in this.series ? this.series.source.id : "") !== remote)) this.series = null;
    this.chapter = null;
    this.barsAsked = false;
    this.error = "";
    this.finishedSent = false;
    this.sizes = new Map();
    this.visible.clear();
    try {
      const [c, s, cfg] = await Promise.all([
        remote ? api.remoteChapter(remote, sid, uid, signal) : api.getChapter(sid, bid, uid, signal),
        // shown at once, for moving on while the chapter loads
        (remote ? api.remoteSeries(remote, sid, false, signal) : api.getSeries(sid, signal)).then((s) => (signal.aborted ? s : (this.series = s))),
        loadConfig().then((x) => x.comic, () => defaults),
      ]);
      if (signal.aborted) return;
      this.cfg = cfg;
      this.series = s;
      this.mode = (s.viewMode || cfg.defaultViewMode) as ViewMode;
      this.readDir = (s.direction || cfg.defaultDirection) as Direction;
      const n = c.pages.length;
      let page = 0;
      this.position = 0;
      const p = s.progress;
      if (this.startPage === "last") page = n - 1;
      else if (this.startPage) page = parseInt(this.startPage, 10) - 1 || 0;
      else if (p && p.book === bid && p.unit === uid) page = p.page;
      if (p && p.book === bid && p.unit === uid && p.page === page) this.position = p.position;
      this.page = Math.max(0, Math.min(n - 1, page));
      this.slider = this.page;
      this.range = [this.page - cfg.webtoonKeepBefore, this.page + cfg.webtoonKeepAfter];
      this.chapter = c;
      this.loaded = new Map();
      this.fetched = new Map();
      this.held = "";
      this.restorePending = true;
      this.bars = this.barsAsked;
      document.title = `${c.title} - ${s.name}`;
      this.resetZoom();
      this.syncURL();
      this.save(true);
    } catch (e) {
      if (signal.aborted) return;
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  override updated(changed: PropertyValues<this>): void {
    if (!this.chapter) return;
    if (this.mode === "single") {
      if (changed.has("page") || changed.has("chapter") || changed.has("mode")) this.preload();
    }
    if (this.mode === "webtoon" && (changed.has("chapter") || changed.has("mode"))) this.setupWebtoon();
  }

  // ---- progress ----

  private save(force: boolean) {
    const c = this.chapter;
    if (!c) return;
    const atEnd = this.mode === "single" ? this.page >= c.pages.length - 1 : false;
    this.sendSave(force, atEnd);
  }

  private sendSave(force: boolean, finished: boolean) {
    const fin = finished && !this.finishedSent;
    if (fin) this.finishedSent = true;
    const now = Date.now();
    if (!force && !fin && now - this.lastSent < 3000) {
      clearTimeout(this.saveTimer);
      this.saveTimer = window.setTimeout(() => this.sendSave(true, false), 3000 - (now - this.lastSent));
      return;
    }
    clearTimeout(this.saveTimer);
    this.lastSent = now;
    const p = { book: this.bid, unit: this.uid, page: this.page, position: this.position, finished: fin };
    (this.remote ? api.putRemoteProgress(this.remote, this.sid, p) : api.putProgress(this.sid, p)).catch(() => {});
  }

  private flush() {
    if (!this.chapter) return;
    clearTimeout(this.saveTimer);
    const p = { book: this.bid, unit: this.uid, page: this.page, position: this.position };
    if (this.remote) api.sendRemoteProgress(this.remote, this.sid, p);
    else api.sendProgress(this.sid, p);
  }

  private onHide = (e: Event) => {
    if (e.type === "pagehide" || document.visibilityState === "hidden") this.flush();
  };

  private syncURL() {
    const h = `${this.chapterHref(this.bid, this.uid)}?page=${this.page + 1}`;
    if (location.hash !== h) replaceURL(h);
  }

  // ---- navigation ----

  private goto(r: UnitRef | null, last: boolean) {
    if (!r) {
      toast(last ? "已是第一章" : "已是最後一章");
      return;
    }
    this.flush();
    if (!this.remote && r.type === "novel") {
      // the next book of the series is a novel
      replaceRoute(href("read", "novel", this.sid, r.book, r.unit));
      return;
    }
    this.chapter = null;
    replaceRoute(this.chapterHref(r.book, r.unit) + (last ? "?page=last" : "?page=1"));
  }

  private setPage(i: number) {
    const c = this.chapter;
    if (!c) return;
    if (i < 0) return this.goto(c.prev, true);
    if (i >= c.pages.length) {
      // Leaving the last page counts as having read the chapter.
      if (!this.finishedSent) this.sendSave(true, true);
      return this.goto(c.next, false);
    }
    if (i === this.page) return;
    this.hold(this.url(this.page), this.url(i));
    this.page = i;
    this.slider = i;
    this.position = 0;
    // The new page starts without zoom; the one held stays as it is.
    this.scale = 1;
    this.tx = this.ty = 0;
    this.syncURL();
    this.save(false);
  }

  // hold keeps the page at url old, if it shows, while next gets ready. When
  // an earlier page is still held, that is the one showing.
  private hold(old: string, next: string) {
    if (!this.held) {
      if (this.mode !== "single" || !this.loaded.get(old)) return;
      this.held = old;
      clearTimeout(this.holdTimer);
      this.holdTimer = window.setTimeout(() => (this.held = ""), holdPage);
    }
    if (this.held === next) this.held = "";
  }

  // ready lets the page held go once the image that comes after it can be
  // painted at once.
  private async ready(img: HTMLImageElement) {
    if (!this.held) return;
    await img.decode().catch(() => {});
    if (img === this.img) this.held = "";
  }

  private next = () => this.setPage(this.page + 1);
  private prev = () => this.setPage(this.page - 1);

  private onKey = (e: KeyboardEvent) => {
    if (!this.chapter || e.altKey || e.ctrlKey || e.metaKey) return;
    if ((e.target as HTMLElement | null)?.closest?.("input,textarea,select")) return;
    if (this.mode === "webtoon") {
      // Scrolling is the browser's; left and right go to the chapter before
      // and after, as the buttons in the bar are laid out.
      const c = this.chapter;
      if (e.key === "ArrowLeft" && c.prev) this.goto(c.prev, false);
      else if (e.key === "ArrowRight" && c.next) this.goto(c.next, false);
      else return;
      e.preventDefault();
      return;
    }
    const rtl = this.readDir === "rtl";
    switch (e.key) {
      case "ArrowLeft":
        rtl ? this.next() : this.prev();
        break;
      case "ArrowRight":
        rtl ? this.prev() : this.next();
        break;
      case " ":
      case "PageDown":
      case "ArrowDown":
        this.next();
        break;
      case "PageUp":
      case "ArrowUp":
        this.prev();
        break;
      case "Home":
        this.setPage(0);
        break;
      case "End":
        this.setPage(this.chapter.pages.length - 1);
        break;
      default:
        return;
    }
    e.preventDefault();
  };

  private preload() {
    const c = this.chapter!;
    this.preloads = [];
    this.preloading?.abort();
    const { signal } = (this.preloading = new AbortController());
    for (let k = 1; k <= this.cfg.singlePreload; k++) {
      const i = this.page + k;
      if (i >= c.pages.length) break;
      if (this.fromSource) {
        const url = this.url(i);
        fetchImage(url, signal).then(() => signal.aborted || this.keepReady(url), () => {});
      } else this.keepReady(this.url(i));
    }
  }

  // keepReady loads the image at url and keeps it in memory.
  private keepReady(url: string) {
    const img = new Image();
    img.decoding = "async";
    img.src = url;
    this.preloads.push(img);
  }

  private url(i: number): string {
    if (this.remote) return api.remotePageURL(this.remote, this.sid, this.uid, i);
    return api.pageURL(this.sid, this.bid, this.uid, i, this.chapter?.etag);
  }

  private chapterHref(book: string, unit: string): string {
    return this.remote ? href("remote", this.remote, "read", this.sid, unit) : href("read", "comic", this.sid, book, unit);
  }

  private crumbs(s: Series | RemoteSeries | null, chapter: string): Crumb[] {
    const root: Crumb[] = this.remote
      ? [{ label: "探索", href: href("explore") }, { label: s && "source" in s ? s.source.name : this.remote, href: href("explore", this.remote) }]
      : [{ label: "書架", href: "#/" }];
    return [...root, { label: s?.name ?? "系列", href: this.seriesHref() }, ...(chapter ? [{ label: chapter }] : [])];
  }

  private seriesHref(): string {
    return this.remote ? href("remote", this.remote, "series", this.sid) : href("series", this.sid);
  }

  // online tells a bookshelf unit not downloaded, read from its source: it
  // cannot be edited.
  private get online(): boolean {
    return !this.remote && this.uid.startsWith("~");
  }

  // fromSource tells that the pages come from an online source.
  private get fromSource(): boolean {
    return !!this.remote || this.online;
  }

  private editHref(): string {
    return href("edit", "comic", this.sid, this.bid, this.uid);
  }

  // ---- single mode: zoom and gestures ----

  private get img(): HTMLImageElement | null {
    return this.renderRoot.querySelector(".stage img:not(.held)");
  }

  private resetZoom() {
    this.scale = 1;
    this.tx = 0;
    this.ty = 0;
    this.applyZoom();
  }

  private applyZoom() {
    const img = this.img;
    if (!img) return;
    if (this.scale > 1) {
      const w = innerWidth;
      const h = innerHeight;
      const mx = ((this.scale - 1) * w) / 2;
      const my = ((this.scale - 1) * h) / 2;
      this.tx = Math.max(-mx, Math.min(mx, this.tx));
      this.ty = Math.max(-my, Math.min(my, this.ty));
    } else {
      this.tx = this.ty = 0;
    }
    img.style.transform = this.scale === 1 ? "" : `translate(${this.tx}px, ${this.ty}px) scale(${this.scale})`;
  }

  // zoomAt sets the scale keeping the content point under p fixed.
  private zoomAt(p: Pointer, scale: number) {
    const c = { x: innerWidth / 2, y: innerHeight / 2 };
    const q = { x: (p.x - c.x - this.tx) / this.scale, y: (p.y - c.y - this.ty) / this.scale };
    this.scale = scale;
    this.tx = p.x - c.x - scale * q.x;
    this.ty = p.y - c.y - scale * q.y;
    this.applyZoom();
  }

  private onDown(e: PointerEvent) {
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    this.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (this.pointers.size === 1) {
      this.gesture = { start: { x: e.clientX, y: e.clientY }, time: Date.now(), moved: false };
      if (this.scale > 1) this.gesture.pan = { x: e.clientX, y: e.clientY, tx: this.tx, ty: this.ty };
    } else if (this.pointers.size === 2 && this.gesture) {
      const [a, b] = [...this.pointers.values()] as [Pointer, Pointer];
      const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
      const c = { x: innerWidth / 2, y: innerHeight / 2 };
      this.gesture.moved = true;
      this.gesture.pan = undefined;
      this.gesture.pinch = {
        dist: Math.hypot(a.x - b.x, a.y - b.y) || 1,
        scale: this.scale,
        q: { x: (mid.x - c.x - this.tx) / this.scale, y: (mid.y - c.y - this.ty) / this.scale },
      };
    }
  }

  private onMove(e: PointerEvent) {
    if (!this.pointers.has(e.pointerId) || !this.gesture) return;
    this.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const g = this.gesture;
    if (Math.hypot(e.clientX - g.start.x, e.clientY - g.start.y) > 10) g.moved = true;
    if (g.pinch && this.pointers.size >= 2) {
      const [a, b] = [...this.pointers.values()] as [Pointer, Pointer];
      const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
      const c = { x: innerWidth / 2, y: innerHeight / 2 };
      const s = Math.max(1, Math.min(5, (g.pinch.scale * Math.hypot(a.x - b.x, a.y - b.y)) / g.pinch.dist));
      this.scale = s;
      this.tx = mid.x - c.x - s * g.pinch.q.x;
      this.ty = mid.y - c.y - s * g.pinch.q.y;
      this.applyZoom();
    } else if (g.pan) {
      this.tx = g.pan.tx + e.clientX - g.pan.x;
      this.ty = g.pan.ty + e.clientY - g.pan.y;
      this.applyZoom();
    }
  }

  private onUp(e: PointerEvent) {
    if (!this.pointers.has(e.pointerId)) return;
    this.pointers.delete(e.pointerId);
    const g = this.gesture;
    if (!g || this.pointers.size > 0) {
      // A pinch ended with one finger still down: continue as a pan.
      if (g && this.pointers.size === 1 && this.scale > 1) {
        const [p] = [...this.pointers.values()] as [Pointer];
        g.pinch = undefined;
        g.pan = { x: p.x, y: p.y, tx: this.tx, ty: this.ty };
      }
      return;
    }
    this.gesture = null;
    if (e.type === "pointercancel") return;
    if (g.pinch) {
      if (this.scale < 1.05) this.resetZoom();
      return;
    }
    const dx = e.clientX - g.start.x;
    const dy = e.clientY - g.start.y;
    if (this.scale === 1 && Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(dy) * 1.5 && Date.now() - g.time < 800) {
      // swipe: towards the reading direction is "next"
      const forward = this.readDir === "rtl" ? dx > 0 : dx < 0;
      forward ? this.next() : this.prev();
      return;
    }
    if (g.moved) return;
    const p = { x: e.clientX, y: e.clientY };
    if (e.pointerType === "mouse") {
      this.tap(p);
      return;
    }
    const now = Date.now();
    if (now - this.lastTap < 300 && Math.hypot(p.x - this.lastTapPos.x, p.y - this.lastTapPos.y) < 40) {
      clearTimeout(this.tapTimer);
      this.lastTap = 0;
      if (this.scale > 1) this.resetZoom();
      else this.zoomAt(p, 2);
      return;
    }
    this.lastTap = now;
    this.lastTapPos = p;
    clearTimeout(this.tapTimer);
    this.tapTimer = window.setTimeout(() => this.tap(p), 260);
  }

  private tap(p: Pointer) {
    if (this.scale > 1) return;
    const third = innerWidth / 3;
    if (p.x > third && p.x < third * 2) {
      this.bars = !this.bars;
      return;
    }
    const left = p.x <= third;
    if (this.readDir === "rtl" ? left : !left) this.next();
    else this.prev();
  }

  private onDblClick(e: MouseEvent) {
    if (this.scale > 1) this.resetZoom();
    else this.zoomAt({ x: e.clientX, y: e.clientY }, 2);
  }

  private onWheel(e: WheelEvent) {
    if (e.ctrlKey || this.scale > 1) return;
    e.preventDefault();
    const now = Date.now();
    if (now - this.wheelAt < 250 || Math.abs(e.deltaY) < 4) return;
    this.wheelAt = now;
    e.deltaY > 0 ? this.next() : this.prev();
  }

  // ---- webtoon mode ----

  private setupWebtoon() {
    this.observer?.disconnect();
    this.endObserver?.disconnect();
    this.visible.clear();
    this.observer = new IntersectionObserver((entries) => {
      for (const en of entries) {
        const i = Number((en.target as HTMLElement).dataset["i"]);
        if (en.isIntersecting) this.visible.add(i);
        else this.visible.delete(i);
      }
      this.updateRange();
      this.trackPage();
    });
    for (const el of this.renderRoot.querySelectorAll(".wt")) this.observer.observe(el);
    const end = this.renderRoot.querySelector(".wt-end");
    this.endObserver = new IntersectionObserver((entries) => {
      if (entries.some((en) => en.isIntersecting) && !this.restorePending) {
        this.page = this.chapter!.pages.length - 1;
        this.sendSave(true, true);
      }
    });
    if (end) this.endObserver.observe(end);
    if (this.restorePending) {
      requestAnimationFrame(() => {
        const el = this.renderRoot.querySelector<HTMLElement>(`.wt[data-i="${this.page}"]`);
        const top = el ? el.getBoundingClientRect().top + scrollY + this.position * el.offsetHeight : 0;
        window.scrollTo(0, top);
        requestAnimationFrame(() => (this.restorePending = false));
      });
    }
  }

  private updateRange() {
    if (!this.visible.size) return;
    const first = Math.min(...this.visible);
    const last = Math.max(...this.visible);
    const r: [number, number] = [first - this.cfg.webtoonKeepBefore, last + this.cfg.webtoonKeepAfter];
    if (r[0] !== this.range[0] || r[1] !== this.range[1]) this.range = r;
  }

  private onScroll = () => {
    if (this.mode !== "webtoon" || !this.chapter || this.restorePending) return;
    const bar = this.renderRoot.querySelector<LorekReadProgress>("lorek-read-progress");
    if (bar) bar.value = this.scrollRatio();
    this.trackPage();
  };

  // trackPage finds the page crossing the top of the viewport and records
  // it as the reading position. It runs on scroll and when the visible set
  // changes, since IntersectionObserver reports after the scroll event.
  private trackPage() {
    if (this.mode !== "webtoon" || !this.chapter || this.restorePending) return;
    let cur = -1;
    for (const i of [...this.visible].sort((a, b) => a - b)) {
      const el = this.renderRoot.querySelector<HTMLElement>(`.wt[data-i="${i}"]`);
      if (!el) continue;
      const r = el.getBoundingClientRect();
      if (r.bottom > 0) {
        cur = i;
        this.position = r.top < 0 ? Math.min(1, -r.top / r.height) : 0;
        break;
      }
    }
    if (cur < 0) return;
    if (cur !== this.page) {
      this.page = cur;
      this.slider = cur;
      this.syncURL();
    }
    this.save(false);
  }

  // renderPage is the image at url, made anew for each address so that it
  // never shows the page before it, with a note until it is loaded.
  private renderPage(url: string, onLoad?: (e: Event) => void, held = false) {
    const done = (ok: boolean) => (e: Event) => {
      if (this.loaded.get(url) !== ok) this.loaded = new Map(this.loaded).set(url, ok);
      if (ok) onLoad?.(e);
    };
    const state = this.loaded.get(url);
    // With async the browser may paint a frame without the image when the
    // page held goes; ready has had it decoded already.
    const decoding = this.mode === "single" ? "sync" : "async";
    return html`${state === true ? nothing : html`<div class="loading ${state === false ? "" : "busy"}">${state === false ? "這一頁載入失敗" : html`<span>${progressText(this.fetched.get(url))}</span>`}</div>`}
      ${keyed(
        url,
        this.fromSource
          ? html`<img class=${held ? "held" : ""} alt="" decoding=${decoding} draggable="false" @load=${done(true)} @error=${done(false)} ${remoteImage(url, (p) => (this.fetched = new Map(this.fetched).set(url, p)))} />`
          : html`<img class=${held ? "held" : ""} src=${url} alt="" decoding=${decoding} draggable="false" @load=${done(true)} @error=${done(false)} />`,
      )}`;
  }

  private onImgLoad(i: number, e: Event) {
    const p = this.chapter!.pages[i]!;
    if (p.w && p.h) return;
    const img = e.target as HTMLImageElement;
    if (!this.sizes.has(i)) this.sizes = new Map(this.sizes).set(i, [img.naturalWidth, img.naturalHeight]);
  }

  private jumpWebtoon(i: number) {
    const el = this.renderRoot.querySelector<HTMLElement>(`.wt[data-i="${i}"]`);
    if (el) window.scrollTo(0, el.getBoundingClientRect().top + scrollY);
  }

  // ---- toolbar ----

  private async setMode(mode: ViewMode) {
    if (mode === this.mode) return;
    this.flush();
    this.mode = mode;
    this.restorePending = true;
    this.position = 0;
    this.bars = mode === "webtoon";
    this.resetZoom();
    if (mode === "single") window.scrollTo(0, 0);
    this.persist({ viewMode: mode });
  }

  private setDir(dir: Direction) {
    this.readDir = dir;
    this.persist({ direction: dir });
  }

  // persist saves the toolbar choice for the series: in series.json, or for
  // an online series with its reading progress on the server.
  private async persist(patch: { viewMode?: ViewMode; direction?: Direction }) {
    const s = this.series;
    if (!s) return;
    try {
      if ("source" in s) {
        const next = { ...s, viewMode: patch.viewMode ?? s.viewMode, direction: patch.direction ?? s.direction };
        await api.setRemoteView(this.remote, this.sid, next.viewMode, next.direction);
        this.series = next;
        return;
      }
      this.series = await api.saveMeta(s.id, {
        name: s.name,
        authors: s.authors,
        tags: s.tags,
        status: s.status,
        summary: s.summary,
        viewMode: patch.viewMode ?? s.viewMode,
        direction: patch.direction ?? s.direction,
      });
    } catch (e) {
      showError(e);
    }
  }

  private openMenu() {
    menuDialog("閱讀設定", [
      { label: this.mode === "single" ? "切換為條漫" : "切換為單頁", run: () => this.setMode(this.mode === "single" ? "webtoon" : "single") },
      { label: this.readDir === "ltr" ? "翻頁方向：改為右→左" : "翻頁方向：改為左→右", run: () => this.setDir(this.readDir === "ltr" ? "rtl" : "ltr") },
      ...(this.fromSource ? [] : [{ label: "編輯頁面", run: () => (location.hash = this.editHref()) }]),
    ]);
  }

  private seg<T extends string>(value: T, opts: [T, string][], set: (v: T) => void) {
    return html`<div class="seg d-only">${opts.map(([v, l]) => html`<button class=${value === v ? "on" : ""} @click=${() => set(v)}>${l}</button>`)}</div>`;
  }

  private renderTop() {
    const c = this.chapter!;
    const s = this.series!;
    return html`<div class="overlay-top ${this.bars ? "" : "hide"}">
      <lorek-nav .crumbs=${this.crumbs(s, c.title)} .fallback=${this.seriesHref()}></lorek-nav>
      <div class="t m-only"><b>${c.title}</b><small>${s.name}</small></div>
      <div class="grow d-only"></div>
      ${this.seg<ViewMode>(this.mode, [["single", "單頁"], ["webtoon", "條漫"]], (v) => this.setMode(v))}
      ${this.mode === "single" ? this.seg<Direction>(this.readDir, [["ltr", "左→右"], ["rtl", "右→左"]], (v) => this.setDir(v)) : ""}
      ${this.fromSource ? "" : html`<a class="btn sm d-only" href=${this.editHref()}>編輯頁面</a>`}
      <button class="btn sm m-only" @click=${this.openMenu}>⋯</button>
    </div>`;
  }

  // renderChapters is the row of buttons for the chapters before and after.
  private renderChapters(prev: UnitRef | null, next: UnitRef | null, count: string) {
    const rtl = this.readDir === "rtl" && this.mode === "single";
    return html`<div class="ob-row" style=${rtl ? "flex-direction:row-reverse" : ""}>
      <button class="btn sm" ?disabled=${!prev} @click=${() => this.goto(prev, false)} title="上一章">
        ⏮<span class="d-only">&nbsp;上一章${prev ? " " + prev.title : ""}</span></button>
      <span class="count">${count}</span>
      <button class="btn sm" ?disabled=${!next} @click=${() => this.goto(next, false)} title="下一章">
        <span class="d-only">下一章${next ? " " + next.title : ""}&nbsp;</span>⏭</button>
    </div>`;
  }

  // renderWaiting is shown while the chapter loads, or when it could not be.
  // The bars are there to go back or on to another chapter: while it loads
  // they stay open or closed as they were, so that they do not flash, and a
  // tap anywhere opens them.
  private renderWaiting(body: unknown) {
    const s = this.series;
    const hide = this.bars || this.error ? "" : "hide";
    const toggle = () => (this.bars = this.barsAsked = !this.bars);
    const { self, prev, next } = api.around(s ? api.unitRefs(s) : [], this.uid, this.remote ? undefined : this.bid);
    return html`<div class="msg ${this.error ? "" : "waiting"}" @click=${this.error ? null : toggle}><div>${body}</div></div>
      <div class="overlay-top ${hide}">
        <lorek-nav .crumbs=${this.crumbs(s, self?.title ?? "")} .fallback=${this.seriesHref()}></lorek-nav>
        <div class="t m-only"><b>${self?.title ?? ""}</b><small>${s?.name ?? ""}</small></div>
      </div>
      ${prev || next ? html`<div class="overlay-bottom ${hide}">${this.renderChapters(prev, next, "")}</div>` : ""}`;
  }

  private renderBottom() {
    const c = this.chapter!;
    const n = c.pages.length;
    const rtl = this.readDir === "rtl" && this.mode === "single";
    return html`<div class="overlay-bottom ${this.bars ? "" : "hide"}">
      <div class="slider" style=${rtl ? "direction:rtl" : ""}>
        <span>1</span>
        <input type="range" min="0" max=${n - 1} .value=${String(this.slider)}
          @input=${(e: Event) => (this.slider = Number((e.target as HTMLInputElement).value))}
          @change=${(e: Event) => {
            const i = Number((e.target as HTMLInputElement).value);
            if (this.mode === "single") this.setPage(i);
            else this.jumpWebtoon(i);
          }} />
        <span>${n}</span>
      </div>
      ${this.renderChapters(c.prev, c.next, `${this.slider + 1} / ${n}`)}
    </div>`;
  }

  // scrollRatio is how far the webtoon is scrolled, from 0 to 1.
  private scrollRatio() {
    const max = document.documentElement.scrollHeight - innerHeight;
    return max <= 0 ? 0 : Math.min(1, Math.max(0, scrollY / max));
  }

  private renderProgress() {
    const n = this.chapter!.pages.length;
    if (!n) return nothing;
    const single = this.mode === "single";
    const v = single ? (this.page + 1) / n : this.scrollRatio();
    return html`<lorek-read-progress .value=${v} ?rtl=${single && this.readDir === "rtl"} ?off=${this.bars}></lorek-read-progress>`;
  }

  private renderSingle() {
    const c = this.chapter!;
    return html`<div class="stage"
        @pointerdown=${this.onDown} @pointermove=${this.onMove} @pointerup=${this.onUp} @pointercancel=${this.onUp}
        @dblclick=${this.onDblClick} @wheel=${this.onWheel} @contextmenu=${(e: Event) => e.preventDefault()}>
        ${c.pages.length
          ? repeat(
              [...(this.held ? [this.held] : []), this.url(this.page)],
              (url) => url,
              (url) => this.renderPage(url, (e) => this.ready(e.target as HTMLImageElement), url === this.held),
            )
          : html`<div class="msg">這一章沒有頁面</div>`}
      </div>
      ${this.renderProgress()} ${this.renderTop()} ${this.renderBottom()}`;
  }

  private renderWebtoon() {
    const c = this.chapter!;
    const [a, b] = this.range;
    return html`<div class="webtoon" style=${`--wt-max:${this.cfg.webtoonMaxWidth}px`} @click=${() => (this.bars = !this.bars)}>
        ${c.pages.map((p, i) => {
          const size = p.w && p.h ? [p.w, p.h] : (this.sizes.get(i) ?? [3, 4]);
          return html`<div class="wt" data-i=${i} style=${`aspect-ratio:${size[0]} / ${size[1]}`}>
            ${i >= a && i <= b ? this.renderPage(this.url(i), (e) => this.onImgLoad(i, e)) : nothing}
          </div>`;
        })}
        <div class="wt-end">
          <div>本章結束</div>
          ${c.next
            ? html`<button class="btn primary" @click=${(e: Event) => {
                e.stopPropagation();
                this.goto(c.next, false);
              }}>下一章：${c.next.title}</button>`
            : html`<div>已是最後一章</div>`}
          <a class="btn" href=${this.seriesHref()} @click=${(e: Event) => e.stopPropagation()}>回目錄</a>
        </div>
      </div>
      ${this.renderProgress()} ${this.renderTop()} ${this.renderBottom()}`;
  }

  override render() {
    if (this.error) {
      return this.renderWaiting(html`${this.error}<br /><br /><a class="btn" href=${this.seriesHref()}>回系列</a>`);
    }
    if (!this.chapter || !this.series) return this.renderWaiting("載入中…");
    return this.mode === "single" ? this.renderSingle() : this.renderWebtoon();
  }
}
