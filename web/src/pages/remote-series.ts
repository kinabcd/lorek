import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { DownloadJob, RemoteChapter, RemoteSeries } from "../api.ts";
import { copyDialog, isShortcut, promptCheckDialog, type CheckOption } from "../components/dialog.ts";
import { updateModeChecks, updateModeOfChecks } from "../components/update-mode.ts";
import { onDownloadEvent, onSeriesEvent } from "../events.ts";
import { href } from "../router.ts";
import { bottomBar, theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import "../components/cover.ts";
import "../components/downloads.ts";
import type { Crumb } from "../components/nav.ts";
import "../components/nav.ts";

export function remoteReadHref(rid: string, sid: string, uid: string, page = 0): string {
  return `${href("remote", rid, "read", sid, uid)}?page=${page + 1}`;
}

export function remoteNovelHref(rid: string, sid: string, uid: string): string {
  return href("remote", rid, "novel", sid, uid);
}

// downloadable tells whether the chapters can go to the bookshelf.
function downloadable(s: RemoteSeries): boolean {
  return s.type === "novel" || s.type === "comic";
}

// the word for a book of the series
const bookWord = (s: RemoteSeries) => (s.type === "novel" ? "卷" : "本");

// whether "download every chapter" was ticked last time a series was added
const downloadAllKey = "lorek.remote.downloadAll";
// whether "add all books" was ticked last time a series was added
const addBooksKey = "lorek.remote.addBooks";

// The detail page of an online series (spec §8.3), with chapter downloads
// into the bookshelf.
@customElement("lorek-remote-series")
export class LorekRemoteSeries extends LitElement {
  @property() accessor rid = "";
  @property() accessor sid = "";

  @state() accessor series: RemoteSeries | null = null;
  @state() accessor error = "";
  @state() accessor refreshing = false;
  @state() accessor picking = false;
  // the remote book being added to the bookshelf series
  @state() accessor addingBook = "";
  @state() accessor picked = new Set<string>();
  @state() accessor newestFirst = localStorage.getItem("lorek.remote.newest") === "1";
  @state() accessor jobs: DownloadJob[] = [];

  static override styles = [
    theme,
    bottomBar,
    css`
      .detail {
        display: grid;
        grid-template-columns: 220px 1fr;
        gap: 24px;
      }
      .info {
        min-width: 0;
      }
      .dhead {
        display: flex;
        gap: 8px;
        align-items: flex-start;
      }
      .kv {
        display: grid;
        grid-template-columns: 56px 1fr;
        gap: 8px 12px;
        margin: 14px 0;
        align-items: center;
      }
      .kv dt {
        color: var(--c-muted);
      }
      .kv dd {
        margin: 0;
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        align-items: center;
        min-width: 0;
      }
      .summary {
        color: var(--c-text-soft);
        line-height: 1.7;
        white-space: pre-wrap;
        margin: 0 0 14px;
      }
      .actions {
        display: flex;
        flex-wrap: wrap;
        gap: 8px;
      }
      .actions .btn {
        max-width: 100%;
      }
      .actions .btn span {
        overflow: hidden;
        text-overflow: ellipsis;
      }
      .vol {
        margin-top: 22px;
        overflow: hidden;
      }
      .listbar {
        display: flex;
        align-items: center;
        gap: 10px;
        margin: 4px 0 10px;
        font-size: 13px;
      }
      .vol-head {
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 10px 14px;
        border-bottom: 1px solid var(--c-divider);
        flex-wrap: wrap;
      }
      .vol-head h3 {
        margin: 0;
        font-size: 15px;
        flex: 1;
      }
      .units {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
      }
      .unit {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 10px 14px;
        border-bottom: 1px solid var(--c-divider);
        border-right: 1px solid var(--c-divider);
        color: var(--c-text);
        min-width: 0;
        cursor: pointer;
      }
      .unit:hover {
        background: var(--c-hover);
      }
      .unit.read {
        color: var(--c-faint);
      }
      .unit.cur {
        color: var(--c-accent);
        font-weight: 600;
      }
      .unit .t {
        flex: 1;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .unit small {
        font-size: 11px;
        color: var(--c-ok);
        font-weight: 400;
      }
      .unit .d {
        flex: none;
        font-size: 11px;
        color: var(--c-faint);
        font-weight: 400;
        font-variant-numeric: tabular-nums;
      }
      .unit input {
        width: 18px;
        height: 18px;
        flex: none;
      }
      .unit.done {
        cursor: default;
        opacity: 0.6;
      }

      .job {
        margin-top: 14px;
        padding: 10px 14px;
        display: grid;
        gap: 6px;
      }
      .job .row {
        justify-content: space-between;
        font-size: 13px;
      }
      .bar {
        height: 6px;
        border-radius: 3px;
        background: var(--c-raised);
        overflow: hidden;
      }
      .bar i {
        display: block;
        height: 100%;
        background: var(--c-accent);
      }
      .job.failed .bar i {
        background: var(--c-danger);
      }
      @media (max-width: 700px) {
        .detail {
          grid-template-columns: 104px 1fr;
          grid-template-rows: auto 1fr;
          gap: 10px 14px;
        }
        .detail lorek-cover {
          grid-row: 1 / 3;
          --cover-font: 11px;
        }
        .info {
          display: contents;
        }
        .dhead h1 {
          font-size: 18px;
        }
        .kv {
          margin: 0;
          grid-template-columns: auto 1fr;
          gap: 6px 10px;
          font-size: 13px;
          align-self: start;
        }
        .summary {
          grid-column: 1 / -1;
          margin: 4px 0 0;
          font-size: 14px;
          display: -webkit-box;
          -webkit-line-clamp: 3;
          -webkit-box-orient: vertical;
          overflow: hidden;
        }
        .summary.open {
          display: block;
        }
        .actions {
          grid-column: 1 / -1;
        }
        .actions .btn {
          flex: 1;
          height: 40px;
        }
        .units {
          grid-template-columns: 1fr;
        }
        .unit {
          padding: 12px 14px;
          border-right: 0;
        }
      }
    `,
  ];

  private unsubscribe: (() => void)[] = [];

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("keydown", this.onKey);
    api.listDownloads().then((j) => (this.jobs = j), () => {});
    this.unsubscribe.push(
      onDownloadEvent((job) => {
        const i = this.jobs.findIndex((x) => x.id === job.id);
        this.jobs = i < 0 ? [...this.jobs, job] : this.jobs.map((x) => (x.id === job.id ? job : x));
        if (job.source === this.rid && job.series === this.sid && job.state !== "queued") this.reloadSoon();
      }),
      // A downloaded unit deleted from the bookshelf can be downloaded again.
      onSeriesEvent((ev) => {
        if (this.series?.local && ev.id === this.series.local) this.reloadSoon();
      }),
    );
  }

  override disconnectedCallback(): void {
    window.removeEventListener("keydown", this.onKey);
    for (const u of this.unsubscribe) u();
    this.unsubscribe = [];
    clearTimeout(this.reloadTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("rid") || changed.has("sid")) {
      this.series = null;
      this.unpick();
      this.load(false);
    }
  }

  private reloadTimer = 0;
  private reloadSoon() {
    clearTimeout(this.reloadTimer);
    this.reloadTimer = window.setTimeout(() => this.load(false), 600);
  }

  private async load(refresh: boolean) {
    this.error = "";
    if (refresh) this.refreshing = true;
    try {
      const s = await api.remoteSeries(this.rid, this.sid, refresh);
      this.series = s;
      document.title = `${s.name} - ${s.source.name}`;
      if (refresh) toast(`已更新章節列表（${s.chapters.length} 章）`);
    } catch (e) {
      if (this.series) showError(e);
      else this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.refreshing = false;
    }
  }

  private toggle(c: RemoteChapter) {
    if (c.downloaded) return;
    const p = new Set(this.picked);
    if (p.has(c.id)) p.delete(c.id);
    else p.add(c.id);
    this.picked = p;
  }

  private unpick = () => {
    this.picking = false;
    this.picked = new Set();
  };

  // Esc drops what is picked.
  private onKey = (e: KeyboardEvent) => {
    if (this.picking && isShortcut(e, "Escape")) this.unpick();
  };

  private renderPickBar(s: RemoteSeries) {
    const n = this.picked.size;
    const allOn = n > 0 && s.chapters.every((c) => c.downloaded || this.picked.has(c.id));
    return html`<div class="bottom-bar"><div class="inner">
      <span class="count">已選 ${n} 章</span>
      <button class="btn sm" @click=${() => this.pickWhere(() => !allOn)}>${allOn ? "全不選" : "全選"}</button>
      <button class="btn sm" title="只選還沒讀的章節" @click=${() => this.pickWhere((c) => !c.finished)}>未讀的</button>
      <span class="muted hint">點選要下載的章節</span>
      <div class="grow"></div>
      <button class="btn sm" ?disabled=${!n} @click=${this.download}>下載${n ? ` ${n}` : ""}</button>
      <button class="btn sm primary" title="取消選取（Esc）" @click=${this.unpick}>取消選取</button>
    </div></div>`;
  }

  private pickWhere(test: (c: RemoteChapter) => boolean) {
    this.picked = new Set(this.series!.chapters.filter((c) => !c.downloaded && test(c)).map((c) => c.id));
  }

  // pickBook adds the chapters of one volume to the picked ones, or takes
  // them out when they are all picked.
  private pickBook(book: string) {
    const ids = this.series!.chapters.filter((c) => c.book === book && !c.downloaded).map((c) => c.id);
    const p = new Set(this.picked);
    const all = ids.every((id) => p.has(id));
    for (const id of ids) {
      if (all) p.delete(id);
      else p.add(id);
    }
    this.picked = p;
  }

  private async download() {
    const s = this.series!;
    const ids = s.chapters.filter((c) => this.picked.has(c.id)).map((c) => c.id);
    if (!ids.length) return;
    if (!s.local) return;
    try {
      const res = await api.startDownload(this.rid, this.sid, ids);
      const fresh = res.jobs.filter((job) => !this.jobs.some((j) => j.id === job.id));
      this.jobs = [...this.jobs, ...fresh];
      this.unpick();
      toast(`已加入下載佇列：${res.jobs.reduce((n, j) => n + j.total, 0)} 章`);
      this.load(false);
    } catch (e) {
      showError(e);
    }
  }

  // addToShelf puts the series on the bookshelf: as a new series, or for a
  // comic by linking a book that is already there (done from that book's
  // manage mode, with the text shown here).
  // createLocal asks for the folder name of a new bookshelf series and
  // creates it, downloading every chapter when that box is ticked.
  private async createLocal(heading: string, hint: string) {
    const s = this.series!;
    const w = bookWord(s);
    const all = localStorage.getItem(downloadAllKey) === "1";
    // Its books can be added at once, not downloaded: one or the other.
    const r = await promptCheckDialog(heading, "書架上的資料夾名稱", s.name, hint, [
      { label: `下載所有章節（${s.chapters.length} 章）`, checked: all, group: "add" },
      {
        label: s.books.length > 1 ? `加入所有${w}（${s.books.length} ${w}，章節先不下載）` : `先建立這一${w}（章節先不下載）`,
        checked: !all && localStorage.getItem(addBooksKey) === "1",
        group: "add",
      },
      ...updateModeChecks(s.source.update, 2),
    ]);
    if (!r) return;
    const books = !!r.checks[1];
    localStorage.setItem(downloadAllKey, r.checked ? "1" : "");
    localStorage.setItem(addBooksKey, books ? "1" : "");
    const update = updateModeOfChecks(r.checks[2], r.checks[3]);
    try {
      if (books) {
        await api.addRemote(this.rid, this.sid, r.value, update, true);
        toast(s.books.length > 1 ? `已加入書架，建立了 ${s.books.length} ${w}` : "已加入書架");
      } else if (r.checked && s.chapters.length) {
        const res = await api.startDownload(this.rid, this.sid, s.chapters.map((c) => c.id), r.value, update);
        this.jobs = [...this.jobs, ...res.jobs.filter((job) => !this.jobs.some((j) => j.id === job.id))];
        toast(`已加入書架，並開始下載 ${res.jobs.reduce((n, j) => n + j.total, 0)} 章`);
      } else {
        await api.addRemote(this.rid, this.sid, r.value, update);
        toast("已加入書架");
      }
      await this.load(false);
    } catch (e) {
      showError(e);
    }
  }

  // copyLink shows the link that makes a bookshelf series follow this
  // series: pasted in its manage mode, next to 追蹤.
  private copyLink = () => {
    const s = this.series!;
    void copyDialog(
      "複製追蹤連結",
      "到書架上的系列按「管理」，在「追蹤」按「＋ 新增追蹤」，貼上這串文字。",
      api.remoteLink(this.rid, this.sid),
      `之後這部作品新增的${bookWord(s)}，會自動在那個系列建立，並可選擇是否自動下載。也可以在某一${bookWord(s)}的「🔗 新增來源」貼上，把書架上既有的一${bookWord(s)}連結到這裡。`,
    );
  };

  // addBook adds to the bookshelf series of this series a book linked to
  // book bid, its chapters online.
  private async addBook(bid: string, title: string) {
    const s = this.series!;
    if (!s.local || this.addingBook) return;
    this.addingBook = bid;
    try {
      await api.createBook(s.local, "", "", { source: this.rid, id: this.sid, book: bid });
      toast(`已把「${title}」加入書架`);
      await this.load(false);
    } catch (e) {
      showError(e);
    } finally {
      this.addingBook = "";
    }
  }

  // copyBookLink shows the link of one book of this series: pasted when
  // adding a book to a bookshelf series, the new book follows it.
  private copyBookLink(book: string, title: string) {
    void copyDialog(
      `複製「${title}」的連結`,
      "到書架上的系列按「管理」→「＋ 新增本」，貼到「線上的本」欄位。",
      api.remoteBookLink(this.rid, this.sid, book),
      "會新增一本連結到這裡，可選擇追更或自動下載新章節；現有的章節可在系列頁線上閱讀或下載。",
    );
  }

  private async addToShelf() {
    const s = this.series!;
    const w = bookWord(s);
    const hint = `會帶入名稱、作者、標籤、簡介與封面。都沒有勾選時先建立空的系列，下載章節時才會建立那一${w}；追更時，之後來源新增的${w}也會建立，新章節要不要下載則看「自動下載新章節」。`;
    await this.createLocal(s.type === "novel" ? "建立新的小說系列" : "建立新的漫畫系列", hint);
  }

  private async toggleFinished(c: RemoteChapter) {
    try {
      await api.setRemoteFinished(this.rid, this.sid, c.id, !c.finished);
      await this.load(false);
    } catch (e) {
      showError(e);
    }
  }

  private renderJobs() {
    const jobs = this.jobs.filter((j) => j.source === this.rid && j.series === this.sid && (j.state === "queued" || j.state === "running" || j.state === "waiting" || j.state === "failed"));
    return jobs.map((j) => {
      const pct = j.total ? Math.round(((j.done + j.failed) / j.total) * 100) : 0;
      const label = { queued: "排隊中", running: "下載中", waiting: "等待重試", failed: "失敗", done: "完成", cancelled: "已取消" }[j.state];
      return html`<div class="card job ${j.state}">
        <div class="row"><b>${label}：${(this.series?.books.length ?? 0) > 1 ? `${j.name}・` : ""}${j.done} / ${j.total} 章</b>
          ${j.state === "failed"
            ? html`<span class="error">${j.error}</span>`
            : html`<span class="row">
                ${j.state === "waiting" ? html`<button class="btn sm" @click=${() => api.retryDownload(j.id).catch(showError)}>立即重試</button>` : ""}
                <button class="btn sm" @click=${() => api.cancelDownload(j.id).catch(showError)}>取消</button>
              </span>`}
        </div>
        <div class="bar"><i style=${`width:${pct}%`}></i></div>
        ${j.current ? html`<div class="hint">${j.current}</div>` : ""}
        ${j.state === "waiting" && j.error
          ? html`<div class="hint">${j.retryAt ? `${new Date(j.retryAt).toLocaleTimeString("zh-TW", { hour: "2-digit", minute: "2-digit" })} 會再試一次・` : ""}${j.error}</div>`
          : ""}
      </div>`;
    });
  }

  private readHref(s: RemoteSeries, uid: string, page = 0): string {
    return s.type === "novel" ? remoteNovelHref(this.rid, this.sid, uid) : remoteReadHref(this.rid, this.sid, uid, page);
  }

  private renderChapter(s: RemoteSeries, c: RemoteChapter) {
    const p = s.progress;
    const cur = p?.unit === c.id;
    const comic = s.type !== "novel";
    const up = uploaded(c);
    const tip = up ? `${c.title}\n上傳：${up.full}` : c.title;
    const extra = html`${up ? html`<span class="d">${up.date}</span>` : ""}${c.downloaded ? html`<small title="已下載到書架">⬇</small>` : ""}`;
    if (this.picking) {
      return html`<label class="unit ${c.downloaded ? "done" : ""}">
        <input type="checkbox" ?disabled=${!!c.downloaded} .checked=${!!c.downloaded || this.picked.has(c.id)} @change=${() => this.toggle(c)} />
        <span class="t" title=${tip}>${c.title}</span>${extra}
      </label>`;
    }
    const cls = `unit ${cur ? "cur" : c.finished ? "read" : ""}`;
    return html`<a class=${cls} href=${this.readHref(s, c.id, cur ? p!.page : 0)} title=${tip}
      @contextmenu=${(e: Event) => {
        e.preventDefault();
        this.toggleFinished(c);
      }}>
      <span class="t">${cur ? "▶ " : ""}${c.title}</span>${extra}${c.finished ? "✓" : cur && comic ? `p.${p!.page + 1}` : ""}
    </a>`;
  }

  private renderActions(s: RemoteSeries) {
    const first = s.chapters[0];
    if (!first) return "";
    const p = s.progress;
    const cur = p && s.chapters.find((c) => c.id === p.unit);
    if (!cur || !p) {
      return html`<div class="actions"><a class="btn primary" href=${this.readHref(s, first.id)}>▶ 開始閱讀</a></div>`;
    }
    const book = s.books.length > 1 ? s.books.find((b) => b.id === cur.book) : undefined;
    const where = `${book ? `${book.title} ` : ""}${cur.title}${s.type === "novel" ? "" : ` p.${p.page + 1}`}`;
    return html`<div class="actions">
      <a class="btn primary" href=${this.readHref(s, cur.id, p.page)}><span>▶ 繼續閱讀：${where}</span></a>
      <a class="btn" href=${this.readHref(s, first.id)}>從頭開始</a>
    </div>`;
  }

  override render() {
    const back = href("explore", this.rid);
    const crumbs: Crumb[] = [
      { label: "探索", href: href("explore") },
      { label: this.series?.source.name || this.rid, href: back },
    ];
    if (this.error) {
      return html`<div class="topbar"><lorek-nav .crumbs=${crumbs} .fallback=${back}></lorek-nav></div><div class="empty">${this.error}</div>`;
    }
    const s = this.series;
    if (!s) return html`<div class="topbar"><lorek-nav .crumbs=${crumbs} .fallback=${back}></lorek-nav></div><div class="spinner">載入中…（第一次開啟會向來源網站取得章節）</div>`;
    const groups = s.books.map((b) => ({ ...b, chapters: s.chapters.filter((c) => c.book === b.id) }));
    if (this.newestFirst) {
      groups.reverse();
      for (const g of groups) g.chapters.reverse();
    }
    const canDownload = downloadable(s);
    const downloaded = s.chapters.filter((c) => c.downloaded).length;
    const finished = s.chapters.filter((c) => c.finished).length;
    return html`<div class="topbar">
        <lorek-nav .crumbs=${[...crumbs, { label: s.name }]} .fallback=${back}></lorek-nav>
        <div class="grow"></div>
        <lorek-downloads></lorek-downloads>
      </div>
      <div class="wrap ${this.picking ? "with-bar" : ""}">
        <div class="detail">
          <lorek-cover .name=${s.name} .src=${api.remoteCoverURL(this.rid, this.sid)}></lorek-cover>
          <div class="info">
            <div class="dhead">
              <h1 class="grow">${s.name}</h1>
              ${canDownload
                ? html`<button class="btn" title=${`複製這部作品的連結，到書架上的系列追蹤它的新${bookWord(s)}`} @click=${this.copyLink}>🔗<span class="d-only">&nbsp;複製連結</span></button>`
                : ""}
              <button class="btn" ?disabled=${this.refreshing} @click=${() => this.load(true)} title="重新向來源取得章節">⟳<span class="d-only">&nbsp;${this.refreshing ? "更新中…" : "更新"}</span></button>
            </div>
            <dl class="kv">
              ${s.authors.length ? html`<dt>作者</dt><dd>${s.authors.map((a) => html`<span class="chip">${a}</span>`)}</dd>` : ""}
              ${s.tags.length ? html`<dt>標籤</dt><dd>${s.tags.map((t) => html`<span class="chip">${t}</span>`)}</dd>` : ""}
              <dt>狀態</dt>
              <dd>
                <span class="badge ${s.status}">${s.status === "completed" ? "完結" : "連載"}</span>
                <span class="muted">${s.chapters.length} 章${finished ? `・已讀 ${finished}` : ""}</span>
              </dd>
              ${canDownload
                ? html`<dt>書架</dt>
                    <dd>
                      ${s.local
                        ? html`<a href=${href("series", s.local)}>已下載 ${downloaded} 章，在書架開啟 →</a>`
                        : html`<span class="muted">尚未加入</span> <button class="btn sm primary" @click=${this.addToShelf}>＋ 加入書架</button>`}
                    </dd>`
                : ""}
              ${s.url ? html`<dt>原網站</dt><dd><a href=${s.url} target="_blank" rel="noopener noreferrer">開啟 ↗</a></dd>` : ""}
            </dl>
            ${s.summary
              ? html`<p class="summary" @click=${(e: Event) => (e.currentTarget as HTMLElement).classList.toggle("open")}>${s.summary}</p>`
              : ""}
            ${this.renderActions(s)}
          </div>
        </div>
        ${this.renderJobs()}
        <div class="listbar">
          <span class="muted">${s.chapters.length} 章${groups.length > 1 ? `・${groups.length} ${bookWord(s)}` : ""}</span>
          <div class="grow"></div>
          <button class="btn sm" title="章節的排列順序" @click=${() => {
              this.newestFirst = !this.newestFirst;
              localStorage.setItem("lorek.remote.newest", this.newestFirst ? "1" : "0");
            }}>${this.newestFirst ? "新→舊" : "舊→新"}</button>
          ${s.local && canDownload && s.chapters.length && !this.picking
            ? html`<button class="btn sm primary" @click=${() => (this.picking = true)}>⬇ 下載章節</button>`
            : ""}
        </div>
        ${groups.map(
          (g) => html`<div class="card vol">
            <div class="vol-head">
              <h3>${groups.length > 1 ? g.title : "章節"}</h3>
              ${canDownload
                ? html`<button class="btn sm ghost" title="複製這一本的連結，到書架上的系列新增一本追蹤它" @click=${() => this.copyBookLink(g.id, groups.length > 1 ? g.title : s.name)}>🔗 複製連結</button>`
                : ""}
              ${s.local && canDownload && !s.books.find((b) => b.id === g.id)?.local
                ? html`<button class="btn sm" ?disabled=${this.addingBook === g.id} title=${`在書架上的系列新增這一${bookWord(s)}，章節先不下載`} @click=${() => this.addBook(g.id, g.title)}>
                    ${this.addingBook === g.id ? "加入中…" : "＋ 加入書架"}
                  </button>`
                : ""}
              ${this.picking && groups.length > 1 && g.chapters.some((c) => !c.downloaded)
                ? html`<button class="btn sm" @click=${() => this.pickBook(g.id)}>選這一${bookWord(s)}</button>`
                : ""}
            </div>
            ${g.chapters.length
              ? html`<div class="units">${g.chapters.map((c) => this.renderChapter(s, c))}</div>`
              : html`<div class="empty">沒有章節</div>`}
          </div>`,
        )}
        ${groups.length ? "" : html`<div class="card vol"><div class="empty">來源沒有章節</div></div>`}
        <p class="hint">在章節上按右鍵（長按）可切換已讀。</p>
      </div>
      ${this.picking ? this.renderPickBar(s) : ""}`;
  }
}

// uploaded is when a chapter was uploaded to the original site, if the
// source tells: the date to show and the full time for its tooltip.
function uploaded(c: RemoteChapter): { date: string; full: string } | null {
  if (!c.uploaded) return null;
  const t = new Date(c.uploaded);
  if (Number.isNaN(t.getTime()) || t.getFullYear() < 1990) return null;
  const pad = (n: number) => String(n).padStart(2, "0");
  const date = `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
  return { date, full: `${date} ${pad(t.getHours())}:${pad(t.getMinutes())}` };
}
