import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { unsafeHTML } from "lit/directives/unsafe-html.js";
import * as api from "../api.ts";
import type { Article, Progress, UnitRef } from "../api.ts";
import type { Crumb } from "../components/nav.ts";
import { loadConfig, novelSettings, saveNovelSettings, setConfig, type NovelSettings } from "../config.ts";
import { renderMarkdown } from "../markdown.ts";
import { showImage } from "../remote-image.ts";
import "../components/nav.ts";
import type { LorekReadProgress } from "../components/read-progress.ts";
import "../components/read-progress.ts";
import { href, replaceRoute } from "../router.ts";
import { theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";

// Shared article styles, used by the reader and the editor preview.
export const novelStyles = css`
  .novel {
    margin: 0 auto;
    padding: 10px 20px 40px;
    overflow-wrap: anywhere;
  }
  .novel h1,
  .novel h2,
  .novel h3 {
    text-align: center;
    margin: 1.2em 0;
    line-height: 1.4;
  }
  .novel h1 {
    font-size: 1.5em;
  }
  .novel h2 {
    font-size: 1.4em;
  }
  .novel h3 {
    font-size: 1.2em;
  }
  .novel p {
    margin: 0 0 0.9em;
    text-indent: 2em;
  }
  .novel hr {
    border: 0;
    text-align: center;
    margin: 1.5em 0;
  }
  .novel hr::after {
    content: "✦ ✦ ✦";
    color: var(--c-faint);
  }
  .novel img {
    display: block;
    max-width: 100%;
    height: auto;
    margin: 1em auto;
  }
  .novel p:has(> img:only-child) {
    text-indent: 0;
  }
  .novel blockquote {
    margin: 1em 0;
    padding: 0 1em;
    border-left: 3px solid var(--c-border-strong);
    color: var(--c-text-soft);
  }
  .novel pre {
    overflow-x: auto;
    background: var(--c-raised);
    padding: 8px 12px;
    border-radius: 6px;
  }
  .novel ul,
  .novel ol {
    padding-left: 2em;
  }
`;

@customElement("lorek-novel-reader")
export class LorekNovelReader extends LitElement {
  // remote is the online source ID when reading from one; the book then
  // comes from the article, since unit IDs are unique within a series.
  @property() accessor remote = "";
  @property() accessor sid = "";
  @property() accessor bid = "";
  @property() accessor uid = "";

  @state() accessor article: Article | null = null;
  @state() accessor series: ReaderSeries | null = null;
  // the book of the unit being read
  @state() accessor book = "";
  @state() accessor error = "";
  @state() accessor settings: NovelSettings | null = null;
  @state() accessor panel = false;
  @state() accessor barHidden = false;

  static override styles = [
    theme,
    novelStyles,
    css`
      :host {
        display: block;
        min-height: 100dvh;
        background: var(--c-bg);
        color: var(--c-text);
      }
      .reader-top {
        position: sticky;
        top: 0;
        z-index: 10;
        display: flex;
        align-items: center;
        gap: 10px;
        height: 48px;
        padding: 0 14px;
        padding-top: env(safe-area-inset-top);
        box-sizing: content-box;
        border-bottom: 1px solid var(--c-border);
        background: var(--c-surface);
        transition: transform 0.2s;
      }
      .reader-top.hide {
        transform: translateY(calc(-100% - 1px));
      }
      .reader-top .t {
        flex: 1;
        min-width: 0;
        font-size: 13px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .chap-nav {
        display: grid;
        grid-template-columns: 1fr auto 1fr;
        gap: 10px;
        align-items: center;
        margin: 0 auto;
        padding: 14px 20px;
        font-size: 14px;
      }
      .chap-nav .prev {
        justify-self: start;
      }
      .chap-nav .next {
        justify-self: end;
        text-align: right;
      }
      .chap-nav small {
        display: block;
        color: var(--c-muted);
        font-size: 11px;
        max-width: 40vw;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .chap-nav .disabled {
        color: var(--c-faint);
      }
      .chap-nav a,
      .chap-nav span {
        padding: 6px 0;
      }
      .spinner {
        min-height: 60dvh;
      }
      /* a unit that loads at once does not flash it */
      .spinner span {
        animation: appear 0s 0.15s both;
      }
      @keyframes appear {
        from {
          visibility: hidden;
        }
      }
      .backdrop {
        position: fixed;
        inset: 0;
        z-index: 19;
      }
      .reader-settings {
        position: fixed;
        right: 14px;
        top: calc(56px + env(safe-area-inset-top));
        width: 280px;
        padding: 14px;
        display: grid;
        gap: 12px;
        z-index: 20;
        box-shadow: 0 10px 30px var(--c-shadow);
      }
      .reader-settings .r {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 8px;
      }
      .reader-settings .v {
        display: inline-block;
        min-width: 44px;
        text-align: center;
      }
      .sheet-handle {
        width: 36px;
        height: 4px;
        border-radius: 2px;
        background: var(--c-border-strong);
        margin: 0 auto 4px;
      }
      @media (max-width: 640px) {
        .reader-top {
          height: 44px;
          padding: 0 6px;
          gap: 4px;
          position: fixed;
          left: 0;
          right: 0;
        }
        .spacer {
          height: calc(45px + env(safe-area-inset-top));
        }
        .novel {
          padding: 6px 18px 30px;
        }
        .chap-nav {
          padding: 12px 16px;
        }
        .reader-settings {
          top: auto;
          left: 0;
          right: 0;
          bottom: 0;
          width: auto;
          border-radius: 14px 14px 0 0;
          padding: 10px 18px calc(24px + env(safe-area-inset-bottom));
          box-shadow: 0 -10px 30px var(--c-shadow);
        }
        .backdrop {
          background: var(--c-backdrop);
        }
      }
    `,
  ];

  private loading: AbortController | null = null;
  private saveTimer = 0;
  private lastSent = 0;
  private finishedSent = false;
  private lastY = 0;
  private restored = false;
  // position is how far the unit has been read, from 0 to 1, as measured
  // when the page scrolls. Progress is saved from it, not measured again:
  // when the reader is leaving it is no longer on the page, which then has
  // the height of the next one (that saved 100%, then 0%, over the place
  // really reached).
  private position = 0;
  // hash is the address of the unit being read. On the browser's back
  // button the address changes, then the browser scrolls to where the page
  // before was, all while the reader is still here: scrolls after the
  // address is no longer its own are not reading (they saved 0).
  private hash = "";

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("scroll", this.onScroll, { passive: true });
    window.addEventListener("keydown", this.onKey);
    document.addEventListener("visibilitychange", this.onHide);
    window.addEventListener("pagehide", this.onHide);
    loadConfig().then(
      (c) => (this.settings = novelSettings(c)),
      () => (this.settings = { fontSize: 18, lineHeight: 1.8, maxWidth: 42 }),
    );
  }

  override disconnectedCallback(): void {
    this.flush();
    this.loading?.abort();
    this.stopImages();
    window.removeEventListener("scroll", this.onScroll);
    window.removeEventListener("keydown", this.onKey);
    document.removeEventListener("visibilitychange", this.onHide);
    window.removeEventListener("pagehide", this.onHide);
    clearTimeout(this.saveTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("remote") || changed.has("sid") || changed.has("bid") || changed.has("uid")) {
      if (this.article) this.flush();
      this.load();
    }
  }

  private async load() {
    const { remote, sid, bid, uid } = this;
    // A slow source must not keep the connections other requests need.
    this.loading?.abort();
    const { signal } = (this.loading = new AbortController());
    const same = this.series?.id === sid && this.series.remote === remote;
    if (!same) this.series = null;
    this.article = null;
    this.error = "";
    this.restored = false;
    this.finishedSent = false;
    this.position = 0;
    this.hash = location.hash;
    try {
      const [a, s] = await Promise.all([
        remote ? api.remoteArticle(remote, sid, uid, signal) : api.getArticle(sid, bid, uid, signal).then((a) => ({ ...a, book: bid })),
        // shown at once, for moving on while the unit loads
        same ? Promise.resolve(this.series!) : loadSeries(remote, sid, signal).then((s) => (signal.aborted ? s : (this.series = s))),
      ]);
      if (signal.aborted) return;
      this.article = a;
      this.book = a.book;
      this.series = s;
      document.title = `${a.title} - ${s.name}`;
    } catch (e) {
      if (signal.aborted) return;
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  // the images of an online source being fetched, by what stops them
  private images = new Map<HTMLImageElement, () => void>();

  private stopImages() {
    for (const stop of this.images.values()) stop();
    this.images.clear();
  }

  // fetchImages fetches the images renderMarkdown deferred.
  private fetchImages() {
    for (const [img, stop] of this.images) {
      if (img.isConnected) continue;
      stop();
      this.images.delete(img);
    }
    for (const img of this.renderRoot.querySelectorAll<HTMLImageElement>("img[data-src]")) {
      if (this.images.has(img)) continue;
      img.addEventListener("error", () => (img.alt ||= "圖片載入失敗"), { once: true });
      this.images.set(img, showImage(img, img.dataset["src"]!, { lazy: true }));
    }
  }

  override updated(): void {
    this.fetchImages();
    if (this.article && this.settings && !this.restored) {
      this.restored = true;
      const p = this.series?.progress;
      const ratio = p && p.book === this.book && p.unit === this.uid ? p.position : 0;
      requestAnimationFrame(() => {
        const max = document.documentElement.scrollHeight - innerHeight;
        window.scrollTo(0, ratio > 0 ? ratio * max : 0);
        this.lastY = scrollY;
        this.lastSent = Date.now();
        this.position = ratio;
        // Record that this unit is being read, where it was left. Not from
        // the page: it may not be laid out yet (images still loading), and
        // a page too short to scroll would count as read to the end.
        this.putProgress({ book: this.book, unit: this.uid, page: 0, position: ratio, finished: false });
      });
    }
  }

  // measure is how far the page is scrolled, from 0 to 1, or null when it
  // has nothing to scroll: not laid out yet, or too short. Counting such a
  // page as read to the end marked units finished as soon as they opened; a
  // short unit is finished by moving on to the next.
  private measure(): number | null {
    const max = document.documentElement.scrollHeight - innerHeight;
    return max <= 0 ? null : Math.min(1, Math.max(0, scrollY / max));
  }

  private progressUpdate(finished: boolean): api.ProgressUpdate {
    return { book: this.book, unit: this.uid, page: 0, position: this.position, finished };
  }

  private save(force: boolean) {
    if (!this.article) return;
    const atEnd = this.position >= 0.995;
    const finished = atEnd && !this.finishedSent;
    if (finished) this.finishedSent = true;
    const now = Date.now();
    if (!force && !finished && now - this.lastSent < 3000) {
      clearTimeout(this.saveTimer);
      this.saveTimer = window.setTimeout(() => this.save(true), 3000 - (now - this.lastSent));
      return;
    }
    clearTimeout(this.saveTimer);
    this.lastSent = now;
    this.putProgress(this.progressUpdate(finished));
  }

  // flush sends the latest position while the page is going away.
  private flush() {
    if (!this.article || !this.restored) return;
    clearTimeout(this.saveTimer);
    if (this.remote) api.sendRemoteProgress(this.remote, this.sid, this.progressUpdate(false));
    else api.sendProgress(this.sid, this.progressUpdate(false));
  }

  private onHide = (e: Event) => {
    if (e.type === "pagehide" || document.visibilityState === "hidden") this.flush();
  };

  private onScroll = () => {
    if (!this.restored || location.hash !== this.hash) return;
    const y = scrollY;
    if (y > this.lastY + 8 && y > 60) this.barHidden = true;
    else if (y < this.lastY - 8) this.barHidden = false;
    this.lastY = y;
    const r = this.measure();
    if (r != null) this.position = r;
    const bar = this.renderRoot.querySelector<LorekReadProgress>("lorek-read-progress");
    if (bar) bar.value = this.position;
    this.save(false);
  };

  private onKey = (e: KeyboardEvent) => {
    if (e.altKey || e.ctrlKey || e.metaKey || (e.target as HTMLElement | null)?.closest?.("input,textarea,select")) return;
    const a = this.article;
    if (!a) return;
    if (e.key === "ArrowLeft" && a.prev) replaceRoute(this.unitHref(a.prev));
    else if (e.key === "ArrowRight" && a.next) this.goNext();
  };

  private goNext() {
    const next = this.article?.next;
    if (!next) return;
    // Moving on counts as having read this unit.
    this.putProgress({ ...this.progressUpdate(true), position: 1 });
    this.restored = false;
    replaceRoute(this.unitHref(next));
  }

  private putProgress(p: api.ProgressUpdate) {
    (this.remote ? api.putRemoteProgress(this.remote, this.sid, p) : api.putProgress(this.sid, p)).catch(() => {});
  }

  private unitHref(r: UnitRef): string {
    if (this.remote) return href("remote", this.remote, "novel", this.sid, r.unit);
    // in a series of novel and comic books, the unit may be a comic chapter
    return href("read", r.type === "comic" ? "comic" : "novel", this.sid, r.book, r.unit);
  }

  // backHref is the table of contents: the series page.
  private backHref(): string {
    return this.remote ? href("remote", this.remote, "series", this.sid) : href("series", this.sid);
  }

  // rootCrumbs lead to the series: the bookshelf, or the explore page.
  private rootCrumbs(): Crumb[] {
    if (!this.remote) return [{ label: "書架", href: "#/" }];
    return [
      { label: "探索", href: href("explore") },
      { label: this.series?.sourceName || this.remote, href: href("explore", this.remote) },
    ];
  }

  private refLabel(r: UnitRef, book: string): string {
    return r.book !== book ? `${r.bookTitle} ${r.title}` : r.title;
  }

  private chapNav(a: { prev: UnitRef | null; next: UnitRef | null }, book = this.book) {
    return html`<nav class="chap-nav" style=${`max-width:${this.settings!.maxWidth}em`}>
      ${a.prev
        ? html`<a class="prev" href=${this.unitHref(a.prev)} @click=${(e: Event) => {
            e.preventDefault();
            replaceRoute(this.unitHref(a.prev!));
          }}>← 上一篇<small>${this.refLabel(a.prev, book)}</small></a>`
        : html`<span class="prev disabled">← 上一篇</span>`}
      <a href=${this.backHref()} class="muted">目錄</a>
      ${a.next
        ? html`<a class="next" href=${this.unitHref(a.next)} @click=${(e: Event) => {
            e.preventDefault();
            if (this.article) this.goNext();
            else replaceRoute(this.unitHref(a.next!));
          }}>下一篇 →<small>${this.refLabel(a.next, book)}</small></a>`
        : html`<span class="next disabled">已是最後一篇</span>`}
    </nav>`;
  }

  private change(patch: Partial<NovelSettings>) {
    const ratio = this.position;
    this.settings = { ...this.settings!, ...patch };
    saveNovelSettings(this.settings);
    this.updateComplete.then(() => window.scrollTo(0, ratio * (document.documentElement.scrollHeight - innerHeight)));
  }

  private async saveDefault() {
    try {
      const c = await loadConfig();
      const saved = await api.putConfig({ ...c, novel: this.settings! });
      setConfig(saved);
      toast("已存為預設");
    } catch (e) {
      showError(e);
    }
  }

  private renderPanel() {
    const s = this.settings!;
    const step = (label: string, value: string, dec: () => void, inc: () => void, a = "−", b = "＋") =>
      html`<div class="r"><span>${label}</span><span class="row">
        <button class="btn sm icon" @click=${dec}>${a}</button><span class="v">${value}</span><button class="btn sm icon" @click=${inc}>${b}</button>
      </span></div>`;
    const round = (n: number) => Math.round(n * 10) / 10;
    return html`<div class="backdrop" @click=${() => (this.panel = false)}></div>
      <div class="card reader-settings">
        <div class="sheet-handle m-only"></div>
        ${step("字級", String(s.fontSize), () => this.change({ fontSize: Math.max(12, s.fontSize - 1) }), () => this.change({ fontSize: Math.min(40, s.fontSize + 1) }), "A−", "A＋")}
        ${step("行高", s.lineHeight.toFixed(1), () => this.change({ lineHeight: Math.max(1, round(s.lineHeight - 0.1)) }), () => this.change({ lineHeight: Math.min(3, round(s.lineHeight + 0.1)) }))}
        ${step("寬度", `${s.maxWidth}em`, () => this.change({ maxWidth: Math.max(20, s.maxWidth - 2) }), () => this.change({ maxWidth: Math.min(80, s.maxWidth + 2) }))}
        <button class="btn sm" @click=${this.saveDefault}>存為預設</button>
      </div>`;
  }

  override render() {
    const a = this.article;
    const s = this.settings;
    const ser = this.series;
    const back = this.backHref();
    const root = this.rootCrumbs();
    if (this.error || !a || !s || !ser) {
      // The way back, and to the units before and after, stays. The bar is
      // left as it was, so that it does not flash; a tap shows it.
      const { self, prev, next } = api.around(ser?.units ?? [], this.uid, this.remote ? undefined : this.bid);
      const crumbs = [...root, { label: ser?.name ?? "系列", href: back }, ...(self ? [{ label: self.title }] : [])];
      return html`<div class="reader-top ${this.barHidden && !this.error ? "hide" : ""}">
          <lorek-nav .crumbs=${crumbs} .fallback=${back}></lorek-nav>
          <div class="t m-only">${self?.title ?? ""}</div>
        </div>
        <div class="spacer m-only"></div>
        ${s && self ? this.chapNav({ prev, next }, self.book) : ""}
        ${this.error ? html`<div class="empty">${this.error}</div>` : html`<div class="spinner" @click=${() => (this.barHidden = !this.barHidden)}><span>載入中…</span></div>`}`;
    }
    const book = ser.books.find((b) => b.id === this.book);
    const bookTitle = book && book.id !== "-" ? book.title : "";
    const startsWithHeading = /^\s*#{1,3}\s/.test(a.markdown);
    // An online unit of the bookshelf has its images at its source.
    const base = this.remote ? api.remoteAssetBase(this.remote, this.sid, this.book, this.uid) : a.base || api.assetBase(this.sid, this.bid);
    const body = renderMarkdown(a.markdown, base, !!(this.remote || a.base));
    return html`<div>
      <div class="reader-top ${this.barHidden && !this.panel ? "hide" : ""}">
        <lorek-nav
          .crumbs=${[...root, { label: ser.name, href: back }, ...(bookTitle ? [{ label: bookTitle }] : []), { label: a.title }]}
          .fallback=${back}
        ></lorek-nav>
        <div class="t m-only">${bookTitle ? html`<span class="muted">${bookTitle} ／</span>` : ""} ${a.title}</div>
        <div class="grow d-only"></div>
        ${this.remote || a.base
          ? ""
          : html`<a class="btn ghost sm" href=${href("edit", "novel", this.sid, this.bid, this.uid)}>✎<span class="d-only">&nbsp;編輯</span></a>`}
        <button class="btn ghost sm" @click=${() => (this.panel = !this.panel)}>Aa</button>
      </div>
      <div class="spacer m-only"></div>
      ${this.panel ? this.renderPanel() : ""}
      ${this.chapNav(a)}
      <article
        class="novel"
        style=${`max-width:${s.maxWidth}em;font-size:${s.fontSize}px;line-height:${s.lineHeight}`}
        @click=${(e: MouseEvent) => {
          if ((e.target as HTMLElement).closest("a")) return;
          const mid = e.clientY > innerHeight / 3 && e.clientY < (innerHeight * 2) / 3;
          if (mid && !getSelection()?.toString()) this.barHidden = !this.barHidden;
        }}
      >
        ${startsWithHeading ? "" : html`<h2>${a.title}</h2>`} ${unsafeHTML(body)}
      </article>
      ${this.chapNav(a)}
      <lorek-read-progress .value=${this.position} ?off=${!this.barHidden || this.panel}></lorek-read-progress>
    </div>`;
  }
}

// ReaderSeries is what the reader needs of a series, local or online.
interface ReaderSeries {
  id: string;
  remote: string;
  name: string;
  progress: Progress | null;
  books: { id: string; title: string }[];
  units: UnitRef[];
  sourceName?: string;
}

async function loadSeries(remote: string, sid: string, signal: AbortSignal): Promise<ReaderSeries> {
  if (remote) {
    const r = await api.remoteSeries(remote, sid, false, signal);
    return { id: r.id, remote, name: r.name, progress: r.progress, books: r.books, units: api.unitRefs(r), sourceName: r.source.name };
  }
  const s = await api.getSeries(sid, signal);
  return { id: s.id, remote: "", name: s.name, progress: s.progress, books: s.books, units: api.unitRefs(s) };
}
