import { css, html, LitElement } from "lit";
import { customElement, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { HistoryItem } from "../api.ts";
import { confirmDialog } from "../components/dialog.ts";
import { href } from "../router.ts";
import { theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import { remoteNovelHref, remoteReadHref } from "./remote-series.ts";
import { readHref } from "./series.ts";
import "../components/cover.ts";
import "../components/downloads.ts";
import "../components/nav.ts";

// The reading history: every series read, on the bookshelf or online, last
// read first. Clearing it changes no progress.
@customElement("lorek-history")
export class LorekHistory extends LitElement {
  @state() accessor list: HistoryItem[] | null = null;
  @state() accessor error = "";

  static override styles = [
    theme,
    css`
      .head {
        display: flex;
        align-items: center;
        gap: 8px;
        margin-bottom: 14px;
      }
      .head h1 {
        margin: 0;
        font-size: 20px;
      }
      .list {
        display: grid;
        gap: 2px;
      }
      a.item {
        display: grid;
        grid-template-columns: 52px 1fr auto;
        gap: 12px;
        align-items: center;
        padding: 8px 10px;
        border-radius: 8px;
        color: var(--c-text);
        text-decoration: none;
      }
      a.item:hover {
        background: var(--c-hover);
      }
      .item lorek-cover {
        width: 52px;
        --cover-font: 9px;
      }
      .main {
        min-width: 0;
      }
      .name {
        font-weight: 600;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .where {
        font-size: 13px;
        color: var(--c-text-soft);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .meta {
        font-size: 12px;
        color: var(--c-muted);
        text-align: right;
        white-space: nowrap;
      }
      .from {
        display: block;
        margin-top: 2px;
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    document.title = "最近閱讀 - Lorek";
    this.load();
  }

  private async load() {
    try {
      this.list = await api.getHistory();
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private async clear() {
    const ok = await confirmDialog("清除最近閱讀", "清空這個列表。書架與線上作品的閱讀進度、已讀紀錄都不受影響。", { ok: "清除", danger: true });
    if (!ok) return;
    try {
      await api.clearHistory();
      this.list = [];
      toast("已清除最近閱讀");
    } catch (e) {
      showError(e);
    }
  }

  // link is where an entry continues reading.
  private link(it: HistoryItem): string {
    if (it.series) return readHref({ id: it.series, type: it.type }, it.book, it.unit, it.type === "comic" ? it.page : 0);
    const rid = it.source ?? "";
    const sid = it.remote ?? "";
    return it.type === "novel" ? remoteNovelHref(rid, sid, it.unit) : remoteReadHref(rid, sid, it.unit, it.page);
  }

  private renderItem(it: HistoryItem) {
    const cover = it.series
      ? html`<lorek-cover .sid=${it.series} .name=${it.name} .version=${it.coverVersion ?? ""}></lorek-cover>`
      : html`<lorek-cover .name=${it.name} .src=${api.remoteCoverURL(it.source ?? "", it.remote ?? "")}></lorek-cover>`;
    const at = it.type === "comic" ? (it.page > 0 ? ` p.${it.page + 1}` : "") : it.position > 0 ? ` ${Math.round(it.position * 100)}%` : "";
    const from = it.series ? "書架" : it.sourceName || `${it.source}（已移除）`;
    return html`<a class="item" href=${this.link(it)}>
      ${cover}
      <div class="main">
        <div class="name" title=${it.name}>${it.name || it.remote || it.series}</div>
        <div class="where">${it.bookTitle ? `${it.bookTitle} ／ ` : ""}${it.unitTitle}${at}</div>
      </div>
      <div class="meta">${relTime(it.updatedAt)}<span class="from">${from}</span></div>
    </a>`;
  }

  override render() {
    const list = this.list;
    return html`<div class="topbar">
        <lorek-nav .crumbs=${[{ label: "最近閱讀" }]}></lorek-nav>
        <div class="grow"></div>
        <lorek-downloads></lorek-downloads>
        <a class="btn ghost" href=${href("explore")}>🧭<span class="d-only">&nbsp;探索</span></a>
      </div>
      <div class="wrap">
        <div class="head">
          <h1 class="grow">最近閱讀</h1>
          ${list?.length ? html`<button class="btn danger" @click=${this.clear}>清除紀錄</button>` : ""}
        </div>
        ${this.error
          ? html`<div class="empty">${this.error}</div>`
          : !list
            ? html`<div class="spinner">載入中…</div>`
            : !list.length
              ? html`<div class="empty">還沒有閱讀紀錄。</div>`
              : html`<div class="list">${list.map((it) => this.renderItem(it))}</div>`}
      </div>`;
  }
}

// relTime describes an ISO time relative to now, like "3 小時前".
function relTime(iso: string): string {
  const t = new Date(iso);
  const d = (Date.now() - t.getTime()) / 1000;
  if (Number.isNaN(d)) return "";
  if (d < 60) return "剛剛";
  if (d < 3600) return `${Math.round(d / 60)} 分鐘前`;
  if (d < 86400) return `${Math.round(d / 3600)} 小時前`;
  if (d < 86400 * 30) return `${Math.round(d / 86400)} 天前`;
  return t.toLocaleDateString("zh-TW");
}
