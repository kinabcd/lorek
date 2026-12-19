import { css, html, LitElement, nothing, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { keyed } from "lit/directives/keyed.js";
import Sortable, { type SortableEvent } from "sortablejs";
import * as api from "../api.ts";
import type { Book, Series, SeriesFollow, Unit, UpdateInfo } from "../api.ts";
import { chooseDialog, confirmCheckDialog, confirmDialog, menuDialog, promptDialog } from "../components/dialog.ts";
import { openBookForm } from "../components/book-form.ts";
import { openRelink } from "../components/relink-dialog.ts";
import { openSeriesForm } from "../components/series-form.ts";
import { onSeriesEvent } from "../events.ts";
import { href, navigate } from "../router.ts";
import { theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import "../components/cover.ts";
import "../components/downloads.ts";
import "../components/nav.ts";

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

// followKey keys the update state of a followed online series in upds,
// apart from the books.
function followKey(f: { source: string; id: string }): string {
  return `\u0000${f.source}/${f.id}`;
}

@customElement("lorek-series-page")
export class LorekSeriesPage extends LitElement {
  @property()
  accessor sid = "";

  @state() accessor series: Series | null = null;
  @state() accessor error = "";
  @state() accessor manage = false;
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
  // gen re-creates the book list after a drag, see onDrop.
  @state() accessor gen = 0;

  static override styles = [
    theme,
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
      .origin .note {
        font-size: 12px;
        color: var(--c-muted);
      }
      .origin .note.err {
        color: var(--c-danger);
      }
      .link-src {
        margin-left: auto;
      }
      .kv dd.follows {
        display: grid;
        gap: 8px;
        justify-items: start;
      }
      .frow {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        align-items: center;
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
      .manage-bar {
        display: flex;
        flex-wrap: wrap;
        gap: 8px;
        align-items: center;
        padding: 10px 14px;
        margin-top: 20px;
        border: 1px dashed var(--c-accent);
        border-radius: 8px;
        background: color-mix(in srgb, var(--c-accent) 6%, transparent);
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
        .detail lorek-cover {
          grid-row: 1 / 3;
          --cover-font: 11px;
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
        .manage-bar {
          gap: 6px;
        }
      }
    `,
  ];

  private unsubscribe?: () => void;
  private sortables: Sortable[] = [];
  private reloadTimer = 0;

  override connectedCallback(): void {
    super.connectedCallback();
    this.unsubscribe = onSeriesEvent((ev) => {
      if (ev.id !== this.sid || this.busy) return;
      if (ev.op === "delete") {
        toast("系列已被刪除或改名");
        navigate();
        return;
      }
      clearTimeout(this.reloadTimer);
      this.reloadTimer = window.setTimeout(() => this.load(), 300);
    });
  }

  override disconnectedCallback(): void {
    this.unsubscribe?.();
    this.destroySortables();
    clearTimeout(this.reloadTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("sid")) {
      this.series = null;
      this.error = "";
      this.load();
    }
  }

  override updated(changed: PropertyValues<this>): void {
    if (changed.has("manage") || changed.has("gen") || changed.has("series")) this.setupSortables();
  }

  private async load() {
    try {
      this.series = await api.getSeries(this.sid);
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

  private async downloadOnline(b: Book, u: Unit) {
    const o = b.origin!;
    try {
      await api.startDownload(o.source, o.id, [this.chapterOf(u)]);
      toast(`已加入下載佇列：${u.title}`);
    } catch (e) {
      showError(e);
    }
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

  private async setFollowAuto(f: SeriesFollow, on: boolean) {
    try {
      const u = await api.setFollowAuto(this.sid, f, on);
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
      toast(r.new ? `找到 ${r.new} 個新章節，開始下載` : "沒有新卷或新章節");
    } catch (e) {
      showError(e);
      this.loadUpdates();
    } finally {
      this.checking = "";
    }
  }

  private async unfollow(f: SeriesFollow) {
    const ok = await confirmDialog("停止追蹤", "這部線上作品之後新增的卷不再自動建立與下載。已連結的各卷仍會照各自的設定追新章。", { ok: "停止追蹤" });
    if (!ok) return;
    await this.run(() => api.unfollow(this.sid, f));
    const { [followKey(f)]: _, ...rest } = this.upds;
    this.upds = rest;
  }

  private async addFollow() {
    const text = await promptDialog(
      "新增追蹤",
      "線上作品的連結",
      "",
      "到線上小說，或有多本的線上漫畫的作品頁按「🔗 複製連結」，貼在這裡。之後那部作品新增的卷或本，會自動在這個系列建立並下載。",
    );
    if (!text) return;
    const l = api.parseRemoteLink(text);
    if (!l) {
      showError(new Error("看不懂這串文字，請到線上作品頁按「🔗 複製連結」。"));
      return;
    }
    await this.run(() => api.addFollow(this.sid, { source: l.rid, id: l.sid }));
    this.loadUpdates();
  }

  // renderFollows lists the followed online series; in manage mode with
  // their controls and a way to follow one more.
  private renderFollows(s: Series) {
    if (!this.manage) return s.follows.map((f) => this.renderFollow(f));
    return html`<dt>追蹤</dt>
      <dd class="follows">
        ${s.follows.map((f) => html`<div class="frow">${this.renderFollow(f)}</div>`)}
        <button class="btn sm" title="貼上線上作品的連結，追蹤它之後新增的卷或本" @click=${this.addFollow}>＋ 新增追蹤</button>
      </dd>`;
  }

  // renderFollow shows a followed online series: a plain link with its
  // dt outside manage mode, the controls in it.
  private renderFollow(f: SeriesFollow) {
    const u = this.upds[followKey(f)];
    const gone = !!u && !u.sourceName;
    const name = u ? u.sourceName || `${f.source}（已移除）` : this.sourceName(f.source);
    const link = gone
      ? html`<span class="muted">${name}</span>`
      : html`<a class="link" href=${href("remote", f.source, "series", f.id)}>${u?.error ? "⚠ " : ""}${name}・線上章節</a>`;
    if (!this.manage) {
      return html`<dt>追蹤</dt><dd>${link}${u && !u.auto ? html` <span class="muted">（新卷不自動下載）</span>` : ""}</dd>`;
    }
    const when = (t?: string) => (t ? relTime(t) : "");
    let note = "";
    if (gone) note = "上游來源已從設定中移除，無法自動更新";
    else if (u?.error) note = `上次檢查失敗（${when(u.tried)}）：${u.error}`;
    else if (u?.checked) note = `上次檢查：${when(u.checked)}`;
    return html`${link}
        ${u
          ? html`<div class="seg">
                <button class=${u.auto ? "on" : ""} title="來源新增的卷自動建立並下載" @click=${() => !u.auto && this.setFollowAuto(f, true)}>追新卷</button>
                <button class=${u.auto ? "" : "on"} @click=${() => u.auto && this.setFollowAuto(f, false)}>關閉</button>
              </div>
              <button class="btn sm" ?disabled=${!!this.checking || gone} @click=${() => this.checkFollow(f)}>${this.checking === followKey(f) ? "檢查中…" : "立即檢查"}</button>`
          : ""}
        <button class="btn sm ghost" @click=${() => this.unfollow(f)}>停止追蹤</button>
        ${note ? html`<div class="muted" style="font-size:12px;flex-basis:100%">${note}</div>` : ""}`;
  }

  private async setAuto(b: Book, on: boolean) {
    try {
      const u = await api.setAutoUpdate(this.sid, b.id, on);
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
      toast(r.new ? `找到 ${r.new} 個新章節，開始下載` : "沒有新章節");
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
    const name = u ? u.sourceName || `${o.source}（已移除）` : this.sourceName(o.source);
    const when = (t?: string) => (t ? relTime(t) : "");
    let note = "";
    if (u?.error) note = `上次檢查失敗（${when(u.tried)}）：${u.error}`;
    else if (u?.checked) note = `上次檢查：${when(u.checked)}`;
    else if (u) note = "尚未檢查";
    if (u?.next && !u.error) note += `，下次約 ${when(u.next)}`;
    else if (u?.next) note += `；下次約 ${when(u.next)}`;
    else if (u?.auto && u.hours === 0) note += "（設定中已關閉自動檢查）";
    if (gone) note = b.type === "comic" ? "上游來源已從設定中移除，無法自動更新；可先「解除」，再「新增來源」改用其他來源" : "上游來源已從設定中移除，無法自動更新";
    return html`<div class="origin">
      <span class="src">🔗
        ${gone ? html`<span class="muted">${name}</span>` : html`<a class="link" href=${href("remote", o.source, "series", o.id)}>${name}・線上章節</a>`}
      </span>
      ${u
        ? html`<div class="seg">
              <button class=${u.auto ? "on" : ""} title="自動檢查新章節" @click=${() => !u.auto && this.setAuto(b, true)}>自動追更</button>
              <button class=${u.auto ? "" : "on"} @click=${() => u.auto && this.setAuto(b, false)}>關閉</button>
            </div>
            <button class="btn sm" ?disabled=${!!this.checking || gone} @click=${() => this.checkNow(b)}>${this.checking === b.id ? "檢查中…" : "立即檢查"}</button>`
        : ""}
      <span class="note ${u?.error || gone ? "err" : ""}">${note}</span>
      <span class="grow"></span>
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
    const books = root.querySelector<HTMLElement>(".books");
    if (books && this.series.books.length > 1) {
      this.sortables.push(Sortable.create(books, { ...common, handle: ".bgrip", draggable: ".vol", onEnd: () => this.onDrop() }));
    }
    for (const el of root.querySelectorAll<HTMLElement>(".units")) {
      this.sortables.push(
        Sortable.create(el, {
          ...common,
          group: "units",
          handle: ".grip",
          draggable: ".unit",
          // an online unit belongs to the source of its book, and units stay
          // in books of their type
          onMove: (e) => !(e.dragged.dataset["online"] && e.to !== e.from) && e.to.dataset["kind"] === e.from.dataset["kind"],
          onEnd: (e) => this.onDrop(e),
        }),
      );
    }
  }

  // onDrop reads the new order from the DOM that Sortable rearranged, then
  // re-creates the list (gen) so Lit owns the DOM again.
  private async onDrop(e?: SortableEvent) {
    const s = this.series!;
    const root = this.renderRoot;
    const order = { books: [] as string[], units: {} as Record<string, string[]> };
    for (const vol of root.querySelectorAll<HTMLElement>(".books > .vol")) {
      const bid = vol.dataset["book"]!;
      order.books.push(bid);
      order.units[bid] = [...vol.querySelectorAll<HTMLElement>(".unit")].map((u) => u.dataset["unit"]!);
    }
    const from = (e?.from as HTMLElement | undefined)?.dataset["book"];
    const to = (e?.to as HTMLElement | undefined)?.dataset["book"];
    const uid = (e?.item as HTMLElement | undefined)?.dataset["unit"];
    if (e && e.oldIndex === e.newIndex && from === to) {
      this.gen++;
      return;
    }
    await this.run(async () => {
      if (from && to && uid && from !== to) {
        const r = await api.moveUnit(kindOf(s.books.find((b) => b.id === from)!), s.id, from, uid, "", to);
        order.units[to] = order.units[to]!.map((u) => (u === uid ? r.unit : u));
      }
      return api.saveOrder(s.id, order);
    });
  }

  // ---- actions ----

  private async edit() {
    const s = await openSeriesForm(this.series);
    if (!s) return;
    if (s.id !== this.sid) navigate("series", s.id);
    else this.series = s;
  }

  private async deleteSeries() {
    const s = this.series!;
    const ok = await confirmDialog(`刪除系列「${s.name}」？`, "整個資料夾（包含所有內容與閱讀進度）都會刪除，無法復原。", {
      ok: "刪除",
      danger: true,
    });
    if (!ok) return;
    try {
      this.busy = true;
      await api.deleteSeries(s.id);
      navigate();
    } catch (e) {
      showError(e);
    } finally {
      this.busy = false;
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

  private async moveUnit(b: Book, u: Unit) {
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
    if (Object.values(b.origin?.units ?? {}).includes(u.id)) {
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
        { label: "隱藏", run: () => this.setHidden(b, this.chapterOf(u), u.title, true) },
      ]);
      return;
    }
    menuDialog(u.title, [
      { label: u.finished ? "標為未讀" : "標為已讀", run: () => this.toggleFinished(b, u) },
      { label: kindOf(b) === "comic" ? "編輯頁面" : "編輯內容", run: () => (location.hash = this.editHref(b, u)) },
      { label: "改名", run: () => this.renameUnit(b, u) },
      ...(this.sameKind(b) > 1 ? [{ label: "移到其他本", run: () => this.moveUnit(b, u) }] : []),
      { label: "刪除", danger: true, run: () => this.deleteUnit(b, u) },
    ]);
  }

  private async setView(patch: Partial<Pick<Series, "viewMode" | "direction">>) {
    const s = this.series!;
    await this.run(() =>
      api.saveMeta(s.id, {
        name: s.name,
        authors: s.authors,
        tags: s.tags,
        status: s.status,
        summary: s.summary,
        viewMode: patch.viewMode ?? s.viewMode,
        direction: patch.direction ?? s.direction,
      }),
    );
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
    if (online) {
      return html`<div class=${cls} data-unit=${u.id} data-online="1">
        <span class="grip" title="拖曳排序（只能在這一本裡移動）">⠿</span>
        ${cloud}<span class="t" title=${u.title}>${u.title} <small>${["未下載", u.finished ? "已讀" : extra].filter(Boolean).join("・")}</small></span>
        <button class="btn sm ghost m-only" @click=${() => this.unitMenu(b, u)}>⋯</button>
        <span class="ops d-only">
          <button class="btn sm ghost" @click=${() => this.toggleFinished(b, u)}>${u.finished ? "未讀" : "已讀"}</button>
          <button class="btn sm ghost" @click=${() => this.downloadOnline(b, u)}>下載</button>
          <button class="btn sm ghost" @click=${() => this.setHidden(b, this.chapterOf(u), u.title, true)}>隱藏</button>
        </span>
      </div>`;
    }
    const mode = u.mode === "cbz" ? "cbz" : u.mode === "dir" ? "資料夾" : "";
    return html`<div class=${cls} data-unit=${u.id}>
      <span class="grip" title="拖曳排序">⠿</span>
      <span class="t" title=${u.title}>${u.title} <small>${[mode, u.finished ? "已讀" : extra].filter(Boolean).join("・")}</small></span>
      <button class="btn sm ghost m-only" @click=${() => this.unitMenu(b, u)}>⋯</button>
      <span class="ops d-only">
        <button class="btn sm ghost" @click=${() => this.toggleFinished(b, u)}>${u.finished ? "未讀" : "已讀"}</button>
        <a class="btn sm ghost" href=${this.editHref(b, u)}>${kindOf(b) === "comic" ? "編輯頁面" : "編輯"}</a>
        <button class="btn sm ghost" @click=${() => this.renameUnit(b, u)}>改名</button>
        ${this.sameKind(b) > 1 ? html`<button class="btn sm ghost" @click=${() => this.moveUnit(b, u)}>移動</button>` : ""}
        <button class="btn sm ghost danger" @click=${() => this.deleteUnit(b, u)}>刪除</button>
      </span>
    </div>`;
  }

  // renderHidden lists the chapters hidden from book b, in manage mode.
  private renderHidden(b: Book) {
    const o = b.origin;
    const hidden = new Set(o?.hidden ?? []);
    const list = (o?.chapters ?? []).filter((c) => hidden.has(c.id) && !o?.units?.[c.id]);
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
        ${m && s.books.length > 1 ? html`<span class="bgrip" title="拖曳排序">⠿</span>` : ""}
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
      <div class="wrap ${m ? "manage" : ""}">
        <div class="detail">
          <lorek-cover .sid=${s.id} .name=${s.name} .version=${s.coverVersion}></lorek-cover>
          <div class="info">
            <div class="dhead">
              <h1 class="grow">${s.name}</h1>
              <button class="btn" @click=${this.edit}>✎<span class="d-only">&nbsp;編輯</span></button>
              ${s.type
                ? html`<button class="btn ${m ? "primary" : ""}" @click=${() => (this.manage = !m)}>
                    ${m ? html`✓<span class="d-only">&nbsp;完成管理</span>` : html`☰<span class="d-only">&nbsp;管理</span>`}
                  </button>`
                : ""}
            </div>
            <dl class="kv">
              ${s.authors.length ? html`<dt>作者</dt><dd>${s.authors.map((a) => html`<span class="chip">${a}</span>`)}</dd>` : ""}
              ${s.tags.length ? html`<dt>標籤</dt><dd>${s.tags.map((t) => html`<span class="chip">${t}</span>`)}</dd>` : ""}
              <dt>狀態</dt>
              <dd>
                <span class="badge ${s.status}">${s.status === "completed" ? "完結" : "連載"}</span>
                <span class="badge kind">${kindLabel}</span>
                <span class="muted">${s.books.length} 本・${units} ${unitsLabel}</span>
              </dd>
              ${(s.type === "comic" || s.type === "mixed") && m
                ? html`<dt>瀏覽</dt>
                    <dd>
                      <div class="seg">
                        ${(["single", "webtoon"] as const).map(
                          (v) => html`<button class=${s.viewMode === v ? "on" : ""} @click=${() => this.setView({ viewMode: s.viewMode === v ? "" : v })}>
                            ${v === "single" ? "單頁" : "條漫"}</button>`,
                        )}
                      </div>
                      <div class="seg">
                        ${(["ltr", "rtl"] as const).map(
                          (v) => html`<button class=${s.direction === v ? "on" : ""} @click=${() => this.setView({ direction: s.direction === v ? "" : v })}>
                            ${v === "ltr" ? "左→右" : "右→左"}</button>`,
                        )}
                      </div>
                    </dd>`
                : ""}
              ${this.renderFollows(s)}
            </dl>
            ${s.summary
              ? html`<p class="summary" @click=${(e: Event) => (e.currentTarget as HTMLElement).classList.toggle("open")}>${s.summary}</p>`
              : ""}
            ${this.renderActions(s)}
          </div>
        </div>
        ${m
          ? html`<div class="manage-bar">
              <b>管理模式</b>
              <button class="btn sm" @click=${this.addBook}>＋ 新增本</button>
              <span class="muted d-only" style="font-size:12px">拖曳 ⠿ 調整順序，可拖到其他本</span>
              <div class="grow"></div>
              <button class="btn sm danger" @click=${this.deleteSeries}>刪除系列</button>
            </div>`
          : ""}
        ${!s.type ? html`<div class="empty">這個資料夾裡還沒有內容。</div>` : ""}
        ${s.type && !s.books.length && s.follows[0]
          ? html`<div class="empty">還沒有下載任何章節。到 <a class="link" href=${href("remote", s.follows[0].source, "series", s.follows[0].id)}>線上作品頁</a> 挑選章節下載後，該卷就會出現在這裡。</div>`
          : ""}
        ${keyed(this.gen, html`<div class="books">${s.books.map((b) => this.renderBook(s, b))}</div>`)}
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
