import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { MergePlan, Series, Summary } from "../api.ts";
import { theme } from "../styles.ts";
import { toast } from "../toast.ts";
import { decodeName } from "./series-form.ts";
import "./cover.ts";
import "./dialog.ts";

const kindName = (k: string) => (k === "comic" ? "漫畫" : k === "novel" ? "小說" : k === "mixed" ? "小說＋漫畫" : "未知");

// The dialog that merges series of the bookshelf into one of them: the
// target keeps its name and settings, the books of the others move in.
// onDone receives the merged series, or null when cancelled.
@customElement("lorek-merge")
export class LorekMerge extends LitElement {
  // the series to merge, in the order they were picked
  @property({ attribute: false }) accessor series: Summary[] = [];
  @property({ attribute: false }) accessor onDone: (s: Series | null) => void = () => {};

  @state() accessor target = "";
  @state() accessor plan: MergePlan | null = null;
  @state() accessor busy = false;
  @state() accessor error = "";

  static override styles = [
    theme,
    css`
      .targets {
        display: grid;
        gap: 6px;
      }
      .target {
        display: grid;
        grid-template-columns: auto 36px minmax(0, 1fr);
        gap: 10px;
        align-items: center;
        padding: 6px 10px;
        border: 1px solid var(--c-border);
        border-radius: 8px;
        cursor: pointer;
      }
      .target.on {
        border-color: var(--c-accent);
        background: color-mix(in srgb, var(--c-accent) 8%, transparent);
      }
      .target lorek-cover {
        --cover-font: 8px;
      }
      .target .name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .target small {
        display: block;
        color: var(--c-muted);
      }
      .books {
        display: grid;
        max-height: 40vh;
        overflow-y: auto;
        border: 1px solid var(--c-border);
        border-radius: 8px;
      }
      .book {
        display: flex;
        gap: 8px;
        align-items: baseline;
        padding: 6px 10px;
        border-bottom: 1px solid var(--c-divider);
        font-size: 14px;
      }
      .book:last-child {
        border-bottom: 0;
      }
      .book .t {
        flex: 1;
        min-width: 0;
        overflow-wrap: anywhere;
      }
      .book small {
        color: var(--c-muted);
        flex: none;
      }
      .label {
        font-size: 12px;
        color: var(--c-muted);
      }
      .warn {
        font-size: 13px;
        color: var(--c-muted);
      }
    `,
  ];

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("series") && !this.target) this.target = this.series[0]?.id ?? "";
  }

  override updated(changed: PropertyValues<this>): void {
    if (changed.has("target")) this.loadPlan();
  }

  private others(): string[] {
    return this.series.map((s) => s.id).filter((id) => id !== this.target);
  }

  private async loadPlan() {
    const target = this.target;
    this.plan = null;
    this.error = "";
    try {
      const plan = await api.planMerge(target, this.others());
      if (target === this.target) this.plan = plan;
    } catch (e) {
      if (target === this.target) this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private async apply() {
    this.busy = true;
    this.error = "";
    try {
      const r = await api.mergeSeries(this.target, this.others());
      if (r.plan.left?.length) {
        const names = r.plan.left.map((id) => this.series.find((s) => s.id === id)?.name ?? id);
        toast(`「${names.join("」、「")}」的資料夾裡還有不是本的檔案，資料夾保留了下來，請自行確認後刪除。`);
      }
      this.onDone(r.series);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private renderPlan() {
    const p = this.plan;
    if (!p) return this.error ? "" : html`<div class="muted">整理中…</div>`;
    const name = (sid: string) => this.series.find((s) => s.id === sid)?.name ?? sid;
    return html`<div class="label">合併後的本（依順序）</div>
      <div class="books">
        ${p.books.map(
          (b) => html`<div class="book">
            <span class="t">${b.title}${b.to !== b.from ? html` <small>← ${name(b.series)}${b.from === "-" ? "" : `「${decodeName(b.from)}」`}</small>` : ""}</span>
            <small>${kindName(b.type)}</small>
          </div>`,
        )}
      </div>
      ${p.follows.length ? html`<div class="warn">追蹤的線上作品：${p.follows.length} 部，合併後都會繼續追新卷。</div>` : ""}`;
  }

  override render() {
    return html`<lorek-dialog wide heading=${`合併 ${this.series.length} 個系列`} .onClose=${() => this.onDone(null)}>
      <div class="label">保留哪個系列的名稱與設定？其他系列的本會移進來。</div>
      <div class="targets">
        ${this.series.map(
          (s) => html`<label class="target ${s.id === this.target ? "on" : ""}">
            <input type="radio" name="target" .checked=${s.id === this.target} @change=${() => (this.target = s.id)} />
            <lorek-cover .sid=${s.id} .name=${s.name} .version=${s.coverVersion}></lorek-cover>
            <span class="name">${s.name}<small>${s.books} 本・${s.type ? kindName(s.type) : "空系列"}</small></span>
          </label>`,
        )}
      </div>
      ${this.renderPlan()}
      <div class="warn">作者與標籤會合在一起；閱讀進度、線上來源連結與隱藏的章節跟著本移動。合併後無法復原。</div>
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${!this.plan || this.busy} @click=${this.apply}>${this.busy ? "合併中…" : "合併"}</button>
    </lorek-dialog>`;
  }
}

// openMerge shows the dialog for the series picked on the bookshelf.
export function openMerge(series: Summary[]): Promise<Series | null> {
  return new Promise((resolve) => {
    const d = document.createElement("lorek-merge") as LorekMerge;
    d.series = series;
    d.onDone = (s) => {
      d.remove();
      resolve(s);
    };
    document.body.append(d);
  });
}
