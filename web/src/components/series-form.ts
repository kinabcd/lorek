import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { CountItem, Direction, EditableMeta, Kind, Series, Status, ViewMode } from "../api.ts";
import { theme } from "../styles.ts";
import type { LorekTagsInput } from "./tags-input.ts";
import "./dialog.ts";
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

// The new series dialog (spec §6.1): onDone receives the series made, or null
// when cancelled. A series is edited on its own page, in manage mode.
@customElement("lorek-series-form")
export class LorekSeriesForm extends LitElement {
  @property({ attribute: false })
  accessor onDone: (s: Series | null) => void = () => {};

  @state() accessor kind: Kind = "novel";
  @state() accessor name = "";
  @state() accessor folder = "";
  @state() accessor folderTouched = false;
  @state() accessor authors: string[] = [];
  @state() accessor tags: string[] = [];
  @state() accessor status: Status = "ongoing";
  @state() accessor viewMode: ViewMode | "" = "";
  @state() accessor direction: Direction | "" = "";
  @state() accessor busy = false;
  @state() accessor error = "";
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
      @media (max-width: 640px) {
        .row2 {
          grid-template-columns: 1fr;
        }
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    api.listTags().then((t) => (this.tagList = t), () => {});
    api.listAuthors().then((a) => (this.authorList = a), () => {});
  }

  private meta(): EditableMeta {
    const inputs = this.renderRoot.querySelectorAll<LorekTagsInput>("lorek-tags-input");
    const authors = inputs[0]?.commit() ?? this.authors;
    const tags = inputs[1]?.commit() ?? this.tags;
    const m: EditableMeta = { name: this.name.trim(), authors, tags, status: this.status, summary: "" };
    if (this.kind === "comic") {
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
      this.onDone(await api.createSeries(this.folder.trim() || meta.name, this.kind, meta));
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private seg<T extends string>(value: T, options: [T, string][], set: (v: T) => void) {
    return html`<div class="seg">
      ${options.map(([v, label]) => html`<button type="button" class=${value === v ? "on" : ""} @click=${() => set(v)}>${label}</button>`)}
    </div>`;
  }

  override render() {
    const encoded = encodeName(this.folder.trim() || this.name.trim());
    return html`<lorek-dialog heading="新增系列" .onClose=${() => this.onDone(null)}>
      <div class="field">
        <label>類型</label>
        ${this.seg<Kind>(this.kind, [["novel", "小說"], ["comic", "漫畫"]], (v) => (this.kind = v))}
      </div>
      <div class="field">
        <label>名稱</label>
        <input
          class="input"
          .value=${this.name}
          @input=${(e: Event) => {
            this.name = (e.target as HTMLInputElement).value;
            if (!this.folderTouched) this.folder = this.name;
          }}
          @keydown=${(e: KeyboardEvent) => e.key === "Enter" && !e.isComposing && this.save()}
        />
      </div>
      <div class="field">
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
      </div>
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
        ${this.kind === "comic"
          ? html`<div class="field">
              <label>漫畫瀏覽方式</label>
              ${this.seg<ViewMode | "">(this.viewMode, [["", "預設"], ["single", "單頁"], ["webtoon", "條漫"]], (v) => (this.viewMode = v))}
            </div>`
          : ""}
      </div>
      ${this.kind === "comic"
        ? html`<div class="field">
            <label>單頁翻頁方向</label>
            ${this.seg<Direction | "">(this.direction, [["", "預設"], ["ltr", "左→右"], ["rtl", "右→左（日漫）"]], (v) => (this.direction = v))}
          </div>`
        : ""}
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${this.busy} @click=${this.save}>建立</button>
    </lorek-dialog>`;
  }
}

// openSeriesForm shows the dialog and resolves with the series made.
export function openSeriesForm(): Promise<Series | null> {
  return new Promise((resolve) => {
    const f = document.createElement("lorek-series-form") as LorekSeriesForm;
    f.onDone = (s) => {
      f.remove();
      resolve(s);
    };
    document.body.append(f);
  });
}
