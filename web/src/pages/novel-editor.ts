import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { unsafeHTML } from "lit/directives/unsafe-html.js";
import * as api from "../api.ts";
import { ApiError, type Series } from "../api.ts";
import { confirmDialog } from "../components/dialog.ts";
import { renderMarkdown } from "../markdown.ts";
import "../components/nav.ts";
import { href, replaceURL } from "../router.ts";
import { theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import { novelStyles } from "./novel-reader.ts";

interface Draft {
  text: string;
  title: string;
  etag: string;
  savedAt: number;
}

// The Markdown editor for one novel unit, with a preview.
@customElement("lorek-novel-editor")
export class LorekNovelEditor extends LitElement {
  @property() accessor sid = "";
  @property() accessor bid = "";
  @property() accessor uid = "";

  @state() accessor series: Series | null = null;
  @state() accessor text = "";
  @state() accessor unitTitle = "";
  @state() accessor preview = "";
  @state() accessor loaded = false;
  @state() accessor error = "";
  @state() accessor saving = false;
  @state() accessor tab: "edit" | "preview" = "edit";
  @state() accessor savedText = "";
  @state() accessor savedTitle = "";

  private etag = "";
  private previewTimer = 0;
  private draftTimer = 0;

  static override styles = [
    theme,
    novelStyles,
    css`
      :host {
        display: flex;
        flex-direction: column;
        height: 100dvh;
      }
      .reader-top {
        display: flex;
        align-items: center;
        gap: 8px;
        height: 48px;
        padding: 0 14px;
        padding-top: env(safe-area-inset-top);
        box-sizing: content-box;
        border-bottom: 1px solid var(--c-border);
        background: var(--c-surface);
        flex: none;
      }
      .title-input {
        font-size: 14px;
        font-weight: 600;
        border: 1px solid transparent;
        background: transparent;
        padding: 4px 6px;
        border-radius: 5px;
        min-width: 0;
        flex: 0 1 320px;
      }
      .title-input:hover,
      .title-input:focus {
        border-color: var(--c-border-strong);
        background: var(--c-input);
        outline: none;
      }
      .dirty {
        color: var(--c-warn);
        font-size: 12px;
        white-space: nowrap;
      }
      .toolbar {
        display: flex;
        gap: 4px;
        align-items: center;
        padding: 6px 14px;
        height: 44px;
        border-bottom: 1px solid var(--c-border);
        background: var(--c-surface);
        flex: none;
        overflow-x: auto;
      }
      .tb {
        all: unset;
        flex: none;
        width: 30px;
        height: 30px;
        display: grid;
        place-items: center;
        border-radius: 5px;
        cursor: pointer;
        color: var(--c-text-soft);
      }
      .tb:hover {
        background: var(--c-hover);
      }
      .sep {
        flex: none;
        width: 1px;
        height: 20px;
        background: var(--c-border);
        margin: 0 6px;
      }
      .editor {
        flex: 1;
        min-height: 0;
        display: grid;
        grid-template-columns: 1fr 1fr;
      }
      textarea {
        width: 100%;
        height: 100%;
        border: 0;
        border-right: 1px solid var(--c-border);
        resize: none;
        padding: 16px 20px;
        background: var(--c-input);
        font-family: var(--c-font-mono);
        font-size: 14px;
        line-height: 1.7;
        outline: 0;
      }
      .pv {
        overflow: auto;
      }
      .pv .novel {
        font-size: 16px;
        line-height: 1.8;
        max-width: 42em;
      }
      @media (max-width: 800px) {
        .editor {
          grid-template-columns: 1fr;
        }
        .editor.edit .pv,
        .editor.preview textarea {
          display: none;
        }
        textarea {
          border-right: 0;
          padding: 12px 14px;
        }
        .reader-top {
          padding: 0 6px;
          gap: 4px;
        }
      }
      @media (min-width: 801px) {
        .tabs {
          display: none !important;
        }
      }
    `,
  ];

  get dirty(): boolean {
    return this.loaded && (this.text !== this.savedText || this.unitTitle.trim() !== this.savedTitle);
  }

  private draftKey(): string {
    return `lorek.draft.${this.sid}/${this.bid}/${this.uid}`;
  }

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("beforeunload", this.onBeforeUnload);
    window.addEventListener("keydown", this.onKey);
    this.draftTimer = window.setInterval(() => this.saveDraft(), 5000);
  }

  override disconnectedCallback(): void {
    this.saveDraft();
    window.removeEventListener("beforeunload", this.onBeforeUnload);
    window.removeEventListener("keydown", this.onKey);
    clearInterval(this.draftTimer);
    clearTimeout(this.previewTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("sid") || changed.has("bid") || changed.has("uid")) this.load();
  }

  private async load() {
    this.loaded = false;
    this.error = "";
    try {
      const [a, s] = await Promise.all([api.getArticle(this.sid, this.bid, this.uid), api.getSeries(this.sid)]);
      this.series = s;
      this.etag = a.etag;
      this.text = this.savedText = a.markdown;
      this.unitTitle = this.savedTitle = a.title;
      this.preview = this.text;
      this.loaded = true;
      document.title = `編輯：${a.title}`;
      await this.offerDraft();
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private async offerDraft() {
    let d: Draft | null = null;
    try {
      d = JSON.parse(localStorage.getItem(this.draftKey()) ?? "null");
    } catch {
      // ignore
    }
    if (!d) return;
    if (d.text === this.text && d.title === this.unitTitle) {
      localStorage.removeItem(this.draftKey());
      return;
    }
    const when = new Date(d.savedAt).toLocaleString();
    const ok = await confirmDialog("還原未儲存的內容？", `找到 ${when} 未儲存的草稿${d.etag !== this.etag ? "（檔案之後已被修改過）" : ""}。要還原嗎？`, {
      ok: "還原",
    });
    if (ok) {
      this.text = d.text;
      this.unitTitle = d.title;
      this.preview = d.text;
    } else {
      localStorage.removeItem(this.draftKey());
    }
  }

  private saveDraft() {
    if (!this.dirty) return;
    const d: Draft = { text: this.text, title: this.unitTitle, etag: this.etag, savedAt: Date.now() };
    try {
      localStorage.setItem(this.draftKey(), JSON.stringify(d));
    } catch {
      // storage full
    }
  }

  private onBeforeUnload = (e: BeforeUnloadEvent) => {
    if (this.dirty) {
      this.saveDraft();
      e.preventDefault();
    }
  };

  private onKey = (e: KeyboardEvent) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      this.save();
    }
  };

  private onInput(e: Event) {
    this.text = (e.target as HTMLTextAreaElement).value;
    clearTimeout(this.previewTimer);
    this.previewTimer = window.setTimeout(() => (this.preview = this.text), 300);
  }

  private async save(force = false) {
    if (this.saving || !this.loaded) return;
    const title = this.unitTitle.trim();
    if (!title) {
      toast("標題不能空白", "error");
      return;
    }
    this.saving = true;
    try {
      if (this.text !== this.savedText || force) {
        this.etag = await api.saveArticle(this.sid, this.bid, this.uid, this.text, force ? "*" : this.etag);
        this.savedText = this.text;
      }
      if (title !== this.savedTitle) {
        const r = await api.moveUnit("novel", this.sid, this.bid, this.uid, title, this.bid);
        this.savedTitle = title;
        localStorage.removeItem(this.draftKey());
        this.saving = false;
        // The file name changed; continue editing under the new address.
        replaceURL(href("edit", "novel", this.sid, this.bid, r.unit));
        window.dispatchEvent(new HashChangeEvent("hashchange"));
        toast("已儲存");
        return;
      }
      localStorage.removeItem(this.draftKey());
      toast("已儲存");
    } catch (e) {
      if (e instanceof ApiError && e.status === 412) {
        this.saving = false;
        const ok = await confirmDialog("檔案已被修改", "這一篇在開啟編輯器後已在其他地方被修改。要用目前的內容覆寫嗎？\n（選「取消」可以先複製內容，再重新開啟編輯器。）", {
          ok: "覆寫",
          danger: true,
        });
        if (ok) await this.save(true);
        return;
      }
      showError(e);
    } finally {
      this.saving = false;
    }
  }

  // ---- toolbar ----

  private get area(): HTMLTextAreaElement {
    return this.renderRoot.querySelector("textarea")!;
  }

  private insert(text: string, selectFrom?: number, selectTo?: number) {
    const ta = this.area;
    ta.focus();
    const start = ta.selectionStart;
    // execCommand keeps the browser's undo history.
    if (!document.execCommand("insertText", false, text)) {
      ta.setRangeText(text, ta.selectionStart, ta.selectionEnd, "end");
      ta.dispatchEvent(new Event("input"));
    }
    if (selectFrom !== undefined) ta.setSelectionRange(start + selectFrom, start + (selectTo ?? selectFrom));
  }

  private wrap(mark: string, placeholder: string) {
    const ta = this.area;
    const sel = ta.value.slice(ta.selectionStart, ta.selectionEnd) || placeholder;
    this.insert(mark + sel + mark, mark.length, mark.length + sel.length);
  }

  private prefixLines(prefix: string) {
    const ta = this.area;
    const v = ta.value;
    const start = v.lastIndexOf("\n", ta.selectionStart - 1) + 1;
    let end = v.indexOf("\n", ta.selectionEnd);
    if (end < 0) end = v.length;
    ta.setSelectionRange(start, end);
    const lines = v.slice(start, end).split("\n").map((l) => (l.startsWith(prefix) ? l.slice(prefix.length) : prefix + l));
    this.insert(lines.join("\n"));
  }

  private hr() {
    const ta = this.area;
    const before = ta.value.slice(0, ta.selectionStart);
    const lead = before === "" || before.endsWith("\n\n") ? "" : before.endsWith("\n") ? "\n" : "\n\n";
    this.insert(`${lead}---\n\n`);
  }

  private async image() {
    const input = document.createElement("input");
    input.type = "file";
    input.accept = "image/*";
    input.multiple = true;
    input.addEventListener("change", async () => {
      const files = [...(input.files ?? [])];
      for (const f of files) {
        try {
          const p = await api.uploadAsset(this.sid, this.bid, f);
          this.insert(`\n![](${p.split("/").map((s) => s.replace(/[ ()]/g, encodeURIComponent)).join("/")})\n`);
        } catch (e) {
          showError(e);
        }
      }
    });
    input.click();
  }

  override render() {
    const back = href("read", "novel", this.sid, this.bid, this.uid);
    if (this.error) {
      return html`<div class="reader-top"><lorek-nav .crumbs=${[{ label: "書架", href: "#/" }]} .fallback=${href("series", this.sid)}></lorek-nav></div>
        <div class="empty">${this.error}</div>`;
    }
    if (!this.loaded) return html`<div class="spinner">載入中…</div>`;
    const book = this.series?.books.find((b) => b.id === this.bid);
    const chars = this.text.replace(/\s/g, "").length;
    return html`<div class="reader-top">
        <lorek-nav
          .crumbs=${[{ label: "書架", href: "#/" }, { label: this.series?.name ?? this.sid, href: href("series", this.sid) }, ...(book && book.id !== "-" ? [{ label: book.title }] : [])]}
          .fallback=${back}
        ></lorek-nav>
        <span class="faint d-only">›</span>
        <input class="title-input" .value=${this.unitTitle} @input=${(e: Event) => (this.unitTitle = (e.target as HTMLInputElement).value)} title="標題（= 檔名）" />
        <div class="grow"></div>
        ${this.dirty ? html`<span class="dirty">● 未儲存</span>` : ""}
        <button class="btn primary sm" ?disabled=${this.saving} @click=${() => this.save()}>儲存<span class="d-only">&nbsp;Ctrl+S</span></button>
      </div>
      <div class="toolbar">
        <button class="tb" title="標題" @click=${() => this.prefixLines("## ")}><b>H</b></button>
        <button class="tb" title="粗體" @click=${() => this.wrap("**", "粗體")}><b>B</b></button>
        <button class="tb" title="斜體" @click=${() => this.wrap("*", "斜體")}><i>I</i></button>
        <button class="tb" title="刪除線" @click=${() => this.wrap("~~", "刪除線")}><s>S</s></button>
        <span class="sep"></span>
        <button class="tb" title="引用" @click=${() => this.prefixLines("> ")}>❝</button>
        <button class="tb" title="清單" @click=${() => this.prefixLines("- ")}>≡</button>
        <button class="tb" title="分隔線" @click=${this.hr}>―</button>
        <span class="sep"></span>
        <button class="tb" title="插入圖片" @click=${this.image}>圖</button>
        <div class="grow"></div>
        <span class="seg tabs">
          <button class=${this.tab === "edit" ? "on" : ""} @click=${() => (this.tab = "edit")}>編輯</button>
          <button class=${this.tab === "preview" ? "on" : ""} @click=${() => {
            this.preview = this.text;
            this.tab = "preview";
          }}>預覽</button>
        </span>
        <span class="muted" style="font-size:12px;margin-left:8px;white-space:nowrap">${chars.toLocaleString()} 字</span>
      </div>
      <div class="editor ${this.tab}">
        <textarea spellcheck="false" .value=${this.text} @input=${this.onInput}></textarea>
        <div class="pv"><article class="novel">${unsafeHTML(renderMarkdown(this.preview, api.assetBase(this.sid, this.bid)))}</article></div>
      </div>`;
  }
}
