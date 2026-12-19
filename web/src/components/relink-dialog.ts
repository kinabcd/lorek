import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { Book, Catalog, RelinkResult, RemoteInfo, RemoteItem, Series } from "../api.ts";
import { theme } from "../styles.ts";
import "./cover.ts";
import "./dialog.ts";

type Where = "library" | "search";

const norm = (s: string) => s.toLowerCase().replace(/[\s\p{P}\p{S}]/gu, "");

// The dialog that links a book of a bookshelf comic, not linked yet, to a
// series of an online source (spec §8.6); to switch sources the book is
// unlinked first. onDone receives the
// result, or null when cancelled.
@customElement("lorek-relink")
export class LorekRelink extends LitElement {
  @property({ attribute: false }) accessor series!: Series;
  @property({ attribute: false }) accessor book!: Book;
  @property({ attribute: false }) accessor onDone: (r: RelinkResult | null) => void = () => {};

  @state() accessor remotes: RemoteInfo[] | null = null;
  @state() accessor rid = "";
  @state() accessor where: Where = "library";
  @state() accessor catalogs: Catalog[] = [];
  @state() accessor catalog = "";
  @state() accessor text = "";
  @state() accessor items: RemoteItem[] | null = null;
  @state() accessor loading = false;
  @state() accessor picked: RemoteItem | null = null;
  @state() accessor preview: RelinkResult | null = null;
  @state() accessor busy = false;
  @state() accessor error = "";
  @state() accessor pasted = "";
  // the books of the picked series when it has several, and the one chosen
  @state() accessor books: { id: string; title: string }[] = [];
  @state() accessor rbook = "";

  // the whole library of the chosen source, filtered here
  private library: RemoteItem[] = [];

  static override styles = [
    theme,
    css`
      .bar {
        display: flex;
        flex-wrap: wrap;
        gap: 8px;
        align-items: center;
      }
      .bar select {
        max-width: 220px;
      }
      form {
        display: flex;
        gap: 8px;
      }
      form input {
        flex: 1;
        min-width: 0;
      }
      .list {
        display: grid;
        max-height: 46vh;
        overflow-y: auto;
        border: 1px solid var(--c-border);
        border-radius: 8px;
      }
      .item {
        display: grid;
        grid-template-columns: 40px minmax(0, 1fr);
        gap: 10px;
        align-items: center;
        padding: 6px 10px;
        border: 0;
        border-bottom: 1px solid var(--c-divider);
        background: none;
        color: inherit;
        font: inherit;
        text-align: left;
        cursor: pointer;
      }
      .item:last-child {
        border-bottom: 0;
      }
      .item:hover {
        background: var(--c-hover);
      }
      .item.on {
        background: var(--c-raised);
        box-shadow: inset 3px 0 0 var(--c-accent);
      }
      .item lorek-cover {
        width: 40px;
        --cover-font: 9px;
      }
      .item b {
        display: block;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .item small {
        color: var(--c-muted);
      }
      .empty {
        padding: 18px;
        text-align: center;
        color: var(--c-muted);
        font-size: 13px;
      }
      .preview {
        padding: 10px 12px;
        border-radius: 8px;
        background: var(--c-raised);
        font-size: 13px;
        display: grid;
        gap: 4px;
      }
      .or {
        font-size: 12px;
        color: var(--c-muted);
      }
      .preview .warn {
        color: var(--c-warn);
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    this.text = this.series.name;
    api.listRemotes().then(
      (r) => {
        this.remotes = r;
        if (r[0]) this.setRemote(r[0].id);
      },
      (e) => (this.error = e instanceof Error ? e.message : String(e)),
    );
  }

  private async setRemote(rid: string) {
    this.rid = rid;
    this.library = [];
    this.catalogs = [];
    this.catalog = "";
    this.pick(null);
    try {
      const c = await api.remoteCatalogs(rid);
      if (rid !== this.rid) return;
      this.catalogs = c.catalogs;
      this.catalog = localStorage.getItem(`lorek.explore.catalog.${rid}`) ?? c.catalogs[0]?.id ?? "";
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
    this.find();
  }

  private async find(e?: Event) {
    e?.preventDefault();
    const rid = this.rid;
    if (!rid) return;
    this.error = "";
    this.loading = true;
    this.items = null;
    try {
      if (this.where === "library") {
        if (!this.library.length) this.library = (await api.remoteBrowse(rid, { mode: "library" })).items;
        const q = norm(this.text);
        this.items = q ? this.library.filter((x) => norm(x.name).includes(q) || q.includes(norm(x.name))) : this.library;
      } else if (this.catalog && this.text.trim()) {
        this.items = (await api.remoteBrowse(rid, { mode: "search", catalog: this.catalog, q: this.text.trim() })).items;
      } else {
        this.items = [];
      }
    } catch (err) {
      this.error = err instanceof Error ? err.message : String(err);
    } finally {
      if (rid === this.rid) this.loading = false;
    }
  }

  // usePasted links to the series named by the text copied from its online
  // page ("加入書架" → "連結到書架上既有的一本").
  private async usePasted(e: Event) {
    e.preventDefault();
    this.error = "";
    const l = api.parseRemoteLink(this.pasted);
    if (!l) {
      this.error = "看不懂這串文字，請到線上作品頁按「加入書架」→「連結到書架上既有的一本」複製。";
      return;
    }
    if (!this.remotes?.some((r) => r.id === l.rid)) {
      this.error = `找不到來源「${l.rid}」，可能已從探索頁移除。`;
      return;
    }
    if (l.rid !== this.rid) await this.setRemote(l.rid);
    this.busy = true;
    try {
      const d = await api.remoteSeries(l.rid, l.sid);
      const it: RemoteItem = {
        id: d.id, type: "comic", name: d.name, authors: d.authors, tags: d.tags, status: d.status,
        inLibrary: false, categories: [], local: d.local ?? "",
      };
      this.items = [it];
      await this.pick(it, l.book);
    } catch (err) {
      this.error = err instanceof Error ? err.message : String(err);
      this.busy = false;
    }
  }

  private async pick(it: RemoteItem | null, book = "") {
    this.picked = it;
    this.preview = null;
    this.books = [];
    this.rbook = "";
    if (!it) return;
    this.busy = true;
    this.error = "";
    try {
      const d = await api.remoteSeries(this.rid, it.id);
      if (this.picked !== it) return;
      if (d.books.length > 1) {
        this.books = d.books;
        // the book pasted, or one titled like this book
        this.rbook =
          d.books.find((b) => b.id === book)?.id ??
          d.books.find((b) => norm(b.title) === norm(this.book.title))?.id ??
          d.books[0]!.id;
      }
      await this.check(it);
    } catch (e) {
      if (this.picked === it) this.error = e instanceof Error ? e.message : String(e);
      this.busy = false;
    }
  }

  private async setBook(id: string) {
    this.rbook = id;
    this.preview = null;
    if (!this.picked) return;
    this.busy = true;
    this.error = "";
    try {
      await this.check(this.picked);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
      this.busy = false;
    }
  }

  // check previews linking to the picked series, and its chosen book.
  private async check(it: RemoteItem) {
    const book = this.rbook;
    try {
      const r = await api.relinkBook(this.series.id, this.book.id, this.rid, it.id, book, true);
      if (this.picked === it && this.rbook === book) this.preview = r;
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private async apply() {
    if (!this.picked) return;
    this.busy = true;
    this.error = "";
    try {
      this.onDone(await api.relinkBook(this.series.id, this.book.id, this.rid, this.picked.id, this.rbook));
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private renderList() {
    if (this.loading) return html`<div class="empty">載入中…（搜尋來源網站可能要等一下）</div>`;
    const items = this.items;
    if (!items) return "";
    if (!items.length) {
      return html`<div class="empty">${this.where === "search" && !this.catalog ? "這個來源沒有可搜尋的目錄" : "找不到，換個關鍵字或改到「搜尋來源」找找看"}</div>`;
    }
    return html`<div class="list">
      ${items.slice(0, 100).map(
        (it) => html`<button class="item ${this.picked?.id === it.id ? "on" : ""}" @click=${() => this.pick(it)}>
          <lorek-cover .name=${it.name} .src=${api.remoteCoverURL(this.rid, it.id)}></lorek-cover>
          <span><b>${it.name}</b><small>${it.authors.join("、")}${it.local ? "・已連結到書架上的其他本" : ""}</small></span>
        </button>`,
      )}
    </div>`;
  }

  private renderBooks() {
    if (this.books.length < 2) return "";
    return html`<label class="bar">
      這部線上漫畫有 ${this.books.length} 本，連結到
      <select class="input" .value=${this.rbook} @change=${(e: Event) => this.setBook((e.target as HTMLSelectElement).value)}>
        ${this.books.map((b) => html`<option value=${b.id} ?selected=${b.id === this.rbook}>${b.title}</option>`)}
      </select>
    </label>`;
  }

  private renderPreview() {
    const p = this.preview;
    if (!p) return this.picked && this.busy ? html`<div class="preview">正在比對章節…</div>` : "";
    return html`<div class="preview">
      <div>上游有 <b>${p.chapters}</b> 章，這一本的 ${p.local} 章中有 <b>${p.matched}</b> 章對應得上。</div>
      ${p.missing ? html`<div>上游有 ${p.missing} 章不在書架上：不會被當成新章節，需要的話可到線上頁面手動下載。</div>` : ""}
      ${p.unmatched.length
        ? html`<div class="warn">對不上的本地章節：${p.unmatched.slice(0, 8).join("、")}${p.unmatched.length > 8 ? ` 等 ${p.unmatched.length} 章` : ""}</div>`
        : ""}
      <div class="hint">之後自動更新只會下載這次之後上游新增的章節。</div>
    </div>`;
  }

  override render() {
    const remotes = this.remotes;
    const what = this.series.books.length > 1 || this.book.id !== "-" ? `「${this.book.title}」` : "";
    return html`<lorek-dialog wide heading=${`${what}新增來源`} .onClose=${() => this.onDone(null)}>
      ${remotes && !remotes.length ? html`<div class="empty">還沒有線上來源，請先到「探索」新增來源。</div>` : ""}
      ${remotes?.length
        ? html`<form @submit=${this.usePasted}>
              <input class="input" placeholder="貼上連結（線上作品頁「加入書架」→「連結到書架上既有的一本」）" .value=${this.pasted}
                @input=${(e: Event) => (this.pasted = (e.target as HTMLInputElement).value)} />
              <button class="btn" ?disabled=${!this.pasted.trim()}>使用</button>
            </form>
            <div class="or">或在來源中搜尋</div>
            <div class="bar">
              <select class="input" .value=${this.rid} @change=${(e: Event) => this.setRemote((e.target as HTMLSelectElement).value)}>
                ${remotes.map((r) => html`<option value=${r.id} ?selected=${r.id === this.rid}>${r.name}</option>`)}
              </select>
              <div class="seg">
                <button class=${this.where === "library" ? "on" : ""} @click=${() => ((this.where = "library"), this.find())}>伺服器書庫</button>
                <button class=${this.where === "search" ? "on" : ""} @click=${() => ((this.where = "search"), this.find())}>搜尋來源</button>
              </div>
              ${this.where === "search"
                ? html`<select class="input" @change=${(e: Event) => ((this.catalog = (e.target as HTMLSelectElement).value), this.find())}>
                    ${this.catalogs.map((c) => html`<option value=${c.id} ?selected=${c.id === this.catalog}>${c.name}</option>`)}
                  </select>`
                : ""}
            </div>
            <form @submit=${this.find}>
              <input class="input" type="search" placeholder="漫畫名稱" .value=${this.text} @input=${(e: Event) => (this.text = (e.target as HTMLInputElement).value)} />
              <button class="btn">搜尋</button>
            </form>
            ${this.renderList()} ${this.renderBooks()} ${this.renderPreview()}`
        : ""}
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${!this.preview || this.busy} @click=${this.apply}>連結</button>
    </lorek-dialog>`;
  }
}

// openRelink shows the dialog for a book of a bookshelf comic.
export function openRelink(series: Series, book: Book): Promise<RelinkResult | null> {
  return new Promise((resolve) => {
    const d = document.createElement("lorek-relink") as LorekRelink;
    d.series = series;
    d.book = book;
    d.onDone = (r) => {
      d.remove();
      resolve(r);
    };
    document.body.append(d);
  });
}
