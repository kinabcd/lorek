import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { Catalog, RemoteInfo, RemoteItem, UpdateMode } from "../api.ts";
import { href } from "../router.ts";
import { theme } from "../styles.ts";
import "./cover.ts";

type Where = "library" | "search";

// what was chosen last time: the source, and the catalog of each source,
// shared with the explore page
const lastSource = "lorek.picker.source";
const lastCatalog = "lorek.explore.catalog";

// norm reduces a name to what counts when comparing it with another.
export const norm = (s: string) => s.toLowerCase().replace(/[\s\p{P}\p{S}]/gu, "");

// The online series picked: its source and ID, and the book its link named,
// or "".
export interface RemotePick {
  rid: string;
  id: string;
  book: string;
  item: RemoteItem;
  // the default update mode of the source
  update: UpdateMode;
}

// The part of a dialog that picks a series of an online source, by its
// link or by searching. onPick receives it, or null when none is picked any
// more.
@customElement("lorek-remote-picker")
export class LorekRemotePicker extends LitElement {
  // the name searched for at first
  @property() accessor text = "";
  // where the link is copied
  @property() accessor pasteHint = "";
  // what the list says of a series after its authors
  @property({ attribute: false }) accessor note: (it: RemoteItem, rid: string) => string = () => "";
  @property({ attribute: false }) accessor onPick: (p: RemotePick | null) => void = () => {};

  @state() accessor remotes: RemoteInfo[] | null = null;
  @state() accessor rid = "";
  @state() accessor where: Where = "search";
  @state() accessor catalogs: Catalog[] = [];
  @state() accessor catalog = "";
  @state() accessor items: RemoteItem[] | null = null;
  @state() accessor loading = false;
  @state() accessor picked = "";
  @state() accessor error = "";
  @state() accessor pasted = "";

  // the whole library of the chosen source, filtered here
  private library: RemoteItem[] = [];
  // counts the lists asked for, so that a late one is dropped
  private asked = 0;

  static override styles = [
    theme,
    css`
      :host {
        display: grid;
        gap: 14px;
        grid-template-columns: minmax(0, 1fr);
      }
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
      .row {
        display: flex;
        border-bottom: 1px solid var(--c-divider);
      }
      .row:last-child {
        border-bottom: 0;
      }
      .row:hover {
        background: var(--c-hover);
      }
      .row.on {
        background: var(--c-raised);
        box-shadow: inset 3px 0 0 var(--c-accent);
      }
      .open {
        flex: none;
        display: grid;
        place-items: center;
        width: 48px;
        color: var(--c-muted);
        font-size: 16px;
        text-decoration: none;
      }
      .open:hover,
      .open:focus-visible {
        color: var(--c-accent);
      }
      .item {
        flex: 1;
        min-width: 0;
        display: grid;
        grid-template-columns: 40px minmax(0, 1fr);
        gap: 10px;
        align-items: center;
        padding: 6px 10px;
        border: 0;
        background: none;
        color: inherit;
        font: inherit;
        text-align: left;
        cursor: pointer;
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
      .or {
        font-size: 12px;
        color: var(--c-muted);
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    api.listRemotes().then(
      (r) => {
        this.remotes = r;
        const last = localStorage.getItem(lastSource);
        const first = r.find((x) => x.id === last) ?? r[0];
        if (first) this.setRemote(first.id);
      },
      (e) => (this.error = e instanceof Error ? e.message : String(e)),
    );
  }

  private pick(item: RemoteItem | null, book = "") {
    this.picked = item?.id ?? "";
    const update = this.remotes?.find((r) => r.id === this.rid)?.update ?? "download";
    this.onPick(item && { rid: this.rid, id: item.id, book, item, update });
  }

  // setRemote changes the source, and lists what it has unless list is
  // false.
  private async setRemote(rid: string, list = true) {
    this.rid = rid;
    localStorage.setItem(lastSource, rid);
    this.asked++;
    this.library = [];
    this.catalogs = [];
    this.catalog = "";
    this.items = null;
    this.error = "";
    this.loading = list;
    this.pick(null);
    try {
      const c = await api.remoteCatalogs(rid);
      if (rid !== this.rid) return;
      this.catalogs = c.catalogs;
      const last = localStorage.getItem(`${lastCatalog}.${rid}`);
      this.catalog = (c.catalogs.find((x) => x.id === last) ?? c.catalogs[0])?.id ?? "";
    } catch (e) {
      if (rid !== this.rid || !list) return;
      this.error = e instanceof Error ? e.message : String(e);
      this.loading = false;
      return;
    }
    if (list) this.find();
  }

  private setCatalog = (e: Event) => {
    this.catalog = (e.target as HTMLSelectElement).value;
    localStorage.setItem(`${lastCatalog}.${this.rid}`, this.catalog);
    this.find();
  };

  private async find(e?: Event) {
    e?.preventDefault();
    const rid = this.rid;
    if (!rid) return;
    const n = ++this.asked;
    this.error = "";
    this.loading = true;
    this.items = null;
    this.pick(null);
    try {
      let items: RemoteItem[] = [];
      if (this.where === "library") {
        const all = this.library.length ? this.library : (await api.remoteBrowse(rid, { mode: "library" })).items;
        if (n !== this.asked) return;
        this.library = all;
        const q = norm(this.text);
        items = q ? all.filter((x) => norm(x.name).includes(q) || q.includes(norm(x.name))) : all;
      } else if (this.catalog && this.text.trim()) {
        items = (await api.remoteBrowse(rid, { mode: "search", catalog: this.catalog, q: this.text.trim() })).items;
      }
      if (n === this.asked) this.items = items;
    } catch (err) {
      if (n === this.asked) this.error = err instanceof Error ? err.message : String(err);
    } finally {
      if (n === this.asked) this.loading = false;
    }
  }

  // usePasted picks the series named by the text copied from its online
  // page.
  private async usePasted(e: Event) {
    e.preventDefault();
    this.error = "";
    const l = api.parseRemoteLink(this.pasted);
    if (!l) {
      this.error = `看不懂這串文字，請到${this.pasteHint}複製。`;
      return;
    }
    if (!this.remotes?.some((r) => r.id === l.rid)) {
      this.error = `找不到來源「${l.rid}」，可能已從探索頁移除。`;
      return;
    }
    if (l.rid !== this.rid) await this.setRemote(l.rid, false);
    const n = ++this.asked;
    this.loading = true;
    this.items = null;
    this.pick(null);
    try {
      const d = await api.remoteSeries(l.rid, l.sid);
      if (n !== this.asked) return;
      const it: RemoteItem = {
        id: d.id, type: d.type, name: d.name, authors: d.authors, tags: d.tags, status: d.status,
        inLibrary: false, categories: [], local: d.local ?? "",
      };
      this.items = [it];
      this.pick(it, l.book);
    } catch (err) {
      if (n === this.asked) this.error = err instanceof Error ? err.message : String(err);
    } finally {
      if (n === this.asked) this.loading = false;
    }
  }

  private renderList() {
    if (this.loading) return html`<div class="empty">載入中…（搜尋來源網站可能要等一下）</div>`;
    const items = this.items;
    if (!items) return "";
    if (!items.length) {
      let msg = "找不到，換個關鍵字或改到「來源」找找看";
      if (this.where === "search") {
        msg = !this.catalog ? "這個來源沒有可搜尋的目錄" : this.text.trim() ? "找不到，換個關鍵字或目錄找找看" : "輸入關鍵字搜尋";
      }
      return html`<div class="empty">${msg}</div>`;
    }
    return html`<div class="list">
      ${items.slice(0, 100).map(
        (it) => html`<div class="row ${this.picked === it.id ? "on" : ""}">
          <button class="item" @click=${() => this.pick(it)}>
            <lorek-cover .name=${it.name} .src=${api.remoteCoverURL(this.rid, it.id)}></lorek-cover>
            <span><b>${it.name}</b><small>${[it.authors.join("、"), this.note(it, this.rid)].filter(Boolean).join("・")}</small></span>
          </button>
          <a class="open" href=${href("remote", this.rid, "series", it.id)} target="_blank" rel="noopener" title="在新分頁開啟線上作品頁" aria-label=${`在新分頁開啟「${it.name}」`}>↗</a>
        </div>`,
      )}
    </div>`;
  }

  override render() {
    const remotes = this.remotes;
    const error = this.error ? html`<div class="error">${this.error}</div>` : "";
    if (!remotes) return error;
    if (!remotes.length) return html`<div class="empty">還沒有線上來源，請先到「探索」新增來源。</div>`;
    return html`<form @submit=${this.usePasted}>
        <input class="input" placeholder=${`貼上連結（${this.pasteHint}）`} .value=${this.pasted}
          @input=${(e: Event) => (this.pasted = (e.target as HTMLInputElement).value)} />
        <button class="btn" ?disabled=${!this.pasted.trim()}>使用</button>
      </form>
      <div class="or">或在來源中搜尋</div>
      <div class="bar">
        <select class="input" .value=${this.rid} @change=${(e: Event) => this.setRemote((e.target as HTMLSelectElement).value)}>
          ${remotes.map((r) => html`<option value=${r.id} ?selected=${r.id === this.rid}>${r.name}</option>`)}
        </select>
        <div class="seg">
          <button class=${this.where === "search" ? "on" : ""} @click=${() => ((this.where = "search"), this.find())}>來源</button>
          <button class=${this.where === "library" ? "on" : ""} @click=${() => ((this.where = "library"), this.find())}>書庫</button>
        </div>
        ${this.where === "search"
          ? html`<select class="input" @change=${this.setCatalog}>
              ${this.catalogs.map((c) => html`<option value=${c.id} ?selected=${c.id === this.catalog}>${c.name}${c.nsfw ? " 🔞" : ""}</option>`)}
            </select>`
          : ""}
      </div>
      <form @submit=${this.find}>
        <input class="input" type="search" placeholder="作品名稱" .value=${this.text} @input=${(e: Event) => (this.text = (e.target as HTMLInputElement).value)} />
        <button class="btn">搜尋</button>
      </form>
      ${this.renderList()} ${error}`;
  }
}
