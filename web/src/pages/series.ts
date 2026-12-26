import { css, html, LitElement, nothing, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { keyed } from "lit/directives/keyed.js";
import Sortable from "sortablejs";
import * as api from "../api.ts";
import type { Book, CountItem, EditableMeta, Series, SeriesFollow, Unit, UpdateInfo, UpdateMode } from "../api.ts";
import { chooseDialog, confirmCheckDialog, confirmDialog, isShortcut, menuDialog, promptDialog } from "../components/dialog.ts";
import { openBookForm } from "../components/book-form.ts";
import { openFollow } from "../components/follow-dialog.ts";
import { openRelink } from "../components/relink-dialog.ts";
import { updateModeSeg } from "../components/update-mode.ts";
import { decodeName, encodeName } from "../components/series-form.ts";
import type { LorekTagsInput } from "../components/tags-input.ts";
import { onSeriesEvent } from "../events.ts";
import { backTo, href, navigate, replaceRoute, replaceURL } from "../router.ts";
import { bottomBar, theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import "../components/cover.ts";
import "../components/downloads.ts";
import "../components/nav.ts";
import "../components/tags-input.ts";

type UnitKind = "novel" | "comic";

// readHref links to the reader of a unit; type is that of its book.
export function readHref(s: { id: string; type: string }, book: string, unit: string, page = 0): string {
  const h = href("read", s.type, s.id, book, unit);
  return page > 0 ? `${h}?page=${page + 1}` : h;
}

// kindOf is the kind of the units of a book.
function kindOf(b: Book): UnitKind {
  return b.type === "comic" ? "comic" : "novel";
}

// unitWord counts the units of a book of kind k.
function unitWord(k: UnitKind): string {
  return k === "comic" ? "章" : "篇";
}

// foundText tells what a check found, or is "".
function foundText(r: { new: number; jobs?: unknown[] }): string {
  return r.new ? `找到 ${r.new} 個新章節${r.jobs?.length ? "，開始下載" : ""}` : "";
}

// followKey keys the update state of a followed online series in upds,
// apart from the books.
function followKey(f: { source: string; id: string }): string {
  return `\u0000${f.source}/${f.id}`;
}

// metaOf is the part of s edited on the page.
function metaOf(s: Series): EditableMeta {
  return { name: s.name, authors: s.authors, tags: s.tags, status: s.status, summary: s.summary, viewMode: s.viewMode, direction: s.direction };
}

// autosize makes a text box as tall as its text.
function autosize(el: HTMLTextAreaElement) {
  el.style.height = "auto";
  el.style.height = `${el.scrollHeight + 2}px`;
}

// DragGroup is the rows a drag moves together.
interface DragGroup {
  // the row the pointer holds
  held: HTMLElement;
  // all of them, in the order shown, with the lists they come from
  rows: { el: HTMLElement; from: HTMLElement }[];
  // the rows of every list before the drag
  home: Map<HTMLElement, HTMLElement[]>;
  // whether the group went anywhere
  moved: boolean;
}

@customElement("lorek-series-page")
export class LorekSeriesPage extends LitElement {
  @property()
  accessor sid = "";

  // startManage opens the page in manage mode, as its address asks with
  // ?manage: the mode is kept there, so that coming back from an editor
  // finds it again.
  @property({ type: Boolean })
  accessor startManage = false;

  @state() accessor series: Series | null = null;
  @state() accessor error = "";
  @state() accessor manage = false;
  // the unit being mapped to an online chapter of its book, picked next
  @state() accessor mapping: { book: string; unit: string } | null = null;
  // while the books are put in order: their order so far, each shown by its
  // heading alone, so that a long book can be dragged too
  @state() accessor bookOrder: string[] | null = null;
  // multi-select: the units picked in manage mode, by pickKey; while there
  // are any, the bar has the actions for them
  @state() accessor picked = new Set<string>();
  // a range being picked with the mouse held down: from anchor, picking or
  // unpicking, over the units picked before
  private drag: { anchor: string; on: boolean; before: Set<string> } | null = null;
  // a touch on a unit, picked when lifted without scrolling
  private touch: { key: string; x: number; y: number } | null = null;
  // the unit picked last, from which a shift-click picks a range
  private lastPick = "";
  // automatic update of the linked books, by book ID, and of the followed
  // online series, by followKey
  @state() accessor upds: Record<string, UpdateInfo> = {};
  // book being checked
  @state() accessor checking = "";
  // the online sources, once known: their names, and whether there is any
  @state() accessor remotes: Record<string, string> | null = null;
  @state() accessor busy = false;
  // books whose hidden chapters are listed (manage mode)
  @state() accessor showHidden = new Set<string>();
  // what the bar says about saving the fields of the series
  @state() accessor saveState: "" | "saving" | "saved" = "";
  private saveTimer = 0;
  // Changes to the fields are shown at once and saved one after another;
  // saveSeq is that of the last one, and stored what the server has.
  private saving: Promise<void> = Promise.resolve();
  private saveSeq = 0;
  private stored: EditableMeta | null = null;
  // the tags and authors of the bookshelf, suggested in manage mode
  @state() accessor tagList: CountItem[] | null = null;
  @state() accessor authorList: CountItem[] = [];
  private group: DragGroup | null = null;
  // gen re-creates the book list after a drag, see onDrop.
  @state() accessor gen = 0;

  static override styles = [
    theme,
    bottomBar,
    css`
      .detail {
        display: grid;
        grid-template-columns: 220px 1fr;
        gap: 24px;
      }
      .info {
        min-width: 0;
      }
      .dhead {
        display: flex;
        gap: 8px;
        align-items: flex-start;
      }
      .kv {
        display: grid;
        grid-template-columns: 56px 1fr;
        gap: 8px 12px;
        margin: 14px 0;
        align-items: center;
      }
      .kv dt {
        color: var(--c-muted);
      }
      .kv dd {
        margin: 0;
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        align-items: center;
      }
      .origin {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 10px;
        padding: 8px 16px;
        border-bottom: 1px solid var(--c-divider);
        background: var(--c-raised);
        font-size: 13px;
      }
      /* the name has a line of its own, so a long one does not push the
         controls around */
      .origin .src,
      .frow .src {
        flex-basis: 100%;
        overflow-wrap: anywhere;
      }
      .origin .note,
      .frow .note {
        flex: 1 1 160px;
        font-size: 12px;
        color: var(--c-muted);
      }
      .origin .note.err,
      .frow .note.err {
        color: var(--c-danger);
      }
      .link-src {
        margin-left: auto;
      }
      .kv dd.follows {
        display: grid;
        gap: 14px;
      }
      .follows > .btn {
        justify-self: start;
      }
      .kv dt.top {
        align-self: start;
      }
      .frow {
        display: flex;
        flex-wrap: wrap;
        gap: 6px 10px;
        align-items: center;
      }
      .cover-btns {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        margin-top: 8px;
      }
      /* fields edited in place in manage mode */
      textarea.edit {
        display: block;
        width: 100%;
        min-height: 34px;
        resize: none;
        overflow: hidden;
      }
      textarea.edit.name {
        flex: 1;
        width: 0;
        padding: 4px 10px;
        font-size: 20px;
        line-height: 1.4;
      }
      .kv lorek-tags-input {
        flex: 1;
        min-width: 0;
      }
      .warn {
        color: var(--c-warn);
        font-size: 12px;
        margin-bottom: 14px;
      }
      .kv .chip {
        cursor: pointer;
      }
      .summary {
        color: var(--c-text-soft);
        line-height: 1.7;
        white-space: pre-wrap;
        margin: 0 0 14px;
      }
      .actions {
        display: flex;
        flex-wrap: wrap;
        gap: 8px;
      }
      .actions .btn {
        max-width: 100%;
      }
      .actions .btn span {
        overflow: hidden;
        text-overflow: ellipsis;
      }
      .vol {
        margin-top: 22px;
        overflow: hidden;
      }
      .vol-head {
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 10px 14px;
        border-bottom: 1px solid var(--c-divider);
        flex-wrap: wrap;
      }
      .vol-head h3 {
        margin: 0;
        font-size: 15px;
        flex: 1;
        min-width: 0;
        overflow-wrap: anywhere;
      }
      .units {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
        min-height: 8px;
      }
      .manage .units {
        grid-template-columns: 1fr;
        min-height: 44px;
      }
      /* as tall as a row with its buttons, also while they are not shown */
      .manage .unit {
        min-height: calc(28px + 2 * 10px + 1px);
      }
      .unit {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 10px 14px;
        border-bottom: 1px solid var(--c-divider);
        border-right: 1px solid var(--c-divider);
        color: var(--c-text);
        min-width: 0;
      }
      a.unit:hover {
        background: var(--c-hover);
      }
      .unit.read {
        color: var(--c-faint);
      }
      .unit.cur {
        color: var(--c-accent);
        font-weight: 600;
      }
      .unit .t {
        flex: 1;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .unit .t small {
        font-weight: 400;
        font-size: 12px;
        color: var(--c-muted);
      }
      /* a chapter of the linked source not downloaded: read online */
      .unit.online {
        color: var(--c-muted);
      }
      /* while a unit is mapped, the units it cannot be mapped to; the
         divider stays as it is */
      .unit.off > * {
        opacity: 0.4;
      }
      /* books put in order show their headings alone */
      .books.sorting .vol {
        margin-top: 8px;
      }
      .books.sorting .vol-head {
        border-bottom: 0;
        flex-wrap: nowrap;
      }
      /* multi-select: a row is picked by a click, a range by dragging over
         rows with the mouse held down */
      .unit.pick {
        cursor: pointer;
        user-select: none;
        -webkit-user-select: none;
      }
      .unit.pick.on {
        background: color-mix(in srgb, var(--c-accent) 12%, transparent);
      }
      /* the row takes the clicks, the keyboard reaches the box itself */
      .pick-box {
        flex: none;
        margin: 0 2px 0 0;
        pointer-events: none;
      }
      /* keep the place of the grip and the box while they cannot be used */
      .grip.idle,
      .pick-box.idle {
        visibility: hidden;
      }
      .unit.online.read {
        color: var(--c-faint);
      }
      .unit.online.cur {
        color: var(--c-accent);
      }
      .unit .cloud {
        flex: none;
        font-size: 12px;
      }
      .hrow {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 6px 14px;
        border-bottom: 1px solid var(--c-divider);
        color: var(--c-faint);
      }
      .hrow .t {
        flex: 1;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        text-decoration: line-through;
      }
      .hidden-row {
        padding: 6px 14px;
        border-bottom: 1px solid var(--c-divider);
      }
      .hidden-row button {
        background: none;
        border: 0;
        padding: 4px 0;
        color: var(--c-muted);
        font: inherit;
        font-size: 13px;
        cursor: pointer;
      }
      .grip,
      .bgrip {
        color: var(--c-faint);
        cursor: grab;
        touch-action: none;
        user-select: none;
        padding: 4px 2px;
        font-size: 16px;
      }
      .ops {
        display: flex;
        gap: 2px;
      }
      /* the rows a drag carries */
      .drag-stack {
        background: var(--c-surface);
        border: 1px solid var(--c-border);
        border-radius: 6px;
        overflow: hidden;
      }
      .drag-stack:not(.unit > *) {
        position: fixed;
        top: -10000px;
        left: 0;
      }
      .unit[data-count]::after {
        content: attr(data-count);
        flex: none;
        padding: 1px 8px;
        border-radius: 10px;
        background: var(--c-accent);
        color: var(--c-on-accent);
        font-size: 12px;
      }
      .sortable-ghost {
        opacity: 0.35;
      }
      .sortable-chosen {
        background: var(--c-hover);
      }
      @media (max-width: 700px) {
        .detail {
          grid-template-columns: 104px 1fr;
          grid-template-rows: auto 1fr;
          gap: 10px 14px;
        }
        .cover-box {
          grid-row: 1 / 3;
          --cover-font: 11px;
        }
        /* the fields take the whole width, below the cover */
        .manage .detail {
          grid-template-rows: none;
        }
        .manage .cover-box {
          grid-row: auto;
          grid-column: 1 / -1;
          display: flex;
          align-items: flex-end;
          gap: 12px;
        }
        .manage .cover-box lorek-cover {
          width: 104px;
        }
        .manage .dhead,
        .manage .kv,
        .manage .warn {
          grid-column: 1 / -1;
        }
        .manage .dhead .btn {
          display: none; /* the bar has a button to finish */
        }
        .info {
          display: contents;
        }
        .dhead h1 {
          font-size: 18px;
        }
        .dhead .btn {
          height: 28px;
          padding: 0 8px;
        }
        .kv {
          margin: 0;
          grid-template-columns: auto 1fr;
          gap: 6px 10px;
          font-size: 13px;
          align-self: start;
        }
        .summary {
          grid-column: 1 / -1;
          margin: 4px 0 0;
          font-size: 14px;
          display: -webkit-box;
          -webkit-line-clamp: 3;
          -webkit-box-orient: vertical;
          overflow: hidden;
        }
        .summary.open {
          display: block;
        }
        .actions {
          grid-column: 1 / -1;
        }
        .actions .btn {
          flex: 1;
          height: 40px;
        }
        .units {
          grid-template-columns: 1fr;
        }
        .unit {
          padding: 12px 14px;
          border-right: 0;
        }
        .manage .unit {
          min-height: calc(28px + 2 * 12px + 1px);
        }
      }
    `,
  ];

  private unsubscribe?: () => void;
  private sortables: Sortable[] = [];
  private reloadTimer = 0;

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("beforeunload", this.onBeforeUnload);
    window.addEventListener("keydown", this.onKey);
    this.unsubscribe = onSeriesEvent((ev) => {
      if (ev.id !== this.sid || this.busy) return;
      if (ev.op === "delete") {
        this.series = null; // nothing left to save
        toast("系列已被刪除或改名");
        this.toShelf();
        return;
      }
      clearTimeout(this.reloadTimer);
      this.reloadTimer = window.setTimeout(() => this.load(), 300);
    });
  }

  override disconnectedCallback(): void {
    this.flush();
    window.removeEventListener("beforeunload", this.onBeforeUnload);
    window.removeEventListener("keydown", this.onKey);
    clearTimeout(this.saveTimer);
    this.unsubscribe?.();
    this.destroySortables();
    clearTimeout(this.reloadTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("sid") || (changed.has("manage") && !this.manage)) this.flush();
    if (changed.has("sid")) {
      this.manage = this.startManage;
      this.busy = false;
      this.saveState = "";
      this.series = null;
      this.error = "";
      this.load();
    }
    if ((changed.has("sid") || changed.has("manage")) && !this.manage) {
      this.mapping = null;
      this.bookOrder = null;
    }
    if (changed.has("sid") || (changed.has("manage") && !this.manage)) this.unpick();
    if (changed.has("series") && this.picked.size) {
      // Units no longer there are no longer picked.
      const keys = new Set(this.pickKeys());
      const kept = new Set([...this.picked].filter((k) => keys.has(k)));
      if (kept.size !== this.picked.size) this.picked = kept;
    }
  }

  override updated(changed: PropertyValues<this>): void {
    if (this.manage && !this.tagList) {
      this.tagList = [];
      api.listTags().then((t) => (this.tagList = t), () => {});
      api.listAuthors().then((a) => (this.authorList = a), () => {});
    }
    if (changed.has("manage") || changed.has("series")) this.renderRoot.querySelectorAll<HTMLTextAreaElement>("textarea.edit").forEach(autosize);
    if (changed.has("manage") && this.sid) {
      const h = href("series", this.sid) + (this.manage ? "?manage" : "");
      if (location.hash !== h) replaceURL(h);
    }
    if (changed.has("manage") || changed.has("bookOrder") || changed.has("gen") || changed.has("series")) this.setupSortables();
  }

  private async load() {
    try {
      const s = await api.getSeries(this.sid);
      // A change still being saved brings the series back itself.
      if (this.saveState === "saving" && this.series?.id === s.id) return;
      this.series = s;
      this.loadUpdates();
      if (!this.remotes) api.listRemotes().then((r) => (this.remotes = Object.fromEntries(r.map((x) => [x.id, x.name]))), () => {});
      document.title = `${this.series.name} - Lorek`;
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  // sourceName is the name of online source id, or id until the names are
  // known or when it is gone.
  private sourceName(id: string): string {
    return this.remotes?.[id] || id;
  }

  private loadUpdates() {
    const sid = this.sid;
    if (!this.series?.follows.length && !this.series?.books.some((b) => b.origin)) {
      this.upds = {};
      return;
    }
    api.getUpdates(sid).then(
      (list) => sid === this.sid && (this.upds = Object.fromEntries(list.map((u) => [u.book || followKey(u), u]))),
      () => {},
    );
  }

  // chapterOf is the remote chapter of an online unit.
  private chapterOf(u: Unit): string {
    return u.id.slice(1);
  }

  // sourceOf is the book online unit u of b is a chapter of: b, or the one it
  // was moved from.
  private sourceOf(b: Book, u: Unit): Book {
    const ch = this.chapterOf(u);
    if (b.origin?.chapters?.some((c) => c.id === ch)) return b;
    return this.series?.books.find((x) => x.origin?.units?.[ch] === `${b.id}/${u.id}` && x.origin.chapters?.some((c) => c.id === ch)) ?? b;
  }

  private async downloadOnline(b: Book, u: Unit) {
    const o = this.sourceOf(b, u).origin!;
    try {
      await api.startDownload(o.source, o.id, [this.chapterOf(u)]);
      toast(`已加入下載佇列：${u.title}`);
    } catch (e) {
      showError(e);
    }
  }

  // chaptersOf lists the online chapters unit u of b stands for, each with
  // the book it is a chapter of: b, or one u was moved from.
  private chaptersOf(b: Book, u: Unit): { book: Book; id: string }[] {
    return (this.series?.books ?? []).flatMap((x) =>
      Object.entries(x.origin?.units ?? {})
        .filter(([, ref]) => ref === (x.id === b.id ? u.id : `${b.id}/${u.id}`))
        .map(([id]) => ({ book: x, id })),
    );
  }

  // mappedTo tells the online chapters unit u stands for: their titles, or
  // what became of them when the source no longer lists them in their book.
  private mappedTo(b: Book, u: Unit): string[] {
    const tell = (from: Book, ch: string) => {
      const o = from.origin!;
      const own = o.chapters?.find((c) => c.id === ch);
      if (own) return from.id === b.id ? own.title : `${own.title}（「${from.title}」）`;
      if (!o.chapters?.length) return "線上章節";
      for (const x of this.series?.books ?? []) {
        if (x.origin?.source !== o.source || x.origin.id !== o.id) continue;
        const c = x.origin.chapters?.find((c) => c.id === ch);
        if (c) return `${c.title}（上游已移到「${x.title}」）`;
      }
      return "線上章節已不在目錄中";
    };
    const list = this.chaptersOf(b, u);
    // A chapter of this book is told without the others it is listed in.
    const own = list.filter((c) => c.book.id === b.id);
    return [...new Set((own.length ? own : list).map((c) => tell(c.book, c.id)))];
  }

  // startMapping lets an online unit of b be picked for u to stand for.
  private startMapping(b: Book, u: Unit) {
    if (!b.units.some((x) => x.mode === "online")) {
      toast("這一本沒有未下載的線上章");
      return;
    }
    this.unpick();
    this.mapping = { book: b.id, unit: u.id };
  }

  // ---- multi-select ----

  private pickKey(b: Book, u: Unit): string {
    return `${b.id}\n${u.id}`;
  }

  // pickKeys are the keys of the units in the order shown.
  private pickKeys(): string[] {
    return (this.series?.books ?? []).flatMap((b) => b.units.map((u) => this.pickKey(b, u)));
  }

  // pickedUnits are the units picked, by book, in the order shown.
  private pickedUnits(): { book: Book; units: Unit[] }[] {
    return (this.series?.books ?? [])
      .map((book) => ({ book, units: book.units.filter((u) => this.picked.has(this.pickKey(book, u))) }))
      .filter((g) => g.units.length);
  }

  private unpick = () => {
    this.picked = new Set();
    this.drag = null;
    this.lastPick = "";
  };

  private togglePick(key: string) {
    const next = new Set(this.picked);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    this.picked = next;
    this.lastPick = key;
  }

  // setRange picks, or unpicks, the units from key a to key b over base.
  private setRange(base: Set<string>, a: string, b: string, on: boolean) {
    const keys = this.pickKeys();
    let i = keys.indexOf(a);
    let j = keys.indexOf(b);
    if (i < 0 || j < 0) return;
    if (i > j) [i, j] = [j, i];
    const next = new Set(base);
    for (const k of keys.slice(i, j + 1)) {
      if (on) next.add(k);
      else next.delete(k);
    }
    this.picked = next;
  }

  private onPickDown(e: PointerEvent, key: string) {
    // The grip and the buttons of the row have their own use.
    if (e.button !== 0 || (e.target as HTMLElement).closest(".grip,button,a")) return;
    if (e.pointerType !== "mouse") {
      this.touch = { key, x: e.clientX, y: e.clientY };
      return;
    }
    if (e.shiftKey && this.lastPick) {
      this.setRange(this.picked, this.lastPick, key, true);
      this.lastPick = key;
      return;
    }
    const on = !this.picked.has(key);
    this.drag = { anchor: key, on, before: new Set(this.picked) };
    this.setRange(this.drag.before, key, key, on);
    this.lastPick = key;
    addEventListener("pointerup", () => (this.drag = null), { once: true });
  }

  private onPickEnter(e: PointerEvent, key: string) {
    const d = this.drag;
    if (!d || !(e.buttons & 1)) return;
    this.setRange(d.before, d.anchor, key, d.on);
  }

  private onPickUp(e: PointerEvent, key: string) {
    const t = this.touch;
    this.touch = null;
    if (!t || t.key !== key || Math.hypot(e.clientX - t.x, e.clientY - t.y) > 10) return;
    this.togglePick(key);
  }

  // renderPickable is a row of manage mode that can be picked.
  private renderPickable(b: Book, u: Unit, cls: string, body: unknown) {
    const key = this.pickKey(b, u);
    const on = this.picked.has(key);
    return html`<div class="${cls} pick ${on ? "on" : ""}" data-unit=${u.id}
        @pointerdown=${(e: PointerEvent) => this.onPickDown(e, key)}
        @pointerenter=${(e: PointerEvent) => this.onPickEnter(e, key)}
        @pointerup=${(e: PointerEvent) => this.onPickUp(e, key)}
        @pointercancel=${() => (this.touch = null)}>
      <span class="grip" title="拖曳排序">⠿</span>
      <input class="pick-box" type="checkbox" aria-label=${`選取 ${u.title}`} .checked=${on} @change=${() => this.togglePick(key)} />
      ${body}
    </div>`;
  }

  private async finishPicked(finished: boolean) {
    const groups = this.pickedUnits();
    await this.run(async () => {
      let s: Series | undefined;
      for (const g of groups) {
        s = await api.setUnitsFinished(this.sid, g.book.id, g.units.map((u) => u.id), finished);
      }
      return s;
    });
  }

  // downloadPicked queues the online units picked, one download for each
  // remote series.
  private async downloadPicked() {
    const by = new Map<string, { source: string; id: string; chapters: string[] }>();
    for (const g of this.pickedOnline()) {
      const o = g.book.origin;
      if (!o) continue;
      const k = `${o.source}\n${o.id}`;
      const e = by.get(k) ?? { source: o.source, id: o.id, chapters: [] };
      e.chapters.push(...g.chapters);
      by.set(k, e);
    }
    let n = 0;
    try {
      for (const e of by.values()) {
        await api.startDownload(e.source, e.id, e.chapters);
        n += e.chapters.length;
      }
      toast(`已加入下載佇列：${n} 章`);
      this.picked = new Set();
    } catch (e) {
      showError(e);
    }
  }

  // pickedOnline are the chapters of the online units picked, by the book
  // they are chapters of.
  private pickedOnline(): { book: Book; chapters: string[] }[] {
    const by = new Map<Book, string[]>();
    for (const g of this.pickedUnits()) {
      for (const u of g.units) {
        if (u.mode !== "online") continue;
        const from = this.sourceOf(g.book, u);
        by.set(from, [...(by.get(from) ?? []), this.chapterOf(u)]);
      }
    }
    return [...by].map(([book, chapters]) => ({ book, chapters }));
  }

  private async hidePicked() {
    const groups = this.pickedOnline();
    const n = groups.reduce((n, g) => n + g.chapters.length, 0);
    await this.run(async () => {
      let s: Series | undefined;
      for (const g of groups) s = await api.setHidden(this.sid, g.book.id, g.chapters, true);
      toast(`已隱藏 ${n} 章`);
      return s;
    });
  }

  private async deletePicked() {
    const groups = this.pickedUnits()
      .map((g) => ({ book: g.book, units: g.units.filter((u) => u.mode !== "online") }))
      .filter((g) => g.units.length);
    const n = groups.reduce((n, g) => n + g.units.length, 0);
    const msg = `選取的 ${n} 個單元會被刪除，無法復原。`;
    const opts = { ok: "刪除", danger: true };
    // Units downloaded from the linked source can be hidden there too.
    const linked = groups.some((g) => g.units.some((u) => this.mappedTo(g.book, u).length));
    let hide = false;
    if (linked) {
      const r = await confirmCheckDialog(`刪除 ${n} 個單元？`, msg, { label: "同時隱藏線上章節（不再列出，也不會自動下載）", checked: false }, opts);
      if (!r) return;
      hide = r.checked;
    } else if (!(await confirmDialog(`刪除 ${n} 個單元？`, msg, opts))) {
      return;
    }
    await this.run(async () => {
      let s: Series | undefined;
      for (const g of groups) {
        for (const u of g.units) s = await api.deleteUnit(kindOf(g.book), this.sid, g.book.id, u.id, hide);
      }
      return s;
    });
  }

  // renderManageBar is the bar at the bottom of the screen in manage mode,
  // with the actions of what is being done: putting the books in order,
  // mapping a unit, picking units, or else the actions of the series.
  private renderManageBar(s: Series) {
    let body;
    if (this.bookOrder) {
      body = html`<b>調整本的順序</b>
        <span class="muted hint">拖曳 ⠿ 或按 ↑ ↓</span>
        <div class="grow"></div>
        <button class="btn sm" @click=${() => (this.bookOrder = null)}>取消</button>
        <button class="btn sm primary" @click=${this.saveBookOrder}>完成</button>`;
    } else if (this.mapping) {
      body = html`<b>對應線上章</b>
        <span class="muted hint">在要對應的 ☁ 線上章按「對應」</span>
        <div class="grow"></div>
        <button class="btn sm" @click=${() => (this.mapping = null)}>取消</button>`;
    } else if (this.picked.size) {
      body = this.renderPickBar();
    } else {
      body = html`<b role="status">${this.saveState === "saving" ? "儲存中…" : this.saveState ? "✓ 已儲存" : "管理模式"}</b>${this.renderManageButtons(s)}
        <div class="grow"></div>
        <button class="btn sm" title="更多" aria-label="更多" ?disabled=${this.busy} @click=${() => this.moreMenu(s)}>⋯</button>
        <button class="btn sm primary" @click=${() => (this.manage = false)}>完成管理</button>`;
    }
    return html`<div class="bottom-bar"><div class="inner">${body}</div></div>`;
  }

  private renderPickBar() {
    const groups = this.pickedUnits();
    const all = groups.flatMap((g) => g.units);
    const online = all.filter((u) => u.mode === "online").length;
    const files = all.length - online;
    const movable = this.movable().reduce((n, g) => n + g.units.length, 0);
    const busy = this.busy;
    return html`<span class="count">已選 ${all.length} 章</span>
      <button class="btn sm" ?disabled=${all.length === this.pickKeys().length} @click=${() => (this.picked = new Set(this.pickKeys()))}>全選</button>
      <span class="muted hint">拖過多章可圈選，Shift＋點選選取範圍</span>
      <div class="grow"></div>
      <button class="btn sm" ?disabled=${busy} @click=${() => this.finishPicked(true)}>已讀</button>
      <button class="btn sm" ?disabled=${busy} @click=${() => this.finishPicked(false)}>未讀</button>
      <button class="btn sm" ?disabled=${busy || !online} @click=${this.downloadPicked}>下載${online ? ` ${online}` : ""}</button>
      <button class="btn sm" ?disabled=${busy || !online} @click=${this.hidePicked}>隱藏${online ? ` ${online}` : ""}</button>
      ${this.series!.books.length > 1
        ? html`<button class="btn sm" title=${all.length && !movable ? "小說與漫畫不能一起移動，或沒有其他同類型的本" : "移到其他本"} ?disabled=${busy || !movable} @click=${this.movePicked}>移動${movable ? ` ${movable}` : ""}</button>`
        : ""}
      <button class="btn sm danger" ?disabled=${busy || !files} @click=${this.deletePicked}>刪除${files ? ` ${files}` : ""}</button>
      <button class="btn sm primary" title="取消選取（Esc）" @click=${this.unpick}>取消選取</button>`;
  }

  private async mapChapter(b: Book, u: Unit, chapter: string) {
    await this.run(() => api.mapChapter(this.sid, b.id, u.id, chapter));
    this.mapping = null;
  }

  private async setHidden(b: Book, chapter: string, title: string, hidden: boolean) {
    await this.run(() => api.setHidden(this.sid, b.id, [chapter], hidden));
    toast(hidden ? `已隱藏「${title}」` : `已取消隱藏「${title}」`);
  }

  private toggleShowHidden(b: Book) {
    const s = new Set(this.showHidden);
    if (s.has(b.id)) s.delete(b.id);
    else s.add(b.id);
    this.showHidden = s;
  }

  private async setFollowUpdate(f: SeriesFollow, mode: UpdateMode) {
    try {
      const u = await api.setFollowUpdate(this.sid, f, mode);
      this.upds = { ...this.upds, [followKey(f)]: u };
    } catch (e) {
      showError(e);
    }
  }

  private async checkFollow(f: SeriesFollow) {
    this.checking = followKey(f);
    try {
      const r = await api.checkFollow(this.sid, f);
      this.upds = { ...this.upds, [followKey(f)]: r.info };
      toast(foundText(r) || "沒有新卷或新章節");
    } catch (e) {
      showError(e);
      this.loadUpdates();
    } finally {
      this.checking = "";
    }
  }

  private async unfollow(f: SeriesFollow) {
    const ok = await confirmDialog("停止追蹤", "這部線上作品之後新增的卷不再自動建立。已連結的各卷仍會照各自的設定追更。", { ok: "停止追蹤" });
    if (!ok) return;
    await this.run(() => api.unfollow(this.sid, f));
    const { [followKey(f)]: _, ...rest } = this.upds;
    this.upds = rest;
  }

  private async addFollow() {
    const s = await openFollow(this.series!);
    if (!s) return;
    this.series = s;
    this.gen++;
    this.loadUpdates();
    toast("已新增追蹤");
  }

  // renderFollows lists the followed online series; in manage mode with
  // their controls and a way to follow one more.
  private renderFollows(s: Series) {
    if (!this.manage) return s.follows.map((f) => this.renderFollow(f));
    return html`<dt class="top">追蹤</dt>
      <dd class="follows">
        ${s.follows.map((f) => html`<div class="frow">${this.renderFollow(f)}</div>`)}
        <button class="btn sm" title="貼上連結或搜尋線上作品，追蹤它之後新增的卷或本" @click=${this.addFollow}>＋ 新增追蹤</button>
      </dd>`;
  }

  // renderFollow shows a followed online series: a plain link with its
  // dt outside manage mode, the controls in it.
  private renderFollow(f: SeriesFollow) {
    const u = this.upds[followKey(f)];
    const gone = !!u && !u.sourceName;
    const src = u ? u.sourceName || `${f.source}（已移除）` : this.sourceName(f.source);
    const name = u?.name ? `${src}・${u.name}` : src;
    const link = gone
      ? html`<span class="muted">${name}</span>`
      : html`<a class="link" href=${href("remote", f.source, "series", f.id)}>${u?.error ? "⚠ " : ""}${name}</a>`;
    if (!this.manage) {
      return html`<dt>追蹤</dt><dd>${link}${u && u.update !== "download" ? html` <span class="muted">（${u.update === "off" ? "已關閉" : "追更，不自動下載"}）</span>` : ""}</dd>`;
    }
    const when = (t?: string) => (t ? relTime(t) : "");
    let note = "";
    if (gone) note = "上游來源已從設定中移除，無法自動更新";
    else if (u?.error) note = `上次檢查失敗（${when(u.tried)}）：${u.error}`;
    else if (u?.checked) note = `上次檢查：${when(u.checked)}`;
    return html`<span class="src">${link}</span>
        ${u
          ? html`${updateModeSeg(u.update, (m) => this.setFollowUpdate(f, m))}
              <button class="btn sm" ?disabled=${!!this.checking || gone} @click=${() => this.checkFollow(f)}>${this.checking === followKey(f) ? "檢查中…" : "立即檢查"}</button>`
          : ""}
        <span class="note ${u?.error || gone ? "err" : ""}">${note}</span>
        <button class="btn sm ghost" @click=${() => this.unfollow(f)}>停止追蹤</button>`;
  }

  private async setUpdate(b: Book, mode: UpdateMode) {
    try {
      const u = await api.setUpdateMode(this.sid, b.id, mode);
      this.upds = { ...this.upds, [b.id]: u };
    } catch (e) {
      showError(e);
    }
  }

  private async checkNow(b: Book) {
    this.checking = b.id;
    try {
      const r = await api.checkUpdate(this.sid, b.id);
      this.upds = { ...this.upds, [b.id]: r.info };
      toast(foundText(r) || "沒有新章節");
    } catch (e) {
      showError(e);
      this.loadUpdates();
    } finally {
      this.checking = "";
    }
  }

  private async relink(b: Book) {
    const r = await openRelink(this.series!, b);
    if (!r?.series) return;
    this.series = r.series;
    this.gen++;
    if (r.info) this.upds = { ...this.upds, [b.id]: r.info };
    toast(`已連結，${r.matched} 章對應到這一本的章節`);
  }

  private async unlink(b: Book) {
    const ok = await confirmDialog("解除來源", `「${b.title}」不再從線上來源下載或自動更新，已下載的章節會保留。`, { ok: "解除" });
    if (!ok) return;
    await this.run(() => api.unlinkBook(this.sid, b.id));
    const { [b.id]: _, ...rest } = this.upds;
    this.upds = rest;
  }

  // renderOriginLink is the plain link to the upstream shown outside manage
  // mode; a failed check or a removed source is flagged on it.
  private renderOriginLink(b: Book) {
    const o = b.origin!;
    const u = this.upds[b.id];
    if (u && !u.sourceName) {
      return html`<span class="link-src muted" title=${b.type === "comic" ? "上游來源已從設定中移除，可在管理模式解除後新增其他來源" : "上游來源已從設定中移除"}>🔗 ${o.source}（已移除）</span>`;
    }
    const name = u?.sourceName || this.sourceName(o.source);
    return html`<a class="link link-src" href=${href("remote", o.source, "series", o.id)} title=${u?.error ? `上次檢查失敗：${u.error}` : ""}>
      ${u?.error ? "⚠ " : "🔗 "}${name}
    </a>`;
  }

  private renderOrigin(b: Book) {
    const o = b.origin!;
    const u = this.upds[b.id];
    const gone = !!u && !u.sourceName;
    const src = u ? u.sourceName || `${o.source}（已移除）` : this.sourceName(o.source);
    // the book is often named after the series, which then is enough
    const name = [src, u?.name, u?.bookName !== u?.name && u?.bookName].filter(Boolean).join("・");
    const when = (t?: string) => (t ? relTime(t) : "");
    let note = "";
    if (u?.error) note = `上次檢查失敗（${when(u.tried)}）：${u.error}`;
    else if (u?.checked) note = `上次檢查：${when(u.checked)}`;
    else if (u) note = "尚未檢查";
    if (u?.next && !u.error) note += `，下次約 ${when(u.next)}`;
    else if (u?.next) note += `；下次約 ${when(u.next)}`;
    else if (u && u.update !== "off" && u.hours === 0) note += "（設定中已關閉自動檢查）";
    if (gone) note = b.type === "comic" ? "上游來源已從設定中移除，無法自動更新；可先「解除」，再「新增來源」改用其他來源" : "上游來源已從設定中移除，無法自動更新";
    return html`<div class="origin">
      <span class="src">🔗
        ${gone ? html`<span class="muted">${name}</span>` : html`<a class="link" href=${href("remote", o.source, "series", o.id)}>${name}</a>`}
      </span>
      ${u
        ? html`${updateModeSeg(u.update, (m) => this.setUpdate(b, m))}
            <button class="btn sm" ?disabled=${!!this.checking || gone} @click=${() => this.checkNow(b)}>${this.checking === b.id ? "檢查中…" : "立即檢查"}</button>`
        : ""}
      <span class="note ${u?.error || gone ? "err" : ""}">${note}</span>
      <button class="btn sm ${gone ? "primary" : "ghost"}" @click=${() => this.unlink(b)}>解除</button>
    </div>`;
  }

  // run performs a change and shows the returned series.
  private async run(fn: () => Promise<Series | void>) {
    this.busy = true;
    try {
      const s = await fn();
      if (s) {
        this.series = s;
        this.gen++;
      }
    } catch (e) {
      showError(e);
      await this.load();
      this.gen++;
    } finally {
      this.busy = false;
    }
  }

  // ---- drag and drop ----

  private destroySortables() {
    for (const s of this.sortables) s.destroy();
    this.sortables = [];
  }

  private setupSortables() {
    this.destroySortables();
    if (!this.manage || !this.series) return;
    const root = this.renderRoot;
    const common = { animation: 150, delay: 150, delayOnTouchOnly: true };
    const books = root.querySelector<HTMLElement>(".books.sorting");
    if (books) {
      this.sortables.push(
        Sortable.create(books, {
          ...common,
          handle: ".bgrip",
          draggable: ".vol",
          // The DOM Sortable rearranged is read, then made anew by Lit.
          onEnd: () => {
            this.bookOrder = [...books.querySelectorAll<HTMLElement>(".vol")].map((v) => v.dataset["book"]!);
            this.gen++;
          },
        }),
      );
      return;
    }
    for (const el of root.querySelectorAll<HTMLElement>(".units")) {
      this.sortables.push(
        Sortable.create(el, {
          ...common,
          group: "units",
          handle: ".grip",
          draggable: ".unit",
          // units stay in books of their type
          onMove: (e) =>
            e.to.dataset["kind"] === e.from.dataset["kind"] && !this.group?.rows.some((r) => r.el === e.related),
          onChoose: (e) => (this.group = this.groupOf(e.item)),
          setData: (data, item) => this.dragImage(data, item),
          onStart: (e) => this.startDrag(e.item),
          onChange: (e) => {
            this.group!.moved = true;
            this.gather(e.item);
          },
          onEnd: () => this.onDrop(),
        }),
      );
    }
  }

  // groupOf is what a drag of row held moves: the row, with the others
  // picked when it is one of them.
  private groupOf(held: HTMLElement): DragGroup {
    const home = new Map<HTMLElement, HTMLElement[]>();
    const rows: DragGroup["rows"] = [];
    const list = held.parentElement!;
    const picked = this.picked.has(`${list.dataset["book"]}\n${held.dataset["unit"]}`);
    for (const units of this.renderRoot.querySelectorAll<HTMLElement>(".units")) {
      const all = [...units.querySelectorAll<HTMLElement>(".unit")];
      home.set(units, all);
      if (units.dataset["kind"] !== list.dataset["kind"]) continue;
      for (const el of all) {
        if (el === held || (picked && this.picked.has(`${units.dataset["book"]}\n${el.dataset["unit"]}`))) rows.push({ el, from: units });
      }
    }
    return { held, rows, home, moved: false };
  }

  // dragImage has the pointer carry the rows of the group, or those around
  // the one held when there are many.
  private dragImage(data: DataTransfer, held: HTMLElement) {
    data.setData("Text", held.textContent ?? "");
    const g = this.group;
    if (!g || g.rows.length < 2) return;
    const { stack, above } = this.stackOf(g);
    stack.style.width = `${held.offsetWidth}px`;
    this.renderRoot.append(stack);
    data.setDragImage(stack, 20, above * held.offsetHeight + held.offsetHeight / 2);
    // The browser has its picture of it once the event is over.
    setTimeout(() => stack.remove());
  }

  // stackOf copies rows of g to be carried; above is how many are before the
  // one held.
  private stackOf(g: DragGroup): { stack: HTMLElement; above: number } {
    const max = 6;
    const at = g.rows.findIndex((r) => r.el === g.held);
    const first = Math.max(0, Math.min(at - Math.floor(max / 2), g.rows.length - max));
    const stack = document.createElement("div");
    stack.className = "drag-stack";
    for (const r of g.rows.slice(first, first + max)) {
      const copy = r.el.cloneNode(true) as HTMLElement;
      copy.classList.remove("sortable-chosen", "sortable-ghost");
      copy.removeAttribute("style");
      if (r.el === g.held) copy.dataset["count"] = `共 ${g.rows.length} ${unitWord(g.held.parentElement!.dataset["kind"] as UnitKind)}`;
      stack.append(copy);
    }
    return { stack, above: at - first };
  }

  // startDrag brings the rows of the group together around the one held.
  private startDrag(held: HTMLElement) {
    const g = this.group!;
    if (g.rows.length < 2) return;
    const ghost = Sortable.ghost;
    if (ghost) {
      const { stack, above } = this.stackOf(g);
      ghost.replaceChildren(stack);
      Object.assign(ghost.style, { display: "block", height: "auto", padding: "0", border: "0", marginTop: `${-above * held.offsetHeight}px` });
    }
    for (const r of g.rows) r.el.classList.add("sortable-ghost");
    for (const s of this.sortables) s.captureAnimationState();
    this.gather(held);
    for (const s of this.sortables) s.animateAll();
  }

  // gather puts the rows of the group before and after the one held, in the
  // order they had.
  private gather(held: HTMLElement) {
    let last: HTMLElement | null = null;
    for (const { el } of this.group!.rows) {
      if (el === held) last = held;
      else if (last) {
        last.after(el);
        last = el;
      } else held.before(el);
    }
  }

  // onDrop reads the new order from the DOM that Sortable and gather
  // rearranged, then re-creates the list (gen) so Lit owns the DOM again.
  private async onDrop() {
    const s = this.series!;
    const g = this.group!;
    this.group = null;
    const same = [...g.home].every(([units, all]) => {
      const now = units.querySelectorAll(".unit");
      return now.length === all.length && all.every((el, i) => el === now[i]);
    });
    if (!g.moved || same) {
      this.gen++;
      return;
    }
    const order = this.pageOrder();
    const list = g.held.parentElement!;
    const to = list.dataset["book"]!;
    const shown = [...list.querySelectorAll(".unit")];
    const moves = g.rows
      .filter((r) => r.from !== list && r.el.parentElement === list)
      .map((r) => ({ from: r.from.dataset["book"]!, unit: r.el.dataset["unit"]!, at: shown.indexOf(r.el) }));
    await this.run(async () => {
      let now: Series | undefined;
      for (const m of moves) {
        const r = await api.moveUnit(kindOf(s.books.find((b) => b.id === m.from)!), s.id, m.from, m.unit, "", to);
        order.units[to]![m.at] = r.unit;
        now = r.series;
      }
      if (now) {
        // A unit moved may have taken the place of its online one.
        const has = new Set(now.books.find((b) => b.id === to)?.units.map((u) => u.id));
        order.units[to] = order.units[to]!.filter((u) => has.has(u));
      }
      if (g.rows.length > 1) this.unpick();
      return api.saveOrder(s.id, order);
    });
  }

  // pageOrder is the order of the books and units as the page shows them.
  private pageOrder() {
    const order = { books: [] as string[], units: {} as Record<string, string[]> };
    for (const vol of this.renderRoot.querySelectorAll<HTMLElement>(".books > .vol")) {
      const bid = vol.dataset["book"]!;
      order.books.push(bid);
      order.units[bid] = [...vol.querySelectorAll<HTMLElement>(".unit")].map((u) => u.dataset["unit"]!);
    }
    return order;
  }

  // sortBooks shows the books by their headings alone, to be put in order:
  // a book taller than the screen cannot be dragged among the others.
  private sortBooks = () => {
    this.mapping = null;
    this.unpick();
    this.bookOrder = this.series!.books.map((b) => b.id);
  };

  private moveBook(i: number, by: -1 | 1) {
    const list = [...this.bookOrder!];
    const j = i + by;
    if (j < 0 || j >= list.length) return;
    [list[i], list[j]] = [list[j]!, list[i]!];
    this.bookOrder = list;
  }

  // saveBookOrder keeps the order the books were put in; the units keep
  // theirs.
  private saveBookOrder = async () => {
    const s = this.series!;
    const books = this.bookOrder!;
    this.bookOrder = null;
    if (books.every((b, i) => b === s.books[i]?.id)) return;
    const units = Object.fromEntries(s.books.map((b) => [b.id, b.units.map((u) => u.id)]));
    await this.run(() => api.saveOrder(s.id, { books, units }));
  };

  private renderManageButtons(s: Series) {
    return html`<button class="btn sm" @click=${this.addBook}>＋ 新增本</button>
      ${s.books.length > 1 ? html`<button class="btn sm" @click=${this.sortBooks}>調整本的順序</button>` : ""}
      ${s.books.some((b) => b.units.length) ? html`<span class="muted hint">點選或拖過章節可多選，拖曳 ⠿ 調整順序，可拖到其他本</span>` : ""}`;
  }

  private renderBookOrder(s: Series, order: string[]) {
    return html`<div class="books sorting">
      ${order.map((id, i) => {
        const b = s.books.find((x) => x.id === id);
        if (!b) return nothing;
        return html`<div class="card vol" data-book=${id}>
          <div class="vol-head">
            <span class="bgrip" title="拖曳排序">⠿</span>
            <h3>${id === "-" ? html`-<span class="muted" style="font-weight:400">（未命名）</span>` : b.title}</h3>
            <span class="muted">${b.units.length} ${unitWord(kindOf(b))}</span>
            <button class="btn sm ghost" title="上移" ?disabled=${i === 0} @click=${() => this.moveBook(i, -1)}>↑</button>
            <button class="btn sm ghost" title="下移" ?disabled=${i === order.length - 1} @click=${() => this.moveBook(i, 1)}>↓</button>
          </div>
        </div>`;
      })}
    </div>`;
  }

  // ---- actions ----

  // saveMeta changes fields of the series. They are shown right away; the
  // changes are sent in order, each with those before it.
  private saveMeta(patch: Partial<EditableMeta>) {
    const old = this.series!;
    const sid = old.id;
    if (this.saveState !== "saving") this.stored = metaOf(old);
    const now: Series = { ...old, ...patch };
    this.series = now;
    const seq = ++this.saveSeq;
    // whether nothing was changed since, here or by going to another series
    const last = () => seq === this.saveSeq && this.series?.id === sid;
    clearTimeout(this.saveTimer);
    this.saveState = "saving";
    this.saving = this.saving.then(async () => {
      try {
        const s = await api.saveMeta(sid, metaOf(now));
        if (this.series?.id === sid) this.stored = metaOf(s);
        if (!last()) return;
        this.series = s;
        this.saveState = "saved";
        if (!this.manage) toast("已儲存"); // the bar is gone
        this.saveTimer = window.setTimeout(() => (this.saveState = ""), 2000);
      } catch (e) {
        showError(e);
        if (!last()) return;
        this.saveState = "";
        this.series = { ...this.series!, ...this.stored! };
        // What was typed stays in its box, to be saved again on leaving it.
        await this.updateComplete;
        for (const [key, el] of this.textBoxes()) {
          el.value = now[key];
          autosize(el);
        }
      }
    });
  }

  // textBoxes are the text boxes of the fields, shown in manage mode.
  private textBoxes(): ["name" | "summary", HTMLTextAreaElement][] {
    return [...this.renderRoot.querySelectorAll<HTMLTextAreaElement>("textarea.edit")].map((el) => [el.name as "name" | "summary", el]);
  }

  // typed is what the text boxes have that is not saved yet. An empty name
  // is not taken.
  private typed(): Partial<EditableMeta> {
    const out: Partial<EditableMeta> = {};
    if (!this.series) return out;
    for (const [key, el] of this.textBoxes()) {
      const v = key === "name" ? el.value.replace(/\s+/g, " ").trim() : el.value.trim();
      if (v !== this.series[key] && (v || key !== "name")) out[key] = v;
    }
    return out;
  }

  // flush saves what is still being typed, before the boxes go away.
  private flush() {
    if (!this.series) return;
    this.renderRoot.querySelectorAll<LorekTagsInput>(".kv lorek-tags-input").forEach((el) => el.commit());
    const t = this.typed();
    if (Object.keys(t).length) this.saveMeta(t);
  }

  // The "m" key enters and leaves manage mode, Esc drops what is picked.
  private onKey = (e: KeyboardEvent) => {
    if (this.picked.size && isShortcut(e, "Escape")) this.unpick();
    if (e.repeat || !this.series || !isShortcut(e, "m")) return;
    e.preventDefault();
    this.manage = !this.manage;
  };

  private onBeforeUnload = (e: BeforeUnloadEvent) => {
    this.flush();
    if (this.saveState === "saving") e.preventDefault();
  };

  private leaveText(e: Event) {
    const el = e.target as HTMLTextAreaElement;
    if (el.name === "name" && !el.value.trim()) toast("名稱不能空白", "error");
    const t = this.typed();
    if (Object.keys(t).length) this.saveMeta(t);
    else if (this.series) el.value = this.series[el.name as "name" | "summary"];
    autosize(el);
  }

  private onTextKey(e: KeyboardEvent) {
    const el = e.target as HTMLTextAreaElement;
    if (e.isComposing) return;
    if (e.key === "Escape") {
      el.value = this.series![el.name as "name" | "summary"];
      el.blur();
    } else if (e.key === "Enter" && el.name === "name") {
      e.preventDefault();
      el.blur();
    }
  }

  private renderText(key: "name" | "summary", label: string, value: string) {
    return html`<textarea class="input edit ${key}" name=${key} rows="1" aria-label=${label} placeholder=${label} .value=${value}
      @input=${(e: Event) => autosize(e.target as HTMLTextAreaElement)} @blur=${this.leaveText} @keydown=${this.onTextKey}></textarea>`;
  }

  // renderChoice is a control whose pick is saved at once.
  private renderChoice<T extends string>(value: T, options: [T, string][], pick: (v: T) => void) {
    return html`<div class="seg">
      ${options.map(([v, label]) => html`<button type="button" class=${value === v ? "on" : ""} @click=${() => value !== v && pick(v)}>${label}</button>`)}
    </div>`;
  }

  private async changeCover(change: () => Promise<Series>) {
    try {
      const { id, hasCover, coverVersion } = await change();
      if (this.series?.id === id) this.series = { ...this.series, hasCover, coverVersion };
    } catch (e) {
      showError(e);
    }
  }

  private uploadCover(e: Event) {
    const input = e.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = "";
    if (file) void this.changeCover(() => api.putCover(this.sid, file));
  }

  private moreMenu(s: Series) {
    menuDialog(s.name, [
      { label: "資料夾改名", run: () => this.renameFolder() },
      { label: "刪除系列", danger: true, run: () => this.deleteSeries() },
    ]);
  }

  private async renameFolder() {
    const old = decodeName(this.sid);
    const folder = (await promptDialog("資料夾改名", "資料夾名稱", old, "改名後網址會變更，舊書籤失效。不能用的字元會自動跳脫，例如 Re:Zero → Re%3AZero"))?.trim();
    if (!folder || folder === old || encodeName(folder) === this.sid) return;
    // busy until the page of the new name is shown: the old one is reported
    // as deleted.
    this.busy = true;
    try {
      await this.saving;
      const s = await api.renameSeries(this.sid, folder);
      this.series = null;
      replaceRoute(href("series", s.id) + "?manage");
    } catch (e) {
      this.busy = false;
      showError(e);
    }
  }

  // toShelf leaves a series that is gone for the bookshelf, as it was left
  // when the series was opened from there: with its filter and search.
  private toShelf() {
    if (!backTo("#/")) navigate();
  }

  private async deleteSeries() {
    const ok = await confirmDialog(`刪除系列「${this.series!.name}」？`, "整個資料夾（包含所有內容與閱讀進度）都會刪除，無法復原。", { ok: "刪除", danger: true });
    if (!ok) return;
    this.busy = true;
    try {
      await this.saving;
      await api.deleteSeries(this.sid);
      this.series = null;
      this.toShelf();
    } catch (e) {
      this.busy = false;
      showError(e);
    }
  }

  private async addBook() {
    const s = await openBookForm(this.series!);
    if (!s) return;
    this.series = s;
    this.gen++;
    this.loadUpdates();
  }

  private async renameBook(b: Book) {
    const name = await promptDialog("改名", "本的名稱", b.id === "-" ? "" : b.title);
    if (!name) return;
    await this.run(() => api.renameBook(this.sid, b.id, name));
    // The automatic update of a linked book is kept under its ID.
    if (b.origin) this.loadUpdates();
  }

  private async deleteBook(b: Book) {
    const ok = await confirmDialog(`刪除「${b.title}」？`, `裡面的 ${b.units.filter((u) => u.mode !== "online").length} 個單元會一起刪除，無法復原。`, { ok: "刪除", danger: true });
    if (ok) await this.run(() => api.deleteBook(this.sid, b.id));
  }

  private async newArticle(b: Book) {
    const title = await promptDialog("新增篇", "標題");
    if (!title) return;
    this.busy = true;
    try {
      const r = await api.createArticle(this.sid, b.id, title, `## ${title}\n\n`);
      navigate("edit", "novel", this.sid, b.id, r.unit);
    } catch (e) {
      showError(e);
    } finally {
      this.busy = false;
    }
  }

  private pickFiles(accept: string, multiple: boolean): Promise<File[]> {
    return new Promise((resolve) => {
      const input = document.createElement("input");
      input.type = "file";
      input.accept = accept;
      input.multiple = multiple;
      input.addEventListener("change", () => resolve([...(input.files ?? [])]));
      input.click();
    });
  }

  private async importArticles(b: Book) {
    const files = await this.pickFiles(".md,.txt,text/markdown,text/plain", true);
    if (files.length) {
      await this.run(() => api.importArticles(this.sid, b.id, files));
      toast(`已匯入 ${files.length} 個檔案`);
    }
  }

  private async uploadCBZ(b: Book) {
    const files = await this.pickFiles(".cbz,.zip", true);
    if (!files.length) return;
    toast(`上傳中（${files.length} 個檔案）…`);
    await this.run(() => api.uploadCBZ(this.sid, b.id, files));
  }

  private async uploadImages(b: Book) {
    const files = await this.pickFiles("image/*", true);
    if (!files.length) return;
    const title = await promptDialog("上傳圖片建立新章", "章的名稱", "", `共 ${files.length} 張，依檔名自然排序。`);
    if (!title) return;
    files.sort((x, y) => x.name.localeCompare(y.name, undefined, { numeric: true }));
    await this.run(async () => (await api.uploadImageChapter(this.sid, b.id, title, files)).series);
  }

  private async toggleFinished(b: Book, u: Unit) {
    await this.run(() => api.setFinished(this.sid, b.id, u.id, !u.finished));
  }

  private async setBookFinished(b: Book, finished: boolean) {
    await this.run(() => api.setBookFinished(this.sid, b.id, finished));
  }

  private async renameUnit(b: Book, u: Unit) {
    const title = await promptDialog("改名", "標題", u.title);
    if (title && title !== u.title) await this.run(async () => (await api.moveUnit(kindOf(b), this.sid, b.id, u.id, title, b.id)).series);
  }

  // movable are the units picked that can go to another book: all of one
  // type of book. It is empty when there is no other book for them.
  private movable(): { book: Book; units: Unit[] }[] {
    const groups = this.pickedUnits();
    const b = groups[0]?.book;
    return b && this.sameKind(b) > 1 && groups.every((g) => g.book.type === b.type) ? groups : [];
  }

  private async movePicked() {
    const groups = this.movable();
    const first = groups[0]?.book;
    if (!first) return;
    const n = groups.reduce((n, g) => n + g.units.length, 0);
    // not the book they are all in already
    const books = this.series!.books.filter((x) => x.type === first.type && (groups.length > 1 || x.id !== first.id));
    const to = await chooseDialog(`移動選取的 ${n} ${unitWord(kindOf(first))}`, "移到", books.map((x) => ({ value: x.id, label: x.title })), books[0]!.id);
    if (!to) return;
    await this.run(async () => {
      let s: Series | undefined;
      for (const g of groups) {
        if (g.book.id === to) continue;
        for (const u of g.units) s = (await api.moveUnit(kindOf(g.book), this.sid, g.book.id, u.id, "", to)).series;
      }
      this.unpick();
      return s;
    });
  }

  // moveUnit moves u to a book asked for, with the others picked when it is
  // one of them.
  private async moveUnit(b: Book, u: Unit) {
    if (this.picked.has(this.pickKey(b, u)) && this.movable().reduce((n, g) => n + g.units.length, 0) > 1) return this.movePicked();
    const books = this.series!.books.filter((x) => x.type === b.type);
    const to = await chooseDialog(`移動「${u.title}」`, "移到", books.map((x) => ({ value: x.id, label: x.title })), b.id);
    if (to && to !== b.id) await this.run(async () => (await api.moveUnit(kindOf(b), this.sid, b.id, u.id, "", to)).series);
  }

  private async deleteUnit(b: Book, u: Unit) {
    const what = kindOf(b) === "comic" ? "這一章的所有頁面會一起刪除。" : "這一篇會被刪除。";
    const msg = what + "刪除後無法復原。";
    const opts = { ok: "刪除", danger: true };
    // A unit downloaded from the linked source can be hidden there too, so
    // that it is not offered again.
    if (this.chaptersOf(b, u).length) {
      const r = await confirmCheckDialog(`刪除「${u.title}」？`, msg, { label: "同時隱藏線上章節（不再列出，也不會自動下載）", checked: false }, opts);
      if (r) await this.run(() => api.deleteUnit(kindOf(b), this.sid, b.id, u.id, r.checked));
      return;
    }
    const ok = await confirmDialog(`刪除「${u.title}」？`, msg, opts);
    if (ok) await this.run(() => api.deleteUnit(kindOf(b), this.sid, b.id, u.id));
  }

  private editHref(b: Book, u: Unit): string {
    return href("edit", kindOf(b), this.sid, b.id, u.id);
  }

  private unitMenu(b: Book, u: Unit) {
    if (u.mode === "online") {
      menuDialog(u.title, [
        { label: u.finished ? "標為未讀" : "標為已讀", run: () => this.toggleFinished(b, u) },
        { label: "下載", run: () => this.downloadOnline(b, u) },
        ...(this.sameKind(b) > 1 ? [{ label: "移到其他本", run: () => this.moveUnit(b, u) }] : []),
        { label: "隱藏", run: () => this.setHidden(this.sourceOf(b, u), this.chapterOf(u), u.title, true) },
      ]);
      return;
    }
    menuDialog(u.title, [
      { label: u.finished ? "標為未讀" : "標為已讀", run: () => this.toggleFinished(b, u) },
      { label: kindOf(b) === "comic" ? "編輯頁面" : "編輯內容", run: () => (location.hash = this.editHref(b, u)) },
      { label: "改名", run: () => this.renameUnit(b, u) },
      ...(this.sameKind(b) > 1 ? [{ label: "移到其他本", run: () => this.moveUnit(b, u) }] : []),
      ...(this.chaptersOf(b, u).length
        ? [{ label: "取消對應", run: () => this.mapChapter(b, u, "") }]
        : b.origin || b.units.some((x) => x.mode === "online")
          ? [{ label: "對應線上章", run: () => this.startMapping(b, u) }]
          : []),
      { label: "刪除", danger: true, run: () => this.deleteUnit(b, u) },
    ]);
  }

  // sameKind counts the books of the type of b, b included.
  private sameKind(b: Book): number {
    return this.series!.books.filter((x) => x.type === b.type).length;
  }

  // ---- rendering ----

  private renderUnit(s: Series, b: Book, u: Unit) {
    const p = s.progress;
    const cur = p?.book === b.id && p?.unit === u.id;
    const online = u.mode === "online";
    const cls = `unit ${cur ? "cur" : u.finished ? "read" : ""} ${online ? "online" : ""}`;
    const extra = cur && !u.finished ? (b.type === "comic" ? `p.${(p?.page ?? 0) + 1}` : p?.position ? `${Math.round(p.position * 100)}%` : "") : "";
    const cloud = online ? html`<span class="cloud" title="未下載，從線上來源閱讀">☁</span>` : "";
    if (!this.manage) {
      return html`<a class=${cls} href=${readHref({ id: s.id, type: kindOf(b) }, b.id, u.id, cur ? p!.page : 0)} title=${online ? `${u.title}（未下載，線上閱讀）` : u.title}>
        ${cloud}<span class="t">${cur ? "▶ " : ""}${u.title}</span>${u.finished ? "✓" : extra}
      </a>`;
    }
    const mp = this.mapping;
    if (mp) {
      const idle = html`<span class="grip idle">⠿</span><input class="pick-box idle" type="checkbox" disabled />`;
      if (mp.book === b.id && mp.unit === u.id) {
        return html`<div class=${cls} data-unit=${u.id}>
          ${idle}<span class="t" title=${u.title}>${u.title} <small>選擇要對應的線上章</small></span>
          <button class="btn sm" @click=${() => (this.mapping = null)}>取消</button>
        </div>`;
      }
      if (online && mp.book === b.id) {
        const self = b.units.find((x) => x.id === mp.unit);
        return html`<div class=${cls} data-unit=${u.id}>
          ${idle}${cloud}<span class="t" title=${u.title}>${u.title}</span>
          <button class="btn sm primary" @click=${() => self && this.mapChapter(b, self, this.chapterOf(u))}>對應</button>
        </div>`;
      }
      return html`<div class="${cls} off" data-unit=${u.id}>
        ${idle}${cloud}<span class="t" title=${u.title}>${u.title}</span>
      </div>`;
    }
    if (online) {
      const from = this.sourceOf(b, u);
      return this.renderPickable(b, u, cls, html`${cloud}<span class="t" title=${u.title}>${u.title} <small>${["未下載", from.id !== b.id ? `來自「${from.title}」` : "", u.finished ? "已讀" : extra].filter(Boolean).join("・")}</small></span>
        <button class="btn sm ghost m-only" @click=${() => this.unitMenu(b, u)}>⋯</button>
        <span class="ops d-only">
          <button class="btn sm ghost" @click=${() => this.toggleFinished(b, u)}>${u.finished ? "未讀" : "已讀"}</button>
          <button class="btn sm ghost" @click=${() => this.downloadOnline(b, u)}>下載</button>
          ${this.sameKind(b) > 1 ? html`<button class="btn sm ghost" @click=${() => this.moveUnit(b, u)}>移動</button>` : ""}
          <button class="btn sm ghost" @click=${() => this.setHidden(this.sourceOf(b, u), this.chapterOf(u), u.title, true)}>隱藏</button>
        </span>`);
    }
    const mode = u.mode === "cbz" ? "cbz" : u.mode === "dir" ? "資料夾" : "";
    const mapped = this.mappedTo(b, u);
    const note = [mode, mapped.length ? `對應：${mapped.join("、")}` : "", u.finished ? "已讀" : extra];
    return this.renderPickable(b, u, cls, html`<span class="t" title=${u.title}>${u.title} <small>${note.filter(Boolean).join("・")}</small></span>
      <button class="btn sm ghost m-only" @click=${() => this.unitMenu(b, u)}>⋯</button>
      <span class="ops d-only">
        <button class="btn sm ghost" @click=${() => this.toggleFinished(b, u)}>${u.finished ? "未讀" : "已讀"}</button>
        <a class="btn sm ghost" href=${this.editHref(b, u)}>${kindOf(b) === "comic" ? "編輯頁面" : "編輯"}</a>
        <button class="btn sm ghost" @click=${() => this.renameUnit(b, u)}>改名</button>
        ${this.sameKind(b) > 1 ? html`<button class="btn sm ghost" @click=${() => this.moveUnit(b, u)}>移動</button>` : ""}
        ${mapped.length
          ? html`<button class="btn sm ghost" @click=${() => this.mapChapter(b, u, "")}>取消對應</button>`
          : b.origin || b.units.some((x) => x.mode === "online")
            ? html`<button class="btn sm ghost" @click=${() => this.startMapping(b, u)}>對應</button>`
            : ""}
        <button class="btn sm ghost danger" @click=${() => this.deleteUnit(b, u)}>刪除</button>
      </span>`);
  }

  // renderHidden lists the chapters hidden from book b, in manage mode.
  private renderHidden(b: Book) {
    const o = b.origin;
    const hidden = new Set(o?.hidden ?? []);
    const list = (o?.chapters ?? []).filter((c) => hidden.has(c.id) && (!o?.units?.[c.id] || o.units[c.id]!.endsWith(`/~${c.id}`)));
    if (!list.length) return "";
    const open = this.showHidden.has(b.id);
    return html`<div class="hidden-row">
        <button @click=${() => this.toggleShowHidden(b)}>${open ? "▾" : "▸"} 已隱藏 ${list.length} ${unitWord(kindOf(b))}</button>
      </div>
      ${open
        ? list.map(
            (c) => html`<div class="hrow">
              <span class="t" title=${c.title}>${c.title}</span>
              <button class="btn sm ghost" @click=${() => this.setHidden(b, c.id, c.title, false)}>取消隱藏</button>
            </div>`,
          )
        : ""}`;
  }

  private renderBook(s: Series, b: Book) {
    const done = b.units.filter((u) => u.finished).length;
    const total = b.units.length;
    const word = unitWord(kindOf(b));
    const online = b.units.filter((u) => u.mode === "online").length;
    let stat = total === 0 ? "空" : done === total ? `${total} ${word}・已讀完` : done ? `${total} ${word}・${done} / ${total}` : `${total} ${word}`;
    if (online) stat += `・${online} ${word}未下載`;
    const single = b.id === "-";
    const m = this.manage;
    return html`<div class="card vol" data-book=${b.id}>
      <div class="vol-head">
        ${single && s.books.length === 1
          ? m
            ? html`<h3 class="muted" style="font-weight:400">（單本系列，本名為 <code>-</code>）</h3>`
            : html`<h3>${b.type === "comic" ? "章節" : "目錄"}</h3>`
          : single
            ? html`<h3>-<span class="muted" style="font-weight:400">（未命名）</span></h3>`
            : html`<h3>${b.title}</h3>`}
        ${s.type === "mixed" ? html`<span class="badge kind">${b.type === "comic" ? "漫畫" : b.type === "novel" ? "小說" : "未知"}</span>` : ""}
        <span class="muted">${stat}</span>
        ${m
          ? html`<span class="wraprow">
              ${b.type === "novel"
                ? html`<button class="btn sm" @click=${() => this.newArticle(b)}>＋ 新增篇</button>
                    <button class="btn sm" @click=${() => this.importArticles(b)}>匯入 md/txt</button>`
                : html`<button class="btn sm" @click=${() => this.uploadCBZ(b)}>↑ 上傳 cbz</button>
                    <button class="btn sm" @click=${() => this.uploadImages(b)}>上傳圖片建立新章</button>`}
              ${!b.origin && b.type === "comic" && Object.keys(this.remotes ?? {}).length
                ? html`<button class="btn sm" @click=${() => this.relink(b)}>🔗 新增來源</button>`
                : ""}
              ${total
                ? done === total
                  ? html`<button class="btn sm" @click=${() => this.setBookFinished(b, false)}>全部未讀</button>`
                  : html`<button class="btn sm" @click=${() => this.setBookFinished(b, true)}>全部已讀</button>`
                : ""}
              <button class="btn sm" @click=${() => this.renameBook(b)}>${single ? "改名為…" : "改名"}</button>
              <button class="btn sm danger" @click=${() => this.deleteBook(b)}>刪除</button>
            </span>`
          : ""}
        ${b.origin && !m ? this.renderOriginLink(b) : ""}
      </div>
      ${b.origin && m ? this.renderOrigin(b) : ""}
      <div class="units" data-book=${b.id} data-kind=${b.type}>${b.units.map((u) => this.renderUnit(s, b, u))}</div>
      ${m && b.origin ? this.renderHidden(b) : ""}
    </div>`;
  }

  private renderActions(s: Series) {
    const first = s.books.find((b) => b.units.length);
    if (!first) return nothing;
    const p = s.progress;
    const cur = p && s.books.find((b) => b.id === p.book)?.units.find((u) => u.id === p.unit);
    if (!cur || !p) {
      return html`<div class="actions"><a class="btn primary" href=${readHref({ id: s.id, type: kindOf(first) }, first.id, first.units[0]!.id)}>▶ 開始閱讀</a></div>`;
    }
    const book = s.books.find((b) => b.id === p.book)!;
    const label = `${s.books.length > 1 ? book.title + " " : ""}${cur.title}${book.type === "comic" && p.page > 0 ? ` p.${p.page + 1}` : ""}`;
    return html`<div class="actions">
      <a class="btn primary" href=${readHref({ id: s.id, type: kindOf(book) }, p.book, p.unit, book.type === "comic" ? p.page : 0)}><span>▶ 繼續閱讀：${label}</span></a>
      <a class="btn" href=${readHref({ id: s.id, type: kindOf(first) }, first.id, first.units[0]!.id)}>從頭開始</a>
    </div>`;
  }

  override render() {
    if (this.error) {
      return html`<div class="topbar"><lorek-nav .crumbs=${[{ label: "書架", href: "#/" }]}></lorek-nav></div>
        <div class="empty">${this.error}</div>`;
    }
    const s = this.series;
    if (!s) return html`<div class="topbar"><lorek-nav .crumbs=${[{ label: "書架", href: "#/" }]}></lorek-nav></div><div class="spinner">載入中…</div>`;
    const units = s.books.reduce((n, b) => n + b.units.length, 0);
    const kindLabel = s.type === "comic" ? "漫畫" : s.type === "novel" ? "小說" : s.type === "mixed" ? "小說＋漫畫" : "空系列";
    const unitsLabel = s.type === "comic" ? "章" : s.type === "novel" ? "篇" : "個單元";
    const m = this.manage;
    return html`<div class="topbar">
        <lorek-nav .crumbs=${[{ label: "書架", href: "#/" }, { label: s.name }]}></lorek-nav>
        <div class="grow"></div>
        <lorek-downloads></lorek-downloads>
        <a class="btn ghost" href=${href("settings")}>⚙</a>
      </div>
      <div class="wrap ${m ? "manage with-bar" : ""}">
        <div class="detail">
          <div class="cover-box">
            <lorek-cover .sid=${s.id} .name=${s.name} .version=${s.coverVersion}></lorek-cover>
            ${m
              ? html`<div class="cover-btns">
                  <label class="btn sm" title=${s.type === "comic" ? "未設定時使用第一頁" : "未設定時以名稱產生文字封面"}>換封面<input type="file" accept="image/*" hidden @change=${this.uploadCover} /></label>
                  ${s.coverVersion.startsWith("c") ? html`<button class="btn sm" @click=${() => this.changeCover(() => api.deleteCover(this.sid))}>移除</button>` : ""}
                </div>`
              : ""}
          </div>
          <div class="info">
            <div class="dhead">
              ${m ? this.renderText("name", "名稱", s.name) : html`<h1 class="grow">${s.name}</h1>`}
              <button class="btn ${m ? "primary" : ""}" title=${m ? "完成管理（M）" : "管理（M）"} @click=${() => (this.manage = !m)}>☰<span class="d-only">&nbsp;管理</span></button>
            </div>
            <dl class="kv">
              ${m
                ? html`<dt>作者</dt>
                    <dd><lorek-tags-input .value=${s.authors} .suggestions=${this.authorList} .onChange=${(authors: string[]) => this.saveMeta({ authors })}></lorek-tags-input></dd>
                    <dt>標籤</dt>
                    <dd><lorek-tags-input .value=${s.tags} .suggestions=${this.tagList ?? []} .onChange=${(tags: string[]) => this.saveMeta({ tags })}></lorek-tags-input></dd>`
                : html`${s.authors.length ? html`<dt>作者</dt><dd>${s.authors.map((a) => html`<span class="chip">${a}</span>`)}</dd>` : ""}
                  ${s.tags.length ? html`<dt>標籤</dt><dd>${s.tags.map((t) => html`<span class="chip">${t}</span>`)}</dd>` : ""}`}
              <dt>狀態</dt>
              <dd>
                ${m
                  ? this.renderChoice(s.status, [["ongoing", "連載"], ["completed", "完結"]], (status) => this.saveMeta({ status }))
                  : html`<span class="badge ${s.status}">${s.status === "completed" ? "完結" : "連載"}</span>`}
                <span class="badge kind">${kindLabel}</span>
                <span class="muted">${s.books.length} 本・${units} ${unitsLabel}</span>
              </dd>
              ${m && (s.type === "comic" || s.type === "mixed")
                ? html`<dt>瀏覽</dt>
                    <dd>
                      ${this.renderChoice(s.viewMode, [["", "預設"], ["single", "單頁"], ["webtoon", "條漫"]], (viewMode) => this.saveMeta({ viewMode }))}
                      ${this.renderChoice(s.direction, [["", "預設"], ["ltr", "左→右"], ["rtl", "右→左"]], (direction) => this.saveMeta({ direction }))}
                    </dd>`
                : ""}
              ${this.renderFollows(s)}
              ${m ? html`<dt class="top">簡介</dt><dd>${this.renderText("summary", "簡介", s.summary)}</dd>` : ""}
            </dl>
            ${m && s.metaSource !== "series.json"
              ? html`<div class="warn">⚠ 目前資料來自${s.metaSource === "comicinfo" ? " ComicInfo.xml" : "預設值"}，尚未儲存為 series.json</div>`
              : ""}
            ${s.summary && !m
              ? html`<p class="summary" @click=${(e: Event) => (e.currentTarget as HTMLElement).classList.toggle("open")}>${s.summary}</p>`
              : ""}
            ${this.renderActions(s)}
          </div>
        </div>
        ${!s.type ? html`<div class="empty">這個資料夾裡還沒有內容。</div>` : ""}
        ${s.type && !s.books.length && s.follows[0]
          ? html`<div class="empty">還沒有下載任何章節。到 <a class="link" href=${href("remote", s.follows[0].source, "series", s.follows[0].id)}>線上作品頁</a> 挑選章節下載後，該卷就會出現在這裡。</div>`
          : ""}
        ${keyed(
          this.gen,
          m && this.bookOrder ? this.renderBookOrder(s, this.bookOrder) : html`<div class="books">${s.books.map((b) => this.renderBook(s, b))}</div>`,
        )}
        ${m ? this.renderManageBar(s) : ""}
      </div>`;
  }
}

// relTime describes an ISO time relative to now, like "3 小時前".
function relTime(iso: string): string {
  const d = (new Date(iso).getTime() - Date.now()) / 1000;
  const a = Math.abs(d);
  const [n, unit] = a < 60 ? [0, ""] : a < 3600 ? [Math.round(a / 60), "分鐘"] : a < 86400 ? [Math.round(a / 3600), "小時"] : [Math.round(a / 86400), "天"];
  if (!unit) return d < 0 ? "剛剛" : "即將";
  return `${n} ${unit}${d < 0 ? "前" : "後"}`;
}
