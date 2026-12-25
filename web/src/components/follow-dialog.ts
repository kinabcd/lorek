import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { RemoteItem, RemoteSeries, Series, UpdateMode } from "../api.ts";
import { theme } from "../styles.ts";
import "./dialog.ts";
import type { RemotePick } from "./remote-picker.ts";
import "./remote-picker.ts";
import { updateModeField } from "./update-mode.ts";

// The dialog that makes a bookshelf series follow one more online series,
// for the books it adds, and add some of the books it has. onDone receives the series, or null when
// cancelled.
@customElement("lorek-follow")
export class LorekFollow extends LitElement {
  @property({ attribute: false }) accessor series!: Series;
  @property({ attribute: false }) accessor onDone: (s: Series | null) => void = () => {};

  @state() accessor picked: RemotePick | null = null;
  // the update mode chosen, or else that of the source
  @state() accessor mode: UpdateMode | null = null;
  // the online series picked, once read, and its books to add
  @state() accessor detail: RemoteSeries | null = null;
  @state() accessor detailError = "";
  @state() accessor books: ReadonlySet<string> = new Set();
  @state() accessor busy = false;
  @state() accessor error = "";

  static override styles = [
    theme,
    css`
      .hint {
        font-size: 12px;
        color: var(--c-muted);
        line-height: 1.6;
      }
      .books {
        display: grid;
        gap: 6px;
      }
      .books .head {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 10px;
        font-size: 13px;
      }
      .books .list {
        max-height: 190px;
        overflow-y: auto;
        border: 1px solid var(--c-border);
        border-radius: 8px;
      }
      .books .list label {
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 8px 10px;
        border-bottom: 1px solid var(--c-divider);
        cursor: pointer;
      }
      .books .list label:last-child {
        border-bottom: 0;
      }
      .books .list label:hover {
        background: var(--c-hover);
      }
      .books .list label.there {
        color: var(--c-muted);
        background: none;
        cursor: default;
      }
      .books .list span {
        flex: 1;
        min-width: 0;
        overflow-wrap: anywhere;
      }
      .books small {
        flex: none;
        color: var(--c-muted);
      }
    `,
  ];

  // taken says why an online series cannot be followed, or "".
  private taken = (it: RemoteItem, rid: string): string => {
    if (this.series.follows.some((f) => f.source === rid && f.id === it.id)) return "已追蹤";
    return it.local && it.local !== this.series.id ? "已連結到書架上的其他系列" : "";
  };

  private pick = (p: RemotePick | null) => {
    this.picked = p;
    this.error = "";
    this.detail = null;
    this.detailError = "";
    this.books = new Set();
    if (p && !this.taken(p.item, p.rid)) this.loadBooks(p);
  };

  private async loadBooks(p: RemotePick) {
    try {
      const d = await api.remoteSeries(p.rid, p.id);
      if (this.picked !== p) return;
      this.detail = d;
      // the book whose link was pasted
      if (d.books.some((b) => b.id === p.book && !b.local)) this.books = new Set([p.book]);
    } catch (e) {
      if (this.picked === p) this.detailError = e instanceof Error ? e.message : String(e);
    }
  }

  private toggle(id: string, on: boolean) {
    const next = new Set(this.books);
    if (on) next.add(id);
    else next.delete(id);
    this.books = next;
  }

  private get word(): string {
    return this.detail?.type === "novel" ? "卷" : "本";
  }

  // renderBooks lists the books the online series has now, to tick those
  // to add. Those already on the bookshelf cannot be.
  private renderBooks() {
    const d = this.detail;
    if (this.detailError) return html`<div class="error">讀不到這部作品有哪些本：${this.detailError}</div>`;
    if (!d) return html`<div class="hint">正在讀取這部作品有哪些本…</div>`;
    if (!d.books.length) return "";
    const w = this.word;
    const free = d.books.filter((b) => !b.local);
    const all = free.length > 0 && free.every((b) => this.books.has(b.id));
    return html`<div class="books">
      <div class="head">
        <span>要一起加入的${w}${this.books.size ? `（已選 ${this.books.size} / ${free.length}）` : ""}</span>
        ${free.length > 1
          ? html`<button type="button" class="btn ghost sm" @click=${() => (this.books = new Set(all ? [] : free.map((b) => b.id)))}>${all ? "全部取消" : "全選"}</button>`
          : ""}
      </div>
      <div class="list">
        ${d.books.map(
          (b) => html`<label class=${b.local ? "there" : ""}>
            <input type="checkbox" .checked=${!!b.local || this.books.has(b.id)} ?disabled=${!!b.local}
              @change=${(e: Event) => this.toggle(b.id, (e.target as HTMLInputElement).checked)} />
            <span>${d.books.length > 1 && b.title ? b.title : d.name}</span>
            <small>${b.local ? "已在書架・" : ""}${d.chapters.filter((c) => c.book === b.id).length} 章</small>
          </label>`,
        )}
      </div>
      <div class="hint">勾選的${w}會建立到這個系列，現有章節先不下載，可以線上閱讀。</div>
    </div>`;
  }

  private async apply() {
    const p = this.picked;
    if (!p) return;
    this.busy = true;
    this.error = "";
    try {
      this.onDone(await api.addFollow(this.series.id, { source: p.rid, id: p.id, update: this.mode ?? p.update, books: [...this.books] }));
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  override render() {
    const p = this.picked;
    const taken = p ? this.taken(p.item, p.rid) : "";
    return html`<lorek-dialog wide heading="新增追蹤" .onClose=${() => this.onDone(null)}>
      <lorek-remote-picker .text=${this.series.name} .onPick=${this.pick} .note=${this.taken}
        pasteHint="線上作品頁標題旁的「🔗 複製連結」"></lorek-remote-picker>
      ${p && !taken
        ? html`${this.renderBooks()} ${updateModeField(this.mode ?? p.update, (m) => (this.mode = m))}
            <div class="hint">「追更」與「自動下載」都會把那部作品之後新增的卷或本建立到這個系列。</div>`
        : ""}
      ${p && taken ? html`<div class="error">「${p.item.name}」${taken}。</div>` : ""}
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${!p || !!taken || this.busy} @click=${this.apply}>${this.busy ? "新增中…" : this.books.size ? `追蹤並加入 ${this.books.size} ${this.word}` : "追蹤"}</button>
    </lorek-dialog>`;
  }
}

// openFollow shows the dialog for series s.
export function openFollow(s: Series): Promise<Series | null> {
  return new Promise((resolve) => {
    const d = document.createElement("lorek-follow") as LorekFollow;
    d.series = s;
    d.onDone = (r) => {
      d.remove();
      resolve(r);
    };
    document.body.append(d);
  });
}
