import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { Book, RelinkResult, RemoteItem, Series, UpdateMode } from "../api.ts";
import { theme } from "../styles.ts";
import "./dialog.ts";
import { norm, type RemotePick } from "./remote-picker.ts";
import { updateModeField } from "./update-mode.ts";

// The dialog that links a book of a bookshelf comic, not linked yet, to a
// series of an online source (spec §8.6); to switch sources the book is
// unlinked first. onDone receives the result, or null when cancelled.
@customElement("lorek-relink")
export class LorekRelink extends LitElement {
  @property({ attribute: false }) accessor series!: Series;
  @property({ attribute: false }) accessor book!: Book;
  @property({ attribute: false }) accessor onDone: (r: RelinkResult | null) => void = () => {};

  @state() accessor picked: RemotePick | null = null;
  @state() accessor preview: RelinkResult | null = null;
  // the update mode chosen, or else that of the source
  @state() accessor mode: UpdateMode | null = null;
  @state() accessor busy = false;
  @state() accessor error = "";
  // the books of the picked series when it has several, and the one chosen
  @state() accessor books: { id: string; title: string }[] = [];
  @state() accessor rbook = "";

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
      .preview {
        padding: 10px 12px;
        border-radius: 8px;
        background: var(--c-raised);
        font-size: 13px;
        display: grid;
        gap: 4px;
      }
      .preview .warn {
        color: var(--c-warn);
      }
    `,
  ];

  private pick = async (it: RemotePick | null) => {
    this.picked = it;
    this.preview = null;
    this.books = [];
    this.rbook = "";
    this.error = "";
    this.busy = !!it;
    if (!it) return;
    try {
      const d = await api.remoteSeries(it.rid, it.id);
      if (this.picked !== it) return;
      if (d.books.length > 1) {
        this.books = d.books;
        // the book pasted, or one titled like this book
        this.rbook =
          d.books.find((b) => b.id === it.book)?.id ??
          d.books.find((b) => norm(b.title) === norm(this.book.title))?.id ??
          d.books[0]!.id;
      }
      await this.check(it);
    } catch (e) {
      if (this.picked !== it) return;
      this.error = e instanceof Error ? e.message : String(e);
      this.busy = false;
    }
  };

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
  private async check(it: RemotePick) {
    const book = this.rbook;
    const current = () => this.picked === it && this.rbook === book;
    try {
      const r = await api.relinkBook(this.series.id, this.book.id, it.rid, it.id, book, undefined, true);
      if (current()) this.preview = r;
    } catch (e) {
      if (current()) this.error = e instanceof Error ? e.message : String(e);
    } finally {
      if (current()) this.busy = false;
    }
  }

  private async apply() {
    if (!this.picked) return;
    this.busy = true;
    this.error = "";
    try {
      this.onDone(await api.relinkBook(this.series.id, this.book.id, this.picked.rid, this.picked.id, this.rbook, this.mode ?? this.picked.update));
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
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
      <div class="hint">自動下載只會下載這次之後上游新增的章節。</div>
    </div>`;
  }

  override render() {
    const what = this.series.books.length > 1 || this.book.id !== "-" ? `「${this.book.title}」` : "";
    return html`<lorek-dialog wide heading=${`${what}新增來源`} .onClose=${() => this.onDone(null)}>
      <lorek-remote-picker .text=${this.series.name} .onPick=${this.pick}
        pasteHint="線上作品頁「加入書架」→「連結到書架上既有的一本」"
        .note=${(it: RemoteItem) => (it.local ? "已連結到書架上的其他本" : "")}></lorek-remote-picker>
      ${this.renderBooks()} ${this.renderPreview()}
      ${this.preview && this.picked ? updateModeField(this.mode ?? this.picked.update, (m) => (this.mode = m)) : ""}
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
