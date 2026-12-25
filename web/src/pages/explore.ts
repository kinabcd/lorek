import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { BrowseMode, Catalog, Category, RemoteItem, SourceConfig, SourceType, Summary } from "../api.ts";
import { confirmCheckDialog, confirmDialog, isShortcut } from "../components/dialog.ts";
import { updateModeChecks, updateModeOfChecks } from "../components/update-mode.ts";
import { openSourceForm } from "../components/source-form.ts";
import { href } from "../router.ts";
import { bottomBar, theme } from "../styles.ts";
import { onSeriesEvent } from "../events.ts";
import { showError, toast } from "../toast.ts";
import "../components/cover.ts";
import "../components/downloads.ts";
import "../components/nav.ts";

type Tab = "library" | "browse";

interface Results {
  items: RemoteItem[];
  hasMore: boolean;
  page: number;
}

// Results of recent queries, so going back from a series shows the same list
// without loading it again.
const cache = new Map<string, Results>();
const catalogCache = new Map<string, { catalogs: Catalog[]; categories: Category[] }>();
const lastCatalog = "lorek.explore.catalog";
const hideLocalKey = "lorek.explore.hideLocal";
// whether "download every chapter" was ticked last time series were added;
// shared with the online series page
const downloadAllKey = "lorek.remote.downloadAll";

export function remoteSeriesHref(rid: string, sid: string): string {
  return href("remote", rid, "series", sid);
}

// forget drops what is cached about a source after its settings change.
function forget(rid: string) {
  catalogCache.delete(rid);
  for (const k of cache.keys()) if (k.startsWith(rid + "?")) cache.delete(k);
}

type Status = { ok: true; text: string } | { ok: false; text: string } | null;

// The explore page (spec §8.2). Without rid it lists the online sources,
// which are added, edited and removed here; with rid it shows the reading
// history, the library and the catalogs of that source.
@customElement("lorek-explore")
export class LorekExplore extends LitElement {
  @property() accessor rid = "";
  @property({ attribute: false }) accessor query = new URLSearchParams();

  @state() accessor sources: SourceConfig[] | null = null;
  @state() accessor types: SourceType[] = [];
  @state() accessor status: Record<string, Status> = {};
  // the bookshelf, to count the series linked to each source
  @state() accessor shelf: Summary[] | null = null;
  @state() accessor catalogs: Catalog[] = [];
  @state() accessor categories: Category[] = [];
  @state() accessor results: Results | null = null;
  @state() accessor loading = false;
  @state() accessor error = "";
  @state() accessor text = "";
  // hide series already on the bookshelf from the library and browse lists
  @state() accessor hideLocal = localStorage.getItem(hideLocalKey) === "1";
  // multi-select: the picked series, or null when not selecting
  @state() accessor selected: Set<string> | null = null;
  // progress of adding the picked series, while it runs
  @state() accessor adding = "";

  static override styles = [
    theme,
    bottomBar,
    css`
      .controls {
        display: flex;
        flex-wrap: wrap;
        gap: 10px;
        align-items: center;
        margin: 16px 0;
      }
      .controls select {
        max-width: 260px;
      }
      .search {
        display: flex;
        gap: 8px;
        flex: 1;
        min-width: 220px;
      }
      .search input {
        flex: 1;
      }
      .chips {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        margin-bottom: 16px;
      }
      .grid {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
        gap: 20px 16px;
      }
      .book {
        min-width: 0;
        color: inherit;
      }
      .book .title {
        margin-top: 8px;
        font-weight: 600;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .book .meta {
        display: flex;
        gap: 6px;
        align-items: center;
        margin-top: 4px;
        font-size: 12px;
        color: var(--c-muted);
        min-width: 0;
        overflow: hidden;
        white-space: nowrap;
      }
      .book.pick {
        cursor: pointer;
        position: relative;
      }
      .book.pick.dim {
        opacity: 0.4;
        cursor: default;
      }
      .book .tick {
        position: absolute;
        top: 6px;
        left: 6px;
        z-index: 1;
        width: 22px;
        height: 22px;
        border-radius: 50%;
        border: 2px solid #fff;
        background: rgba(0, 0, 0, 0.35);
        box-shadow: 0 1px 4px rgba(0, 0, 0, 0.4);
        display: grid;
        place-items: center;
        color: #fff;
        font-size: 13px;
        font-weight: 700;
      }
      .book.on .tick {
        background: var(--c-accent);
        border-color: var(--c-accent);
      }
      .book.on lorek-cover {
        outline: 3px solid var(--c-accent);
        outline-offset: 2px;
        border-radius: 6px;
      }
      .badge.local {
        background: var(--c-ok-bg);
        color: var(--c-ok);
      }
      .more {
        display: flex;
        justify-content: center;
        margin-top: 24px;
      }
      .sources {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
        gap: 14px;
        margin-top: 16px;
      }
      .src {
        display: grid;
        gap: 8px;
        padding: 16px 18px;
        color: inherit;
        transition: border-color 0.15s;
      }
      a.src:hover {
        border-color: var(--c-accent);
      }
      .src .name {
        font-size: 16px;
        font-weight: 600;
        overflow-wrap: anywhere;
      }
      .src .url {
        font-size: 12px;
        color: var(--c-muted);
        overflow-wrap: anywhere;
      }
      .src .st {
        font-size: 13px;
        color: var(--c-muted);
      }
      .src .st.ok {
        color: var(--c-ok);
      }
      .src .st.bad {
        color: var(--c-danger);
      }
      .src .acts {
        display: flex;
        flex-wrap: wrap;
        gap: 8px;
        margin-top: 4px;
      }
      .add {
        display: grid;
        place-items: center;
        min-height: 120px;
        border: 1px dashed var(--c-border-strong);
        border-radius: 10px;
        background: none;
        color: var(--c-muted);
        font: inherit;
        cursor: pointer;
      }
      .add:hover {
        color: var(--c-accent);
        border-color: var(--c-accent);
      }
      @media (max-width: 640px) {
        .controls {
          margin: 12px 0;
        }
        /* The buttons share the first line, never narrower than their text;
           the catalog and the search have a line each. */
        .controls .seg {
          flex: 1 0 auto;
          display: flex;
          order: -1;
        }
        .controls .seg button {
          flex: 1 0 auto;
          padding: 6px 10px;
        }
        .controls select,
        .controls .search {
          max-width: none;
          flex: 1 0 100%;
        }
        .chips {
          flex-wrap: nowrap;
          overflow-x: auto;
          margin: 0 -12px 14px;
          padding: 0 12px;
          scrollbar-width: none;
        }
        .chips > * {
          flex: none;
        }
        .grid {
          grid-template-columns: repeat(3, minmax(0, 1fr));
          gap: 14px 10px;
        }
        lorek-cover {
          --cover-font: 12px;
        }
        .book .title {
          font-size: 13px;
          margin-top: 6px;
        }
        .book .meta {
          font-size: 11px;
        }
      }
    `,
  ];

  private unsubscribe?: () => void;
  private linksTimer = 0;

  override connectedCallback(): void {
    super.connectedCallback();
    document.title = "探索 - Lorek";
    window.addEventListener("keydown", this.onKey);
    this.loadSources();
    // Series added to or removed from the bookshelf change the 書架 marks.
    this.unsubscribe = onSeriesEvent((ev) => {
      if (ev.op === "update") return;
      clearTimeout(this.linksTimer);
      this.linksTimer = window.setTimeout(() => this.refreshLinks(), 400);
    });
  }

  override disconnectedCallback(): void {
    window.removeEventListener("keydown", this.onKey);
    this.unsubscribe?.();
    clearTimeout(this.linksTimer);
    super.disconnectedCallback();
  }

  // refreshLinks brings the 書架 marks of the lists shown and cached for
  // this source up to date.
  private async refreshLinks() {
    const rid = this.rid;
    if (!rid) return this.loadShelf();
    let links: Record<string, string>;
    try {
      links = await api.remoteLinks(rid);
    } catch {
      return;
    }
    if (rid !== this.rid) return;
    const fix = <T extends { id: string; local: string }>(items: T[]) => items.map((it) => ((links[it.id] ?? "") === it.local ? it : { ...it, local: links[it.id] ?? "" }));
    for (const [k, r] of cache) if (k.startsWith(rid + "?")) cache.set(k, { ...r, items: fix(r.items) });
    const cur = cache.get(this.key());
    if (this.results && cur) this.results = cur;
  }

  private async loadSources() {
    try {
      this.sources = await api.getSources();
      if (!this.rid) this.checkAll();
      // Only for showing the type names; the plugins are running by now.
      api.getSourceTypes().then((t) => (this.types = t), () => {});
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private loadShelf() {
    api.listSeries().then((l) => (this.shelf = l), () => {});
  }

  // checkAll shows whether each source answers, reusing the catalog list,
  // and how many series are linked to it.
  private checkAll() {
    this.loadShelf();
    for (const src of this.sources ?? []) {
      const id = src.id;
      const cached = catalogCache.get(id);
      if (cached) {
        this.status = { ...this.status, [id]: { ok: true, text: `✓ ${cached.catalogs.length} 個目錄` } };
        continue;
      }
      this.status = { ...this.status, [id]: null };
      api.remoteCatalogs(id).then(
        (c) => {
          catalogCache.set(id, c);
          this.status = { ...this.status, [id]: { ok: true, text: `✓ ${c.catalogs.length} 個目錄` } };
        },
        (e) => (this.status = { ...this.status, [id]: { ok: false, text: `✗ ${e instanceof Error ? e.message : String(e)}` } }),
      );
    }
  }

  private async editSource(index: number) {
    const before = this.sources ?? [];
    const list = await openSourceForm(before, index);
    if (!list) return;
    const id = index >= 0 ? before[index]!.id : list.at(-1)!.id;
    forget(id);
    this.sources = list;
    toast(index >= 0 ? "已儲存" : "已新增來源");
    this.checkAll();
  }

  private async removeSource(index: number) {
    const src = this.sources![index]!;
    const ok = await confirmDialog("移除來源", `確定要移除「${src.name}」嗎？已下載到書架的漫畫不受影響，這個來源的線上閱讀進度會保留在資料夾中。`, { danger: true, ok: "移除" });
    if (!ok) return;
    try {
      this.sources = await api.putSources(this.sources!.filter((_, i) => i !== index));
      forget(src.id);
      toast("已移除");
    } catch (e) {
      showError(e);
    }
  }

  private get tab(): Tab {
    const t = this.query.get("tab");
    return t === "library" ? t : "browse";
  }

  private get mode(): BrowseMode {
    const m = this.query.get("mode");
    return m === "latest" || m === "search" ? m : "popular";
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("rid") && !this.rid) {
      this.error = "";
      if (this.sources) this.checkAll();
    }
    if (!this.rid) return;
    if (changed.has("rid")) {
      this.catalogs = [];
      this.categories = [];
      this.loadCatalogs();
    }
    if (changed.has("rid") || changed.has("query")) {
      if (!this.adding) this.selected = null;
      this.text = this.query.get("q") ?? "";
      this.load();
    }
  }

  private async loadCatalogs() {
    const rid = this.rid;
    try {
      let c = catalogCache.get(rid);
      if (!c) {
        c = await api.remoteCatalogs(rid);
        catalogCache.set(rid, c);
      }
      if (rid !== this.rid) return;
      this.catalogs = c.catalogs;
      this.categories = c.categories;
      this.pickCatalog();
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  // pickCatalog opens the catalog used last time when the browse tab has none
  // chosen. It reports whether it changed the address.
  private pickCatalog(): boolean {
    if (this.tab !== "browse" || this.query.get("catalog") || !this.catalogs.length) return false;
    const saved = localStorage.getItem(`${lastCatalog}.${this.rid}`);
    const id = this.catalogs.find((x) => x.id === saved)?.id ?? this.catalogs[0]!.id;
    this.go({ catalog: id }, true);
    return true;
  }

  private key(): string {
    return `${this.rid}?${this.query}`;
  }

  private async load() {
    this.error = "";
    const rid = this.rid;
    const tab = this.tab;
    const key = this.key();
    const cached = cache.get(key);
    if (cached) {
      this.results = cached;
      this.refreshLinks();
      return;
    }
    this.results = null;
    if (this.pickCatalog()) return;
    if (tab === "browse" && (!this.query.get("catalog") || (this.mode === "search" && !this.query.get("q")))) return;
    await this.fetchPage(1);
  }

  private async fetchPage(page: number) {
    const key = this.key();
    const tab = this.tab;
    this.loading = true;
    try {
      const r = await api.remoteBrowse(this.rid, {
        mode: tab === "library" ? "library" : this.mode,
        catalog: this.query.get("catalog") ?? "",
        category: this.query.get("category") ?? "",
        q: this.query.get("q") ?? "",
        page,
      });
      if (key !== this.key()) return;
      const prev = page > 1 && this.results ? this.results.items : [];
      const seen = new Set(prev.map((x) => x.id));
      this.results = { items: [...prev, ...r.items.filter((x) => !seen.has(x.id))], hasMore: r.hasMore, page };
      cache.set(key, this.results);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.loading = false;
    }
  }

  // go changes the query of the explore address.
  private go(patch: Record<string, string>, replace = false) {
    const q = new URLSearchParams(this.query);
    for (const [k, v] of Object.entries(patch)) {
      if (v) q.set(k, v);
      else q.delete(k);
    }
    const h = `${href("explore", this.rid)}?${q}`;
    if (replace) location.replace(h);
    else location.hash = h;
  }

  private search(e: Event) {
    e.preventDefault();
    const q = this.text.trim();
    cache.delete(`${this.rid}?${this.query}`);
    this.go({ mode: "search", q });
  }

  private card(rid: string, id: string, name: string, meta: unknown, local = "") {
    const sel = this.selected;
    if (sel) {
      const on = sel.has(id);
      return html`<div class="book pick ${on ? "on" : ""} ${local ? "dim" : ""}" title=${local ? "已在書架" : ""}
          @click=${() => !local && !this.adding && this.togglePick(id)}>
        ${local ? "" : html`<span class="tick">${on ? "✓" : ""}</span>`}
        <lorek-cover .name=${name} .src=${api.remoteCoverURL(rid, id)}></lorek-cover>
        <div class="title" title=${name}>${name}</div>
        <div class="meta">${meta}</div>
      </div>`;
    }
    return html`<a class="book" href=${remoteSeriesHref(rid, id)}>
      <lorek-cover .name=${name} .src=${api.remoteCoverURL(rid, id)}></lorek-cover>
      <div class="title" title=${name}>${name}</div>
      <div class="meta">${meta}</div>
    </a>`;
  }

  private unpick = () => {
    if (!this.adding) this.selected = null;
  };

  // Esc drops what is picked.
  private onKey = (e: KeyboardEvent) => {
    if (this.selected && isShortcut(e, "Escape")) this.unpick();
  };

  private togglePick(id: string) {
    const s = new Set(this.selected);
    if (s.has(id)) s.delete(id);
    else s.add(id);
    this.selected = s;
  }

  // pickable are the loaded series that can be picked: not on the shelf,
  // and shown.
  private pickable(): string[] {
    return (this.results?.items ?? []).filter((it) => !it.local).map((it) => it.id);
  }

  // addPicked puts every picked series on the bookshelf, one after another,
  // downloading all of its chapters when that box is ticked.
  private async addPicked() {
    const ids = [...(this.selected ?? [])];
    if (!ids.length) return;
    const rid = this.rid;
    const src = this.sources?.find((x) => x.id === rid);
    const def = src?.noAutoUpdate ? "off" : src?.noAutoDownload ? "catalog" : "download";
    const r = await confirmCheckDialog(
      `加入 ${ids.length} 部到書架`,
      "每一部各建立一個新的系列，帶入名稱、作者、標籤、簡介與封面。",
      [
        { label: "下載所有章節", checked: localStorage.getItem(downloadAllKey) === "1" },
        ...updateModeChecks(def, 1),
      ],
      { ok: "加入書架" },
    );
    if (!r) return;
    const all = !!r.checks[0];
    const update = updateModeOfChecks(r.checks[1], r.checks[2]);
    localStorage.setItem(downloadAllKey, all ? "1" : "");
    let ok = 0;
    const failed: string[] = [];
    const names = new Map((this.results?.items ?? []).map((it) => [it.id, it.name]));
    for (const [i, id] of ids.entries()) {
      this.adding = `加入中 ${i + 1}/${ids.length}…`;
      try {
        if (all) await api.downloadAll(rid, id, update);
        else await api.addRemote(rid, id, "", update);
        ok++;
      } catch (e) {
        failed.push(`${names.get(id) ?? id}：${e instanceof Error ? e.message : String(e)}`);
      }
    }
    this.adding = "";
    this.selected = null;
    await this.refreshLinks();
    if (failed.length) showError(new Error(`${ok} 部已加入，${failed.length} 部失敗：\n${failed.join("\n")}`));
    else toast(all ? `已加入書架並開始下載 ${ok} 部` : `已加入書架 ${ok} 部`);
  }

  private renderPickbar() {
    const sel = this.selected;
    if (!sel) return "";
    const all = this.pickable();
    const allOn = all.length > 0 && all.every((id) => sel.has(id));
    return html`<div class="bottom-bar"><div class="inner">
        <span class="count" role="status">${this.adding || `已選 ${sel.size} 部`}</span>
        <button class="btn sm" ?disabled=${!!this.adding || !all.length}
          @click=${() => (this.selected = allOn ? new Set() : new Set([...sel, ...all]))}>${allOn ? "全不選" : "全選已載入"}</button>
        <span class="muted hint">點選要加入書架的作品</span>
        <div class="grow"></div>
        <button class="btn sm" ?disabled=${!!this.adding || !sel.size} @click=${this.addPicked}>加入書架…</button>
        <button class="btn sm primary" title="取消選取（Esc）" ?disabled=${!!this.adding} @click=${this.unpick}>取消選取</button>
      </div></div>`;
  }

  private pickChip() {
    return html`<span class="chip ${this.selected ? "on" : ""}" @click=${() => !this.adding && (this.selected = this.selected ? null : new Set())}>☑ 選取</span>`;
  }

  private toggleHideLocal() {
    this.hideLocal = !this.hideLocal;
    localStorage.setItem(hideLocalKey, this.hideLocal ? "1" : "");
  }

  private hideLocalChip() {
    return html`<span class="chip ${this.hideLocal ? "on" : ""}" @click=${this.toggleHideLocal}>${this.hideLocal ? "✓ " : ""}隱藏已在書架</span>`;
  }

  private renderItems() {
    const r = this.results;
    if (!r) {
      if (this.tab === "browse" && this.mode === "search" && !this.query.get("q")) return html`<div class="empty">輸入關鍵字搜尋</div>`;
      return this.loading || !this.error ? html`<div class="spinner">載入中…</div>` : "";
    }
    const items = this.hideLocal ? r.items.filter((it) => !it.local) : r.items;
    const hidden = r.items.length - items.length;
    if (!r.items.length) return html`<div class="empty">沒有結果</div>`;
    return html`${hidden ? html`<div class="muted" style="font-size:12px;margin-bottom:10px">已隱藏 ${hidden} 部已在書架的作品</div>` : ""}
      ${!items.length && !r.hasMore ? html`<div class="empty">全部都已在書架</div>` : ""}
      <div class="grid">
        ${items.map((it) =>
          this.card(this.rid, it.id, it.name, html`
            ${it.local ? html`<span class="badge local">書架</span>` : ""}
            ${it.inLibrary && this.tab !== "library" ? html`<span class="badge kind">書庫</span>` : ""}
            <span>${it.authors.join("、")}</span>`, it.local),
        )}
      </div>
      ${r.hasMore
        ? html`<div class="more"><button class="btn" ?disabled=${this.loading} @click=${() => this.fetchPage(r.page + 1)}>${this.loading ? "載入中…" : "載入更多"}</button></div>`
        : ""}`;
  }

  private renderControls() {
    const tab = this.tab;
    const tabs: [Tab, string][] = [["browse", "來源"], ["library", "書庫"]];
    const tabSeg = html`<div class="seg">
      ${tabs.map(([t, l]) => html`<button class=${tab === t ? "on" : ""} @click=${() => this.go({ tab: t === "browse" ? "" : t, category: "" })}>${l}</button>`)}
    </div>`;
    if (tab === "library") {
      return html`<div class="controls">${tabSeg}${this.hideLocalChip()}${this.pickChip()}</div>
        ${this.categories.length > 1
          ? html`<div class="chips">
              <span class="chip ${!this.query.get("category") ? "on" : ""}" @click=${() => this.go({ category: "" }, true)}>全部</span>
              ${this.categories.map(
                (c) => html`<span class="chip ${this.query.get("category") === c.id ? "on" : ""}" @click=${() => this.go({ category: c.id }, true)}>${c.name}</span>`,
              )}
            </div>`
          : ""}`;
    }
    if (tab === "browse") {
      const catalog = this.catalogs.find((c) => c.id === this.query.get("catalog"));
      const modes: [BrowseMode, string][] = [["popular", "熱門"], ["latest", "最新"], ["search", "搜尋"]];
      return html`<div class="controls">
        ${tabSeg}
        <select class="input" @change=${(e: Event) => {
          const id = (e.target as HTMLSelectElement).value;
          localStorage.setItem(`${lastCatalog}.${this.rid}`, id);
          const latest = this.catalogs.find((c) => c.id === id)?.latest;
          const mode = this.mode === "search" || (this.mode === "latest" && latest) ? this.mode : "";
          this.go({ catalog: id, mode });
        }}>
          ${this.catalogs.map((c) => html`<option value=${c.id} ?selected=${c.id === catalog?.id}>${c.name}${c.nsfw ? " 🔞" : ""}</option>`)}
        </select>
        <div class="seg">
          ${modes
            .filter(([m]) => m !== "latest" || catalog?.latest)
            .map(([m, l]) => html`<button class=${this.mode === m ? "on" : ""} @click=${() => this.go({ mode: m === "popular" ? "" : m })}>${l}</button>`)}
        </div>
        <form class="search" @submit=${this.search}>
          <input class="input" type="search" placeholder="搜尋這個來源" .value=${this.text}
            @input=${(e: Event) => (this.text = (e.target as HTMLInputElement).value)} />
          <button class="btn">搜尋</button>
        </form>
        ${this.hideLocalChip()}${this.pickChip()}
      </div>`;
    }
    return html`<div class="controls">${tabSeg}</div>`;
  }

  // describe is the type of a source and its settings that are not secret.
  private describe(src: SourceConfig): string {
    const t = this.types.find((x) => x.id === src.type);
    const parts = [t?.name ?? src.type];
    for (const f of t?.settings ?? []) {
      const v = src.settings?.[f.key];
      if (f.type !== "password" && v && v !== api.KEEP_PASSWORD) parts.push(v);
    }
    return parts.join(" ・ ");
  }

  private renderSources() {
    const list = this.sources;
    if (!list) return this.error ? "" : html`<div class="spinner">載入中…</div>`;
    const known = list.map((src) => src.id);
    const orphans = this.shelf?.filter((s) => api.linkedRemoved(s, known)).length;
    // the series whose source is gone, when there are any
    const removed = orphans
      ? html`<a class="card src" href=${api.shelfOf(api.removedSources)}>
          <div class="name">已移除的來源</div>
          <div class="url">這些系列連結的來源已不在設定中，無法檢查更新或下載</div>
          <div class="acts"><span class="btn sm">已連結的系列 ${orphans}</span></div>
        </a>`
      : "";
    if (!list.length) {
      return html`<div class="empty">
        還沒有線上來源。<br />加入來源（例如 Suwayomi 伺服器）後，就能在這裡瀏覽、線上閱讀並下載漫畫到書架。<br /><br />
        <button class="btn primary" @click=${() => this.editSource(-1)}>＋ 新增來源</button>
      </div>
      ${removed ? html`<div class="sources">${removed}</div>` : ""}`;
    }
    const stop = (e: Event) => {
      e.preventDefault();
      e.stopPropagation();
    };
    return html`<div class="sources">
      ${list.map((src, i) => {
        const st = this.status[src.id];
        const linked = this.shelf?.filter((s) => api.linkedTo(s, src.id)).length;
        return html`<a class="card src" href=${href("explore", src.id)}>
          <div class="name">${src.name}</div>
          <div class="url">${this.describe(src)}</div>
          <div class="st ${st ? (st.ok ? "ok" : "bad") : ""}">${st ? st.text : "連線中…"}</div>
          <div class="acts">
            <button class="btn sm" title="在書架上顯示連結到這個來源的系列" ?disabled=${linked === 0}
              @click=${(e: Event) => (stop(e), (location.hash = api.shelfOf(src.id)))}>已連結的系列${linked === undefined ? "" : ` ${linked}`}</button>
            <button class="btn sm" @click=${(e: Event) => (stop(e), this.editSource(i))}>編輯</button>
            <button class="btn sm danger" @click=${(e: Event) => (stop(e), this.removeSource(i))}>移除</button>
          </div>
        </a>`;
      })}
      ${removed}
      <button class="add" @click=${() => this.editSource(-1)}>＋ 新增來源</button>
    </div>`;
  }

  override render() {
    const src = this.sources?.find((r) => r.id === this.rid);
    const top = html`<div class="topbar">
      <lorek-nav
        .crumbs=${this.rid ? [{ label: "探索", href: href("explore") }, { label: src?.name ?? this.rid }] : [{ label: "探索" }]}
        .fallback=${this.rid ? href("explore") : "#/"}
      ></lorek-nav>
      <div class="grow"></div>
      <lorek-downloads></lorek-downloads>
    </div>`;
    if (!this.rid) {
      return html`${top}
        <div class="wrap">
          <h1>探索</h1>
          ${this.error ? html`<div class="error" style="margin-top:12px">${this.error}</div>` : ""}
          ${this.renderSources()}
        </div>`;
    }
    if (this.sources && !src) {
      return html`${top}<div class="empty">找不到這個線上來源。<br /><br /><a class="btn" href=${href("explore")}>回探索</a></div>`;
    }
    return html`${top}
      <div class="wrap ${this.selected ? "with-bar" : ""}">
        <h1>${src?.name ?? ""}</h1>
        ${this.renderControls()}
        ${this.error ? html`<div class="error" style="margin-bottom:12px">${this.error}</div>` : ""}
        ${this.renderItems()}
      </div>
      ${this.renderPickbar()}`;
  }
}
