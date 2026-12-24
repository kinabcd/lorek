import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { Kind, RemoteSeries, Series, UpdateMode } from "../api.ts";
import { theme } from "../styles.ts";
import "./dialog.ts";
import { updateModeField } from "./update-mode.ts";

// The form that adds a book to a bookshelf series: its type and name, or
// the link of one book of an online series, which the new book then
// follows. onDone receives the series, or null when cancelled.
@customElement("lorek-book-form")
export class LorekBookForm extends LitElement {
  @property({ attribute: false }) accessor series!: Series;
  @property({ attribute: false }) accessor onDone: (s: Series | null) => void = () => {};

  @state() accessor kind: Kind = "";
  @state() accessor name = "";
  @state() accessor link = "";
  // the online series the link names, and its book
  @state() accessor remote: { series: RemoteSeries; book: string } | null = null;
  // the update mode chosen for the linked book, or else that of the source
  @state() accessor mode: UpdateMode | null = null;
  @state() accessor looking = false;
  @state() accessor busy = false;
  @state() accessor error = "";

  private lookup = 0;

  static override styles = [
    theme,
    css`
      .field {
        display: grid;
        gap: 5px;
      }
      .field label {
        font-size: 12px;
        color: var(--c-muted);
      }
      .hint {
        font-size: 12px;
        color: var(--c-muted);
        line-height: 1.6;
      }
      .found {
        font-size: 13px;
        line-height: 1.6;
      }
      .seg button[disabled] {
        opacity: 0.5;
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    const t = this.series.type;
    this.kind = t === "novel" || t === "comic" ? t : "";
  }

  // remoteTitle is the name the book gets from the linked online book.
  private remoteTitle(): string {
    const r = this.remote;
    if (!r) return "";
    if (r.series.books.length > 1) return r.series.books.find((b) => b.id === r.book)?.title || r.series.name;
    return r.series.name;
  }

  private async setLink(text: string) {
    this.link = text;
    this.remote = null;
    this.error = "";
    const n = ++this.lookup;
    if (!text.trim()) return;
    const l = api.parseRemoteLink(text);
    if (!l) {
      this.error = "看不懂這串文字，請到線上作品頁，在那一本旁按「🔗 複製連結」。";
      return;
    }
    this.looking = true;
    try {
      const s = await api.remoteSeries(l.rid, l.sid);
      if (n !== this.lookup) return;
      const book = l.book || s.books[0]?.id || "-";
      if (!s.books.some((b) => b.id === book)) {
        this.error = "線上作品沒有這一本。";
      } else if (!l.book && s.books.length > 1) {
        const w = s.type === "novel" ? "卷" : "本";
        this.error = `這是整部作品的連結。追蹤新${w}請用「追蹤」的「＋ 新增追蹤」；這裡請貼某一${w}旁的「🔗 複製連結」。`;
      } else {
        this.remote = { series: s, book };
        this.kind = s.type;
      }
    } catch (e) {
      if (n === this.lookup) this.error = e instanceof Error ? e.message : String(e);
    } finally {
      if (n === this.lookup) this.looking = false;
    }
  }

  private async save(e?: Event) {
    e?.preventDefault();
    const name = this.name.trim();
    const r = this.remote;
    if (this.link.trim() && !r) {
      this.error ||= "還在讀取連結…";
      return;
    }
    if (!r && !name) {
      this.error = "請輸入名稱";
      return;
    }
    if (!r && !this.kind) {
      this.error = "請選擇類型";
      return;
    }
    this.busy = true;
    this.error = "";
    try {
      const s = r
        ? await api.createBook(this.series.id, name, "", { source: r.series.source.id, id: r.series.id, book: r.book, update: this.mode ?? r.series.source.update })
        : await api.createBook(this.series.id, name, this.kind);
      this.onDone(s);
    } catch (err) {
      this.error = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  override render() {
    const r = this.remote;
    const linked = !!r;
    const kinds: [Kind, string][] = [
      ["novel", "小說"],
      ["comic", "漫畫"],
    ];
    const mixing = this.kind && this.series.type && this.series.type !== "mixed" && this.series.type !== this.kind;
    return html`<lorek-dialog heading="新增本" .onClose=${() => this.onDone(null)}>
      <form @submit=${this.save} style="display:grid;gap:14px">
        <div class="field">
          <label>類型</label>
          <div class="seg">
            ${kinds.map(
              ([k, l]) => html`<button type="button" class=${this.kind === k ? "on" : ""} ?disabled=${linked} @click=${() => (this.kind = k)}>${l}</button>`,
            )}
          </div>
          ${mixing ? html`<div class="hint">加入這一本後，這個系列會同時有小說與漫畫。</div>` : ""}
        </div>
        <div class="field">
          <label>名稱</label>
          <input class="input" .value=${this.name} placeholder=${linked ? this.remoteTitle() : "例如「第一卷」"}
            @input=${(e: Event) => (this.name = (e.target as HTMLInputElement).value)} />
          ${linked ? html`<div class="hint">留空則使用線上的名稱。</div>` : ""}
        </div>
        <div class="field">
          <label>線上的本（選填）</label>
          <input class="input" .value=${this.link} placeholder="貼上線上作品頁某一本旁「🔗 複製連結」的文字"
            @input=${(e: Event) => this.setLink((e.target as HTMLInputElement).value)} />
          ${this.looking ? html`<div class="hint">讀取中…</div>` : ""}
          ${r
            ? html`<div class="found">
                追蹤：${r.series.source.name}「${r.series.name}」${r.series.books.length > 1 ? `的「${this.remoteTitle()}」` : ""}
                <div class="hint">現有的章節可在系列頁線上閱讀或下載。</div>
              </div>
              ${updateModeField(this.mode ?? r.series.source.update, (m) => (this.mode = m))}`
            : ""}
        </div>
        ${this.error ? html`<div class="error">${this.error}</div>` : ""}
        <button type="submit" hidden></button>
      </form>
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${this.busy || this.looking} @click=${() => this.save()}>${this.busy ? "新增中…" : "新增"}</button>
    </lorek-dialog>`;
  }
}

// openBookForm shows the form for adding a book to series s.
export function openBookForm(s: Series): Promise<Series | null> {
  return new Promise((resolve) => {
    const d = document.createElement("lorek-book-form") as LorekBookForm;
    d.series = s;
    d.onDone = (r) => {
      d.remove();
      resolve(r);
    };
    document.body.append(d);
  });
}
