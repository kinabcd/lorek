import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { Kind, Summary } from "../api.ts";
import { confirmDialog, isShortcut } from "../components/dialog.ts";
import { openMerge } from "../components/merge-dialog.ts";
import { openSeriesForm } from "../components/series-form.ts";
import { loadConfig } from "../config.ts";
import { onSeriesEvent } from "../events.ts";
import { currentRoute, href, navigate, replaceRoute, replaceURL } from "../router.ts";
import { bottomBar, theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import "../components/cover.ts";
import "../components/downloads.ts";
import "../components/nav.ts";

type SortKey = "read" | "name" | "updated";

interface Filters {
  kind: Kind;
  status: "" | "ongoing" | "completed";
  sort: SortKey;
  // only series with units not read yet
  unread: boolean;
}

// TagFilter is the tags a series must all have (include) and must not have
// any of (exclude). It lasts for the browser tab's session, so the shelf
// opens with the defaults from the settings.
interface TagFilter {
  include: string[];
  exclude: string[];
}

const tagKey = "lorek.shelf.tags";

function loadTagFilter(): TagFilter | null {
  try {
    const v = JSON.parse(sessionStorage.getItem(tagKey) ?? "null");
    if (v && Array.isArray(v.include) && Array.isArray(v.exclude)) return { include: v.include, exclude: v.exclude };
  } catch {
    // ignore broken data
  }
  return null;
}

const sameTags = (a: string[], b: string[]) => a.length === b.length && a.every((t) => b.includes(t));

const storeKey = "lorek.shelf";

const noFilters: Filters = { kind: "", status: "", sort: "read", unread: false };

function loadFilters(): Filters {
  const def = noFilters;
  try {
    const { kind, status, sort, unread } = { ...def, ...JSON.parse(localStorage.getItem(storeKey) ?? "{}") };
    return { kind, status, sort, unread: unread === true };
  } catch {
    return def;
  }
}

@customElement("lorek-shelf")
export class LorekShelf extends LitElement {
  // source shows only the series linked to that online source (#/?source=),
  // or to one no longer there when it is api.removedSources.
  // All of them are shown at first: the other filters start empty, and are
  // not kept, so that the shelf is as it was once the source is dropped.
  @property() accessor source = "";
  // the names of the online sources, by ID, once known
  @state() accessor sourceNames: Record<string, string> | null = null;
  @state() accessor list: Summary[] | null = null;
  @state() accessor filters: Filters = loadFilters();
  // The search is kept in the address (#/?q=), so that coming back to the
  // shelf shows it again.
  @state() accessor query = currentRoute().query.get("q") ?? "";
  @state() accessor searchOpen = this.query !== "";
  @state() accessor sheet: Filters | null = null;
  @state() accessor allTags = false;
  // null until the defaults are known
  @state() accessor tagFilter: TagFilter | null = loadTagFilter();
  @state() accessor tagDefaults: TagFilter = { include: [], exclude: [] };
  // Selecting picks series instead of opening them, to merge or delete them.
  @state() accessor selecting = false;
  // the picked series IDs, in the order picked
  @state() accessor picked: string[] = [];
  // the picked series are being deleted
  @state() accessor deleting = false;

  static override styles = [
    theme,
    bottomBar,
    css`
      .head {
        display: flex;
        align-items: center;
        gap: 12px;
      }
      .filters {
        display: flex;
        flex-wrap: wrap;
        gap: 10px;
        align-items: center;
        margin: 16px 0;
      }
      .search {
        width: 220px;
      }
      .tags-row {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        margin-bottom: 18px;
        align-items: center;
      }
      .source-row {
        margin-bottom: 12px;
      }
      .source-row .chip {
        font: inherit;
        font-size: 13px;
        cursor: pointer;
        max-width: 100%;
        white-space: normal;
        overflow-wrap: anywhere;
      }
      .chip.ex {
        border-color: var(--c-danger, #d14343);
        color: var(--c-danger, #d14343);
        text-decoration: line-through;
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
      }
      .pick {
        cursor: pointer;
        user-select: none;
      }
      .pick .frame {
        position: relative;
      }
      .pick .mark {
        position: absolute;
        top: 6px;
        left: 6px;
        width: 26px;
        height: 26px;
        border-radius: 50%;
        border: 2px solid #fff;
        background: rgb(0 0 0 / 35%);
        color: #fff;
        display: grid;
        place-items: center;
        font-size: 13px;
        font-weight: 700;
        box-shadow: 0 1px 4px rgb(0 0 0 / 40%);
      }
      .pick.on .mark {
        background: var(--c-accent);
        border-color: var(--c-accent);
        color: var(--c-on-accent);
      }
      .pick.on lorek-cover {
        outline: 3px solid var(--c-accent);
        outline-offset: 2px;
        border-radius: 6px;
      }
      .book .meta .where {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .fab {
        position: fixed;
        right: 18px;
        bottom: calc(22px + env(safe-area-inset-bottom));
        width: 54px;
        height: 54px;
        border-radius: 50%;
        background: var(--c-accent);
        color: var(--c-on-accent);
        display: grid;
        place-items: center;
        font-size: 26px;
        border: 0;
        box-shadow: 0 6px 18px var(--c-shadow);
        z-index: 30;
        cursor: pointer;
      }
      .check {
        display: inline-flex;
        align-items: center;
        gap: 6px;
        cursor: pointer;
        white-space: nowrap;
        user-select: none;
      }
      .sheet-backdrop {
        position: fixed;
        inset: 0;
        background: var(--c-backdrop);
        z-index: 39;
      }
      .sheet {
        position: fixed;
        left: 0;
        right: 0;
        bottom: 0;
        z-index: 40;
        padding: 10px 18px calc(24px + env(safe-area-inset-bottom));
        display: grid;
        gap: 14px;
        border-radius: 14px 14px 0 0;
        box-shadow: 0 -10px 30px var(--c-shadow);
      }
      .sheet-handle {
        width: 36px;
        height: 4px;
        border-radius: 2px;
        background: var(--c-border-strong);
        margin: 0 auto 4px;
      }
      .sheet .seg {
        display: flex;
        align-self: stretch;
      }
      .sheet .seg button {
        flex: 1;
      }
      @media (max-width: 640px) {
        .filters {
          flex-wrap: nowrap;
          margin: 12px 0;
          gap: 8px;
        }
        .filters .seg {
          flex: 1;
          display: flex;
        }
        .filters .seg button {
          flex: 1;
          padding: 6px 0;
        }
        .tags-row {
          flex-wrap: nowrap;
          overflow-x: auto;
          margin: 0 -12px 14px;
          padding: 0 28px 0 12px;
          scrollbar-width: none;
          -webkit-mask-image: linear-gradient(90deg, #000 calc(100% - 40px), transparent);
          mask-image: linear-gradient(90deg, #000 calc(100% - 40px), transparent);
        }
        .tags-row > * {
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
          gap: 4px;
        }
        .book .meta .kind {
          display: none;
        }
      }
    `,
  ];

  private unsubscribe?: () => void;
  private reloadTimer = 0;

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("keydown", this.onKey);
    this.load();
    loadConfig().then(
      (c) => {
        this.tagDefaults = { include: [...(c.shelf?.includeTags ?? [])], exclude: [...(c.shelf?.excludeTags ?? [])] };
        this.tagFilter ??= { ...this.tagDefaults };
      },
      () => (this.tagFilter ??= { include: [], exclude: [] }),
    );
    this.unsubscribe = onSeriesEvent(() => {
      clearTimeout(this.reloadTimer);
      this.reloadTimer = window.setTimeout(() => this.load(), 300);
    });
  }

  override disconnectedCallback(): void {
    window.removeEventListener("keydown", this.onKey);
    this.unsubscribe?.();
    clearTimeout(this.reloadTimer);
    super.disconnectedCallback();
  }

  override willUpdate(changed: PropertyValues<this>): void {
    if (!changed.has("source")) return;
    if (this.source) {
      this.filters = { ...noFilters, sort: loadFilters().sort };
      this.tagFilter = { include: [], exclude: [] };
      api.listRemotes().then((r) => (this.sourceNames = Object.fromEntries(r.map((x) => [x.id, x.name]))), showError);
    } else if (changed.get("source")) {
      this.filters = loadFilters();
      this.tagFilter = loadTagFilter() ?? { ...this.tagDefaults };
    }
  }

  private async load() {
    try {
      this.list = await api.listSeries();
    } catch (e) {
      showError(e);
      this.list ??= [];
    }
  }

  private setFilters(f: Partial<Filters>) {
    this.filters = { ...this.filters, ...f };
    if (!this.source) localStorage.setItem(storeKey, JSON.stringify(this.filters));
  }

  private setTagFilter(t: TagFilter) {
    this.tagFilter = t;
    if (!this.source) sessionStorage.setItem(tagKey, JSON.stringify(t));
  }

  // cycleTag turns a tag from unused to required, then to hidden, then back.
  private cycleTag(t: string) {
    const { include, exclude } = this.tagFilter ?? { include: [], exclude: [] };
    if (include.includes(t)) this.setTagFilter({ include: include.filter((x) => x !== t), exclude: [...exclude, t] });
    else if (exclude.includes(t)) this.setTagFilter({ include, exclude: exclude.filter((x) => x !== t) });
    else this.setTagFilter({ include: [...include, t], exclude });
  }

  private setQuery(q: string) {
    this.query = q;
    replaceURL(this.address(this.source));
  }

  // address is that of the shelf with the search as it is.
  private address(source: string): string {
    const p = new URLSearchParams();
    if (source) p.set("source", source);
    if (this.query) p.set("q", this.query);
    return p.size ? `#/?${p}` : "#/";
  }

  private async openSearch() {
    this.searchOpen = true;
    await this.updateComplete;
    this.renderRoot.querySelector<HTMLInputElement>(".topbar input")?.focus();
  }

  private setSelecting(on: boolean) {
    this.selecting = on;
    this.picked = [];
  }

  // Esc drops what is picked.
  private onKey = (e: KeyboardEvent) => {
    if (this.selecting && !this.deleting && isShortcut(e, "Escape")) this.setSelecting(false);
  };

  private togglePick(id: string) {
    if (this.deleting) return;
    this.picked = this.picked.includes(id) ? this.picked.filter((x) => x !== id) : [...this.picked, id];
  }

  private async merge() {
    const list = this.list ?? [];
    const series = this.picked.map((id) => list.find((s) => s.id === id)).filter((s): s is Summary => !!s);
    if (series.length < 2) return;
    const s = await openMerge(series);
    if (!s) return;
    this.setSelecting(false);
    navigate("series", s.id);
  }

  // deletePicked deletes the picked series after asking; those that cannot be
  // deleted stay picked.
  private async deletePicked() {
    const list = this.list ?? [];
    const series = this.picked.map((id) => list.find((s) => s.id === id)).filter((s): s is Summary => !!s);
    if (!series.length) return;
    const shown = series.slice(0, 10).map((s) => `・${s.name}`);
    if (series.length > shown.length) shown.push(`⋯⋯還有 ${series.length - shown.length} 個`);
    const ok = await confirmDialog(
      `刪除 ${series.length} 個系列？`,
      `整個資料夾（包含所有內容與閱讀進度）都會刪除，無法復原。\n\n${shown.join("\n")}`,
      { ok: `刪除 ${series.length} 個系列`, danger: true },
    );
    if (!ok) return;
    this.deleting = true;
    const failed: string[] = [];
    const left: string[] = [];
    for (const s of series) {
      try {
        await api.deleteSeries(s.id);
      } catch (e) {
        failed.push(`${s.name}：${e instanceof Error ? e.message : String(e)}`);
        left.push(s.id);
      }
    }
    await this.load();
    this.deleting = false;
    if (failed.length) {
      this.picked = left;
      showError(new Error(`${series.length - failed.length} 個已刪除，${failed.length} 個失敗：\n${failed.join("\n")}`));
    } else {
      this.setSelecting(false);
      toast(`已刪除 ${series.length} 個系列`);
    }
  }

  private async newSeries() {
    const s = await openSeriesForm();
    if (s) navigate("series", s.id);
  }

  // matches applies every filter except kind, so kind counts can be shown.
  private passes(s: Summary, f: Filters): boolean {
    const q = this.query.trim().toLowerCase();
    if (this.source === api.removedSources) {
      if (!api.linkedRemoved(s, Object.keys(this.sourceNames ?? {}))) return false;
    } else if (this.source && !api.linkedTo(s, this.source)) return false;
    if (f.status && s.status !== f.status) return false;
    if (f.unread && !(s.units > 0 && (s.progress?.finished ?? 0) < s.units)) return false;
    const tf = this.tagFilter;
    if (tf && (!tf.include.every((t) => s.tags.includes(t)) || tf.exclude.some((t) => s.tags.includes(t)))) return false;
    if (q && !(s.name.toLowerCase().includes(q) || s.authors.some((a) => a.toLowerCase().includes(q)) || s.tags.some((t) => t.toLowerCase().includes(q))))
      return false;
    return true;
  }

  private sorted(list: Summary[]): Summary[] {
    const out = [...list];
    const byName = (a: Summary, b: Summary) => a.name.localeCompare(b.name, "zh-Hant", { numeric: true });
    switch (this.filters.sort) {
      case "name":
        return out.sort(byName);
      case "updated":
        return out.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt) || byName(a, b));
      default:
        return out.sort((a, b) => (b.progress?.updatedAt ?? "").localeCompare(a.progress?.updatedAt ?? "") || byName(a, b));
    }
  }

  private card(s: Summary) {
    const p = s.progress;
    const done = s.units > 0 && p != null && p.finished >= s.units;
    const ratio = p && s.units ? p.finished / s.units : -1;
    const where = !p ? "未讀" : done ? "已讀完" : p.unitTitle || "未讀";
    const body = html`<lorek-cover .sid=${s.id} .name=${s.name} .version=${s.coverVersion} .progress=${p ? Math.max(ratio, 0.02) : -1}></lorek-cover>
      <div class="title" title=${s.name}>${s.name}</div>
      <div class="meta">
        <span class="badge ${s.status}">${s.status === "completed" ? "完結" : "連載"}</span>
        <span class="badge kind">${s.type === "comic" ? "漫畫" : s.type === "novel" ? "小說" : s.type === "mixed" ? "小說＋漫畫" : "空"}</span>
        <span class="where">${where}</span>
      </div>`;
    if (this.selecting) {
      const n = this.picked.indexOf(s.id) + 1;
      return html`<div class="book pick ${n ? "on" : ""}" role="checkbox" aria-checked=${n ? "true" : "false"} @click=${() => this.togglePick(s.id)}>
        <div class="frame">${body}<span class="mark">${n || ""}</span></div>
      </div>`;
    }
    return html`<a class="book" href=${href("series", s.id)}>${body}</a>`;
  }

  private kindSeg(base: Summary[]) {
    const count = (k: Kind) => base.filter((s) => !k || s.type === k || s.type === "mixed").length;
    const opts: [Kind, string][] = [["", "全部"], ["novel", "小說"], ["comic", "漫畫"]];
    return html`<div class="seg">
      ${opts.map(
        ([k, l]) => html`<button class=${this.filters.kind === k ? "on" : ""} @click=${() => this.setFilters({ kind: k })}>${l} ${count(k)}</button>`,
      )}
    </div>`;
  }

  private unreadCheck(value: boolean, set: (v: boolean) => void) {
    return html`<label class="check" title="有還沒讀的章節（包含未下載的）">
      <input type="checkbox" .checked=${value} @change=${(e: Event) => set((e.target as HTMLInputElement).checked)} />未讀完
    </label>`;
  }

  private statusSeg(value: Filters["status"], set: (v: Filters["status"]) => void, allLabel: string) {
    const opts: [Filters["status"], string][] = [["", allLabel], ["ongoing", "連載"], ["completed", "完結"]];
    return html`<div class="seg">${opts.map(([v, l]) => html`<button class=${value === v ? "on" : ""} @click=${() => set(v)}>${l}</button>`)}</div>`;
  }

  private sortSelect(value: SortKey, set: (v: SortKey) => void, prefix: string) {
    const opts: [SortKey, string][] = [["read", "最近閱讀"], ["name", "名稱"], ["updated", "最近更新"]];
    return html`<select class="input" @change=${(e: Event) => set((e.target as HTMLSelectElement).value as SortKey)}>
      ${opts.map(([v, l]) => html`<option value=${v} ?selected=${v === value}>${prefix}${l}</option>`)}
    </select>`;
  }

  private renderSheet() {
    const f = this.sheet!;
    return html`<div class="sheet-backdrop" @click=${() => (this.sheet = null)}></div>
      <div class="card sheet">
        <div class="sheet-handle"></div>
        <div class="field"><label>狀態</label>${this.statusSeg(f.status, (v) => (this.sheet = { ...f, status: v }), "全部")}</div>
        <div class="field">${this.unreadCheck(f.unread, (v) => (this.sheet = { ...f, unread: v }))}</div>
        <div class="field"><label>排序</label>${this.sortSelect(f.sort, (v) => (this.sheet = { ...f, sort: v }), "")}</div>
        <div class="row">
          <button class="btn" style="flex:1" @click=${() => (this.sheet = { ...f, status: "", sort: "read", unread: false })}>清除</button>
          <button class="btn primary" style="flex:1" @click=${() => {
            this.setFilters(f);
            this.sheet = null;
          }}>套用</button>
        </div>
      </div>`;
  }

  private tags(list: Summary[]): [string, number][] {
    const m = new Map<string, number>();
    for (const s of list) for (const t of s.tags) m.set(t, (m.get(t) ?? 0) + 1);
    return [...m].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0], "zh-Hant"));
  }

  override render() {
    const all = this.list;
    const f = this.filters;
    const base = (all ?? []).filter((s) => this.passes(s, f));
    const shown = this.sorted(base.filter((s) => !f.kind || s.type === f.kind || s.type === "mixed"));
    // only the tags of the series still shown, so each one narrows the list further
    const tags = this.tags(shown);
    const tagLimit = 12;
    const tf = this.tagFilter ?? { include: [], exclude: [] };
    const picked = [...tf.include, ...tf.exclude];
    // picked tags always show, first, even when no series has them
    const visibleTags: string[] = [...picked, ...(this.allTags ? tags : tags.slice(0, tagLimit)).map(([t]) => t).filter((t) => !picked.includes(t))];
    const isDefault = sameTags(tf.include, this.tagDefaults.include) && sameTags(tf.exclude, this.tagDefaults.exclude);
    const hasDefault = this.tagDefaults.include.length + this.tagDefaults.exclude.length > 0;
    const extraFilters = (f.status ? 1 : 0) + (f.unread ? 1 : 0);

    const searching = this.searchOpen && matchMedia("(max-width: 640px)").matches;
    return html`<div class="topbar">
        ${searching
          ? html`<input class="input grow" type="search" placeholder="搜尋名稱、作者、標籤" .value=${this.query}
                @input=${(e: Event) => this.setQuery((e.target as HTMLInputElement).value)} />
              <button class="btn ghost" @click=${() => {
                this.searchOpen = false;
                this.setQuery("");
              }}>取消</button>`
          : html`<lorek-nav></lorek-nav>
              <div class="grow"></div>
              <button class="btn ghost m-only" @click=${this.openSearch}>搜尋</button>
              <lorek-downloads></lorek-downloads>
              <a class="btn ghost" href=${href("history")} title="最近閱讀">🕘<span class="d-only">&nbsp;最近</span></a>
              <a class="btn ghost" href=${href("explore")}>🧭<span class="d-only">&nbsp;探索</span></a>
              <a class="btn ghost" href=${href("settings")}>⚙<span class="d-only">&nbsp;設定</span></a>`}
      </div>
      <div class="wrap ${this.selecting ? "with-bar" : ""}">
        <div class="head">
          <h1 class="grow">書架</h1>
          <button class="btn ${this.selecting ? "primary" : ""}" title="選取系列來合併或刪除" ?disabled=${this.deleting} @click=${() => this.setSelecting(!this.selecting)}>
            ${this.selecting ? "完成選取" : "☑ 選取"}
          </button>
          <button class="btn primary d-only" @click=${this.newSeries}>＋ 新增系列</button>
        </div>
        <div class="filters">
          ${this.kindSeg(base)}
          <span class="d-only">${this.statusSeg(f.status, (v) => this.setFilters({ status: v }), "全部狀態")}</span>
          <input class="input search d-only" type="search" placeholder="🔍 搜尋名稱、作者、標籤" .value=${this.query}
            @input=${(e: Event) => this.setQuery((e.target as HTMLInputElement).value)} />
          <span class="d-only">${this.unreadCheck(f.unread, (v) => this.setFilters({ unread: v }))}</span>
          <button class="btn m-only" @click=${() => (this.sheet = { ...f })}>篩選・排序${extraFilters ? ` (${extraFilters})` : ""}</button>
          <div class="grow d-only"></div>
          <span class="d-only">${this.sortSelect(f.sort, (v) => this.setFilters({ sort: v }), "排序：")}</span>
        </div>
        ${this.source
          ? html`<div class="source-row">
              <button class="chip on" title="取消來源篩選" @click=${() => replaceRoute(this.address(""))}>🔗 ${this.source === api.removedSources ? "連結的來源已移除" : `已連結「${this.sourceNames?.[this.source] ?? this.source}」`}的系列 ✕</button>
            </div>`
          : ""}
        ${visibleTags.length
          ? html`<div class="tags-row">
              <span class="muted" style="font-size:12px" title="點一下標籤：只顯示含有它的系列；再點一下：隱藏含有它的系列；再點一下：取消">標籤：</span>
              ${visibleTags.map((t) => {
                const inc = tf.include.includes(t);
                const exc = tf.exclude.includes(t);
                return html`<span class="chip ${inc ? "on" : exc ? "ex" : ""}" title=${inc ? "只顯示含有此標籤（再點一下改為隱藏）" : exc ? "隱藏含有此標籤（再點一下取消）" : "只顯示含有此標籤"}
                  @click=${() => this.cycleTag(t)}>${inc ? "✓ " : exc ? "⊘ " : ""}${t}</span>`;
              })}
              ${!isDefault
                ? html`<span class="chip" @click=${() => this.setTagFilter({ ...this.tagDefaults })}>${hasDefault ? "↺ 預設" : "✕ 清除"}</span>`
                : picked.length
                  ? html`<span class="chip" @click=${() => this.setTagFilter({ include: [], exclude: [] })}>✕ 清除</span>`
                  : ""}
              ${tags.length > tagLimit
                ? html`<span class="chip" @click=${() => (this.allTags = !this.allTags)}>${this.allTags ? "收合" : `+ ${tags.length - tagLimit}`}</span>`
                : ""}
            </div>`
          : ""}
        ${all == null || this.tagFilter == null || (this.source === api.removedSources && !this.sourceNames)
          ? html`<div class="spinner">載入中…</div>`
          : shown.length
            ? html`<div class="grid">${shown.map((s) => this.card(s))}</div>`
            : html`<div class="empty">
                ${all.length ? "沒有符合條件的系列" : html`書架是空的。<br /><br /><button class="btn primary" @click=${this.newSeries}>＋ 新增系列</button>`}
              </div>`}
      </div>
      ${this.selecting
        ? html`<div class="bottom-bar"><div class="inner">
            <span class="count" role="status">${this.deleting ? "刪除中…" : `已選 ${this.picked.length} 個系列`}</span>
            <span class="muted hint">點選系列，選兩個以上可以合併</span>
            <div class="grow"></div>
            <button class="btn sm" ?disabled=${this.deleting || this.picked.length < 2} title="把選取的系列合併為一個" @click=${this.merge}>合併…</button>
            <button class="btn sm danger" ?disabled=${this.deleting || !this.picked.length} @click=${this.deletePicked}>刪除${this.picked.length ? ` ${this.picked.length}` : ""}</button>
            <button class="btn sm primary" title="取消選取（Esc）" ?disabled=${this.deleting} @click=${() => this.setSelecting(false)}>取消選取</button>
          </div></div>`
        : html`<button class="fab m-only" title="新增系列" @click=${this.newSeries}>＋</button>`}
      ${this.sheet ? this.renderSheet() : ""}`;
  }
}
