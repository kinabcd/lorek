import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { CountItem, Direction, EditableMeta, Kind, Series, SeriesKind, Status, ViewMode } from "../api.ts";
import { navigate } from "../router.ts";
import { theme } from "../styles.ts";
import { showError } from "../toast.ts";
import type { LorekTagsInput } from "./tags-input.ts";
import "./cover.ts";
import { confirmDialog } from "./dialog.ts";
import "./tags-input.ts";

// encodeName mirrors library.EncodeName (spec §2.3) for the folder preview.
export function encodeName(s: string): string {
  let out = "";
  const chars = [...s];
  chars.forEach((c, i) => {
    const code = c.codePointAt(0)!;
    const bad =
      '%/\\:*?"<>|'.includes(c) ||
      code < 0x20 ||
      code === 0x7f ||
      (i === 0 && (c === "." || c === "_")) ||
      (i === chars.length - 1 && (c === "." || c === " "));
    out += bad ? "%" + code.toString(16).toUpperCase().padStart(2, "0") : c;
  });
  return out;
}

// decodeName mirrors library.DecodeName: runs of %XX are decoded when they
// form valid UTF-8.
export function decodeName(s: string): string {
  return s.replace(/(?:%[0-9A-Fa-f]{2})+/g, (run) => {
    try {
      return decodeURIComponent(run);
    } catch {
      return run;
    }
  });
}

// The new/edit series dialog (spec §6.1). With series unset it creates a new
// series; onDone receives the saved series, or null when cancelled.
@customElement("lorek-series-form")
export class LorekSeriesForm extends LitElement {
  @property({ attribute: false })
  accessor series: Series | null = null;

  @property({ attribute: false })
  accessor onDone: (s: Series | null) => void = () => {};

  @state() accessor kind: SeriesKind = "novel";
  @state() accessor name = "";
  @state() accessor folder = "";
  @state() accessor folderTouched = false;
  private originalFolder = "";
  @state() accessor authors: string[] = [];
  @state() accessor tags: string[] = [];
  @state() accessor status: Status = "ongoing";
  @state() accessor summary = "";
  @state() accessor viewMode: ViewMode | "" = "";
  @state() accessor direction: Direction | "" = "";
  @state() accessor busy = false;
  @state() accessor error = "";
  @state() accessor coverVersion = "";
  @state() accessor hasCover = false;
  @state() accessor tagList: CountItem[] = [];
  @state() accessor authorList: CountItem[] = [];

  static override styles = [
    theme,
    css`
      .row2 {
        display: grid;
        grid-template-columns: 1fr 1fr;
        gap: 14px;
      }
      .cover-edit {
        display: flex;
        gap: 14px;
        align-items: flex-end;
      }
      .cover-edit lorek-cover {
        width: 90px;
        --cover-font: 11px;
      }
      details summary {
        cursor: pointer;
        color: var(--c-muted);
        font-size: 13px;
      }
      .warn {
        color: var(--c-warn);
        font-size: 12px;
      }
      @media (max-width: 640px) {
        .row2 {
          grid-template-columns: 1fr;
        }
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    const s = this.series;
    if (s) {
      this.kind = s.type;
      this.name = s.name;
      this.folder = decodeName(s.id);
      this.originalFolder = this.folder;
      this.authors = [...s.authors];
      this.tags = [...s.tags];
      this.status = s.status;
      this.summary = s.summary;
      this.viewMode = s.viewMode;
      this.direction = s.direction;
      this.coverVersion = s.coverVersion;
      this.hasCover = s.hasCover;
    }
    api.listTags().then((t) => (this.tagList = t), () => {});
    api.listAuthors().then((a) => (this.authorList = a), () => {});
  }

  // hasComic tells whether the series has comic books, read with the
  // settings of the comic reader.
  private get hasComic(): boolean {
    return this.kind === "comic" || this.kind === "mixed";
  }

  private meta(): EditableMeta {
    const inputs = this.renderRoot.querySelectorAll<LorekTagsInput>("lorek-tags-input");
    const authors = inputs[0]?.commit() ?? this.authors;
    const tags = inputs[1]?.commit() ?? this.tags;
    const m: EditableMeta = { name: this.name.trim(), authors, tags, status: this.status, summary: this.summary };
    if (this.hasComic) {
      m.viewMode = this.viewMode;
      m.direction = this.direction;
    }
    return m;
  }

  private async save() {
    const meta = this.meta();
    if (!meta.name) {
      this.error = "請輸入名稱";
      return;
    }
    this.busy = true;
    this.error = "";
    try {
      let s: Series;
      if (!this.series) {
        s = await api.createSeries(this.folder.trim() || meta.name, this.kind === "comic" ? "comic" : "novel", meta);
      } else {
        s = await api.saveMeta(this.series.id, meta);
        const folder = this.folder.trim();
        if (folder && folder !== this.originalFolder && encodeName(folder) !== this.series.id) {
          s = await api.renameSeries(this.series.id, folder);
        }
      }
      this.onDone(s);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  // deleteSeries deletes the series being edited, after asking, and goes
  // back to the bookshelf.
  private async deleteSeries() {
    const s = this.series!;
    const ok = await confirmDialog(`刪除系列「${s.name}」？`, "整個資料夾（包含所有內容與閱讀進度）都會刪除，無法復原。", {
      ok: "刪除",
      danger: true,
    });
    if (!ok) return;
    this.busy = true;
    try {
      await api.deleteSeries(s.id);
      this.onDone(null);
      navigate();
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private async uploadCover(e: Event) {
    const input = e.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = "";
    if (!file || !this.series) return;
    try {
      const s = await api.putCover(this.series.id, file);
      this.coverVersion = s.coverVersion;
      this.hasCover = s.hasCover;
    } catch (err) {
      showError(err);
    }
  }

  private async removeCover() {
    if (!this.series) return;
    try {
      const s = await api.deleteCover(this.series.id);
      this.coverVersion = s.coverVersion;
      this.hasCover = s.hasCover;
    } catch (err) {
      showError(err);
    }
  }

  private seg<T extends string>(value: T, options: [T, string][], set: (v: T) => void) {
    return html`<div class="seg">
      ${options.map(([v, label]) => html`<button type="button" class=${value === v ? "on" : ""} @click=${() => set(v)}>${label}</button>`)}
    </div>`;
  }

  override render() {
    const s = this.series;
    const encoded = encodeName(this.folder.trim() || this.name.trim());
    return html`<lorek-dialog heading=${s ? "編輯系列" : "新增系列"} .onClose=${() => this.onDone(null)}>
      ${!s
        ? html`<div class="field">
            <label>類型</label>
            ${this.seg<Kind>(this.kind === "comic" ? "comic" : "novel", [["novel", "小說"], ["comic", "漫畫"]], (v) => (this.kind = v))}
          </div>`
        : ""}
      <div class="field">
        <label>名稱</label>
        <input
          class="input"
          .value=${this.name}
          @input=${(e: Event) => {
            this.name = (e.target as HTMLInputElement).value;
            if (!s && !this.folderTouched) this.folder = this.name;
          }}
          @keydown=${(e: KeyboardEvent) => e.key === "Enter" && !e.isComposing && this.save()}
        />
      </div>
      ${!s
        ? html`<div class="field">
            <label>資料夾名稱</label>
            <input
              class="input"
              .value=${this.folder}
              @input=${(e: Event) => {
                this.folder = (e.target as HTMLInputElement).value;
                this.folderTouched = true;
              }}
            />
            ${encoded ? html`<div class="hint">實際資料夾：<code>${encoded}</code></div>` : ""}
          </div>`
        : ""}
      <div class="field">
        <label>作者</label>
        <lorek-tags-input .value=${this.authors} .suggestions=${this.authorList} .onChange=${(v: string[]) => (this.authors = v)}></lorek-tags-input>
      </div>
      <div class="field">
        <label>標籤</label>
        <lorek-tags-input .value=${this.tags} .suggestions=${this.tagList} .onChange=${(v: string[]) => (this.tags = v)}></lorek-tags-input>
      </div>
      <div class="row2">
        <div class="field">
          <label>狀態</label>
          ${this.seg<Status>(this.status, [["ongoing", "連載"], ["completed", "完結"]], (v) => (this.status = v))}
        </div>
        ${this.hasComic
          ? html`<div class="field">
              <label>漫畫瀏覽方式</label>
              ${this.seg<ViewMode | "">(this.viewMode, [["", "預設"], ["single", "單頁"], ["webtoon", "條漫"]], (v) => (this.viewMode = v))}
            </div>`
          : ""}
      </div>
      ${this.hasComic
        ? html`<div class="field">
            <label>單頁翻頁方向</label>
            ${this.seg<Direction | "">(this.direction, [["", "預設"], ["ltr", "左→右"], ["rtl", "右→左（日漫）"]], (v) => (this.direction = v))}
          </div>`
        : ""}
      ${s
        ? html`<div class="field">
              <label>簡介</label>
              <textarea class="input" .value=${this.summary} @input=${(e: Event) => (this.summary = (e.target as HTMLTextAreaElement).value)}></textarea>
            </div>
            <div class="field">
              <label>封面</label>
              <div class="cover-edit">
                <lorek-cover .sid=${s.id} .name=${this.name} .version=${this.coverVersion}></lorek-cover>
                <div style="display:grid;gap:6px">
                  <label class="btn sm">上傳新封面<input type="file" accept="image/*" hidden @change=${this.uploadCover} /></label>
                  ${this.coverVersion.startsWith("c") ? html`<button class="btn sm danger" @click=${this.removeCover}>移除</button>` : ""}
                  <span class="hint">${s.type === "comic" ? "未設定時使用第一頁" : "未設定時以名稱產生文字封面"}</span>
                </div>
              </div>
            </div>
            <details>
              <summary>進階</summary>
              <div class="field" style="margin-top:10px">
                <label>資料夾名稱</label>
                <input class="input" .value=${this.folder} @input=${(e: Event) => (this.folder = (e.target as HTMLInputElement).value)} />
                <div class="hint">
                  改名後網址會變更，舊書籤失效。不能用的字元會自動跳脫，例如 <code>Re:Zero</code> → <code>Re%3AZero</code>
                </div>
              </div>
            </details>
            ${s.metaSource !== "series.json"
              ? html`<div class="warn">⚠ 目前資料來自${s.metaSource === "comicinfo" ? " ComicInfo.xml" : "預設值"}，尚未儲存為 series.json</div>`
              : ""}`
        : ""}
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      ${s
        ? html`<button slot="footer" class="btn danger" style="margin-right:auto" ?disabled=${this.busy} @click=${this.deleteSeries}>刪除系列</button>`
        : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${this.busy} @click=${this.save}>${s ? "儲存" : "建立"}</button>
    </lorek-dialog>`;
  }
}

// openSeriesForm shows the dialog and resolves with the saved series.
export function openSeriesForm(series: Series | null): Promise<Series | null> {
  return new Promise((resolve) => {
    const f = document.createElement("lorek-series-form") as LorekSeriesForm;
    f.series = series;
    f.onDone = (s) => {
      f.remove();
      resolve(s);
    };
    document.body.append(f);
  });
}
