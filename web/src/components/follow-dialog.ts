import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { RemoteItem, Series, UpdateMode } from "../api.ts";
import { theme } from "../styles.ts";
import "./dialog.ts";
import type { RemotePick } from "./remote-picker.ts";
import "./remote-picker.ts";
import { updateModeField } from "./update-mode.ts";

// The dialog that makes a bookshelf series follow one more online series,
// for the books it adds. onDone receives the series, or null when
// cancelled.
@customElement("lorek-follow")
export class LorekFollow extends LitElement {
  @property({ attribute: false }) accessor series!: Series;
  @property({ attribute: false }) accessor onDone: (s: Series | null) => void = () => {};

  @state() accessor picked: RemotePick | null = null;
  // the update mode chosen, or else that of the source
  @state() accessor mode: UpdateMode | null = null;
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
  };

  private async apply() {
    const p = this.picked;
    if (!p) return;
    this.busy = true;
    this.error = "";
    try {
      this.onDone(await api.addFollow(this.series.id, { source: p.rid, id: p.id, update: this.mode ?? p.update }));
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
        ? html`${updateModeField(this.mode ?? p.update, (m) => (this.mode = m))}
            <div class="hint">「追更」與「自動下載」都會把那部作品之後新增的卷或本建立到這個系列。</div>`
        : ""}
      ${p && taken ? html`<div class="error">「${p.item.name}」${taken}。</div>` : ""}
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${!p || !!taken || this.busy} @click=${this.apply}>${this.busy ? "新增中…" : "追蹤"}</button>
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
