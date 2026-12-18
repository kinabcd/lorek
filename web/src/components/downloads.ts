import { css, html, LitElement } from "lit";
import { customElement, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { DownloadJob } from "../api.ts";
import { onDownloadEvent } from "../events.ts";
import { href } from "../router.ts";
import { theme } from "../styles.ts";
import { showError } from "../toast.ts";

// Jobs waiting to retry stay in the queue too.
const active = (j: DownloadJob) => j.state === "queued" || j.state === "running" || j.state === "waiting";
const order: Record<string, number> = { running: 0, queued: 1, waiting: 2 };

function clock(iso: string): string {
  const d = new Date(iso);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// jobProgress is the finished share of a job, counting the pages of the
// chapter in progress ("… 12/40 頁").
export function jobProgress(j: DownloadJob): number {
  if (!j.total) return 0;
  // Failed chapters of a waiting job are still to do.
  let n = j.state === "waiting" ? j.done : j.done + j.failed;
  const m = j.state === "running" ? /(\d+)\/(\d+) 頁/.exec(j.current) : null;
  if (m && Number(m[2])) n += Number(m[1]) / Number(m[2]);
  return Math.min(1, n / j.total);
}

const stateLabel: Record<DownloadJob["state"], string> = { queued: "排隊中", running: "下載中", waiting: "等待重試", failed: "失敗", done: "完成", cancelled: "已取消" };

// The download indicator of the top bars (spec §8.4): hidden until something
// downloads, then a progress button that opens the list of jobs.
@customElement("lorek-downloads")
export class LorekDownloads extends LitElement {
  @state() accessor jobs: DownloadJob[] = [];
  @state() accessor open = false;
  // a job finished while this page was open and the list was not looked at
  @state() accessor unseen = false;

  private unsubscribe?: () => void;

  static override styles = [
    theme,
    css`
      :host {
        position: relative;
        display: inline-flex;
      }
      .trigger {
        gap: 6px;
        font-variant-numeric: tabular-nums;
      }
      .ring {
        width: 16px;
        height: 16px;
        border-radius: 50%;
        background: conic-gradient(var(--c-accent) calc(var(--p) * 1%), var(--c-raised) 0);
        mask: radial-gradient(circle, transparent 4px, #000 4.5px);
      }
      .backdrop {
        position: fixed;
        inset: 0;
        z-index: 40;
      }
      .panel {
        position: absolute;
        right: 0;
        top: calc(100% + 6px);
        z-index: 41;
        width: min(360px, calc(100vw - 24px));
        max-height: 70vh;
        overflow-y: auto;
        background: var(--c-surface);
        border: 1px solid var(--c-border);
        border-radius: 10px;
        box-shadow: 0 12px 32px var(--c-shadow);
      }
      .panel h3 {
        margin: 0;
        padding: 10px 14px;
        font-size: 13px;
        color: var(--c-muted);
        border-bottom: 1px solid var(--c-divider);
      }
      .job {
        display: grid;
        /* Without minmax(0, …) the column grows to a long name, which has
           nowrap, and pushes the buttons out of the panel. */
        grid-template-columns: minmax(0, 1fr);
        gap: 5px;
        padding: 10px 14px;
        border-bottom: 1px solid var(--c-divider);
        font-size: 13px;
      }
      .job:last-child {
        border-bottom: 0;
      }
      .job .row {
        display: flex;
        align-items: center;
        gap: 8px;
        min-width: 0;
      }
      .job .row .btn,
      .job .row .tag {
        flex: none;
      }
      .job .grow {
        flex: 1;
        min-width: 0;
      }
      .hint {
        overflow-wrap: anywhere;
      }
      .job .name {
        flex: 1;
        min-width: 0;
        font-weight: 600;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        color: inherit;
      }
      .job .st {
        font-size: 12px;
        color: var(--c-muted);
        white-space: nowrap;
      }
      .tag {
        font-size: 11px;
        padding: 1px 6px;
        border-radius: 4px;
        background: var(--c-raised);
        color: var(--c-muted);
        white-space: nowrap;
      }
      .job.waiting .st {
        color: var(--c-warn, var(--c-muted));
      }
      .hint.err {
        color: var(--c-danger);
        overflow-wrap: anywhere;
      }
      .job.failed .st {
        color: var(--c-danger);
      }
      .job.done .st {
        color: var(--c-ok);
      }
      .bar {
        height: 5px;
        border-radius: 3px;
        background: var(--c-raised);
        overflow: hidden;
      }
      .bar i {
        display: block;
        height: 100%;
        background: var(--c-accent);
        transition: width 0.3s;
      }
      .empty {
        padding: 18px 14px;
        text-align: center;
        color: var(--c-muted);
        font-size: 13px;
      }
      @media (max-width: 640px) {
        .panel {
          position: fixed;
          right: 12px;
          top: 52px;
        }
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    api.listDownloads().then((j) => (this.jobs = j), () => {});
    this.unsubscribe = onDownloadEvent((job) => {
      const i = this.jobs.findIndex((x) => x.id === job.id);
      const before = i >= 0 ? this.jobs[i] : undefined;
      this.jobs = i < 0 ? [...this.jobs, job] : this.jobs.map((x) => (x.id === job.id ? job : x));
      if (before && active(before) && !active(job) && !this.open) this.unseen = true;
    });
  }

  override disconnectedCallback(): void {
    this.unsubscribe?.();
    super.disconnectedCallback();
  }

  private toggle() {
    this.open = !this.open;
    if (this.open) this.unseen = false;
  }

  private renderJob(j: DownloadJob) {
    const link = j.local && !active(j) ? href("series", j.local) : href("remote", j.source, "series", j.series);
    const st =
      j.state === "waiting"
        ? `${j.retryAt ? clock(j.retryAt) + " " : ""}重試${j.attempts && j.attempts > 1 ? `（第 ${j.attempts} 次失敗）` : ""}`
        : j.state === "running" || j.state === "queued"
          ? `${stateLabel[j.state]} ${j.done}/${j.total} 章`
          : stateLabel[j.state];
    return html`<div class="job ${j.state}">
      <div class="row">
        <a class="name" href=${link} title=${j.name} @click=${() => (this.open = false)}>${j.name}</a>
        ${j.auto ? html`<span class="tag" title="自動檢查發現的新章節">自動</span>` : ""}
        ${j.state === "waiting" ? "" : html`<span class="st">${st}</span>`}
        ${active(j) && j.state !== "waiting" ? html`<button class="btn sm" @click=${() => api.cancelDownload(j.id).catch(showError)}>取消</button>` : ""}
      </div>
      ${j.state === "waiting"
        ? html`<div class="row">
            <span class="st grow">${j.done}/${j.total} 章・${st}</span>
            <button class="btn sm" @click=${() => api.retryDownload(j.id).catch(showError)}>立即重試</button>
            <button class="btn sm" @click=${() => api.cancelDownload(j.id).catch(showError)}>取消</button>
          </div>`
        : ""}
      ${active(j) ? html`<div class="bar"><i style=${`width:${Math.round(jobProgress(j) * 100)}%`}></i></div>` : ""}
      ${active(j) && j.current ? html`<div class="hint">${j.current}</div>` : ""}
      ${(j.state === "failed" || j.state === "waiting") && j.error ? html`<div class="hint err">${j.error}</div>` : ""}
    </div>`;
  }

  override render() {
    const running = this.jobs.filter(active).sort((a, b) => order[a.state]! - order[b.state]!);
    if (!running.length && !this.unseen && !this.open) return "";
    const done = this.jobs.filter((j) => !active(j)).reverse();
    const total = running.reduce((n, j) => n + j.total, 0);
    const p = total ? running.reduce((n, j) => n + jobProgress(j) * j.total, 0) / total : 1;
    return html`<button class="btn ghost trigger" title="下載" @click=${this.toggle}>
        ${running.length ? html`<span class="ring" style=${`--p:${Math.round(p * 100)}`}></span>${running.length}` : html`✓<span class="d-only">&nbsp;下載完成</span>`}
      </button>
      ${this.open
        ? html`<div class="backdrop" @click=${() => (this.open = false)}></div>
            <div class="panel">
              <h3>下載佇列（${running.length}）</h3>
              ${running.length ? running.map((j) => this.renderJob(j)) : html`<div class="empty">目前沒有下載中的項目</div>`}
              ${done.length ? html`<h3>最近完成</h3>${done.slice(0, 10).map((j) => this.renderJob(j))}` : ""}
            </div>`
        : ""}`;
  }
}
