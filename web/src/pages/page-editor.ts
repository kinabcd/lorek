import { css, html, LitElement, type PropertyValues } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { keyed } from "lit/directives/keyed.js";
import Sortable, { MultiDrag } from "sortablejs";
import * as api from "../api.ts";
import { ApiError, type Chapter, type PlanItem } from "../api.ts";
import { confirmDialog } from "../components/dialog.ts";
import { href } from "../router.ts";
import { theme } from "../styles.ts";
import { showError, toast } from "../toast.ts";
import type { Crumb } from "../components/nav.ts";
import "../components/nav.ts";

Sortable.mount(new MultiDrag());

interface Item {
  key: string;
  // keep: an existing page, by name and index in the loaded chapter
  name?: string;
  index?: number;
  // upload: a new image
  file?: File;
  url?: string;
}

const imageTypes = /^image\/(jpeg|png|webp|gif|avif)$/;

// The comic page editor (spec §6.3). Changes stay in the page until saved.
@customElement("lorek-page-editor")
export class LorekPageEditor extends LitElement {
  @property() accessor sid = "";
  @property() accessor bid = "";
  @property() accessor uid = "";

  @state() accessor chapter: Chapter | null = null;
  @state() accessor seriesName = "";
  @state() accessor items: Item[] = [];
  @state() accessor error = "";
  @state() accessor saving = false;
  @state() accessor selected = 0;
  @state() accessor gen = 0;
  @state() accessor dropping = false;

  private sortable: Sortable | null = null;
  private seq = 0;

  static override styles = [
    theme,
    css`
      .head {
        display: flex;
        align-items: center;
        gap: 10px;
        flex-wrap: wrap;
        margin-bottom: 16px;
      }
      .pe-grid {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(110px, 1fr));
        gap: 12px;
        border-radius: 8px;
        padding: 4px;
      }
      .pe-grid.dropping {
        outline: 2px dashed var(--c-accent);
      }
      .pe {
        position: relative;
        border-radius: 6px;
        border: 2px solid transparent;
        cursor: grab;
        user-select: none;
        -webkit-user-select: none;
        touch-action: manipulation;
      }
      .thumb {
        aspect-ratio: 5 / 7;
        border-radius: 4px;
        background: var(--c-raised);
        overflow: hidden;
        display: grid;
        place-items: center;
      }
      .thumb img {
        width: 100%;
        height: 100%;
        object-fit: contain;
        pointer-events: none;
        -webkit-user-drag: none;
      }
      .no {
        text-align: center;
        font-size: 12px;
        color: var(--c-muted);
        margin-top: 4px;
        font-family: var(--c-font-mono);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .pe.sel {
        border-color: var(--c-accent);
      }
      .pe.sel::after {
        content: "✓";
        position: absolute;
        top: 6px;
        left: 6px;
        width: 20px;
        height: 20px;
        border-radius: 50%;
        background: var(--c-accent);
        color: var(--c-on-accent);
        display: grid;
        place-items: center;
        font-size: 12px;
        font-weight: 700;
      }
      .pe.new::before {
        content: "新";
        position: absolute;
        top: 6px;
        right: 6px;
        z-index: 1;
        font-size: 11px;
        padding: 0 5px;
        border-radius: 3px;
        background: var(--c-ok);
        color: #000;
        font-weight: 700;
      }
      .sortable-ghost {
        opacity: 0.35;
      }
      .pe-insert {
        border: 2px dashed var(--c-border-strong);
        border-radius: 6px;
        display: grid;
        place-items: center;
        color: var(--c-muted);
        aspect-ratio: 5 / 7;
        font-size: 12px;
        text-align: center;
        cursor: pointer;
      }
      .savebar {
        position: sticky;
        bottom: calc(8px + env(safe-area-inset-bottom));
        display: flex;
        flex-wrap: wrap;
        gap: 10px;
        align-items: center;
        padding: 12px 16px;
        margin-top: 20px;
        background: var(--c-surface);
        border: 1px solid var(--c-border);
        border-radius: 8px;
        box-shadow: 0 -6px 20px var(--c-shadow);
      }
      .dirty {
        color: var(--c-warn);
        font-size: 13px;
      }
      @media (max-width: 640px) {
        .pe-grid {
          grid-template-columns: repeat(3, minmax(0, 1fr));
          gap: 8px;
        }
      }
    `,
  ];

  get dirty(): boolean {
    const c = this.chapter;
    if (!c) return false;
    return this.items.length !== c.pages.length || this.items.some((it, i) => it.name !== c.pages[i]!.name);
  }

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("beforeunload", this.onBeforeUnload);
  }

  override disconnectedCallback(): void {
    window.removeEventListener("beforeunload", this.onBeforeUnload);
    this.clearSelection();
    this.sortable?.destroy();
    this.revoke(this.items);
    super.disconnectedCallback();
  }

  private onBeforeUnload = (e: BeforeUnloadEvent) => {
    if (this.dirty) e.preventDefault();
  };

  override willUpdate(changed: PropertyValues<this>): void {
    if (changed.has("sid") || changed.has("bid") || changed.has("uid")) this.load();
  }

  override updated(changed: PropertyValues<this>): void {
    if (changed.has("gen") || changed.has("chapter")) this.setupSortable();
  }

  private async load() {
    this.error = "";
    try {
      const [c, s] = await Promise.all([api.getChapter(this.sid, this.bid, this.uid), api.getSeries(this.sid)]);
      this.seriesName = s.name;
      this.reset(c);
      document.title = `編輯頁面：${c.title}`;
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private reset(c: Chapter) {
    this.clearSelection();
    this.revoke(this.items);
    this.chapter = c;
    this.items = c.pages.map((p, i) => ({ key: `k${i}`, name: p.name, index: i }));
    this.gen++;
  }

  private revoke(items: Item[]) {
    for (const it of items) if (it.url) URL.revokeObjectURL(it.url);
  }

  private setupSortable() {
    this.sortable?.destroy();
    this.sortable = null;
    const grid = this.renderRoot.querySelector<HTMLElement>(".pe-grid");
    if (!grid) return;
    this.sortable = Sortable.create(grid, {
      animation: 150,
      draggable: ".pe",
      multiDrag: true,
      selectedClass: "sel",
      avoidImplicitDeselect: true,
      delay: 200,
      delayOnTouchOnly: true,
      onSelect: () => this.countSelected(),
      onDeselect: () => this.countSelected(),
      onEnd: () => this.onDrop(),
    });
  }

  private countSelected() {
    this.selected = this.renderRoot.querySelectorAll(".pe.sel").length;
  }

  private selectedKeys(): Set<string> {
    return new Set([...this.renderRoot.querySelectorAll<HTMLElement>(".pe.sel")].map((el) => el.dataset["key"]!));
  }

  private clearSelection() {
    for (const el of this.renderRoot?.querySelectorAll<HTMLElement>(".pe.sel") ?? []) Sortable.utils.deselect(el);
    this.selected = 0;
  }

  // onDrop reads the order Sortable made, then re-creates the grid so Lit
  // owns the DOM again.
  private onDrop() {
    const keys = [...this.renderRoot.querySelectorAll<HTMLElement>(".pe")].map((el) => el.dataset["key"]!);
    const byKey = new Map(this.items.map((it) => [it.key, it]));
    const sel = this.selectedKeys();
    this.clearSelection();
    this.items = keys.map((k) => byKey.get(k)!).filter(Boolean);
    this.gen++;
    this.updateComplete.then(() => this.reselect(sel));
  }

  private reselect(keys: Set<string>) {
    for (const el of this.renderRoot.querySelectorAll<HTMLElement>(".pe")) {
      if (keys.has(el.dataset["key"]!)) Sortable.utils.select(el);
    }
    this.countSelected();
  }

  private deleteSelected() {
    const sel = this.selectedKeys();
    if (!sel.size) return;
    this.clearSelection();
    this.revoke(this.items.filter((it) => sel.has(it.key)));
    this.items = this.items.filter((it) => !sel.has(it.key));
    this.gen++;
  }

  private insertFiles(files: File[]) {
    const images = files.filter((f) => imageTypes.test(f.type));
    if (images.length < files.length) toast(`略過 ${files.length - images.length} 個不支援的檔案`, "error");
    if (!images.length) return;
    images.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
    const sel = this.selectedKeys();
    let at = this.items.length;
    for (let i = this.items.length - 1; i >= 0; i--) {
      if (sel.has(this.items[i]!.key)) {
        at = i + 1;
        break;
      }
    }
    const added = images.map((file) => ({ key: `u${this.seq++}`, file, url: URL.createObjectURL(file) }));
    this.clearSelection();
    this.items = [...this.items.slice(0, at), ...added, ...this.items.slice(at)];
    this.gen++;
  }

  private pick() {
    const input = document.createElement("input");
    input.type = "file";
    input.accept = "image/jpeg,image/png,image/webp,image/gif,image/avif";
    input.multiple = true;
    input.addEventListener("change", () => this.insertFiles([...(input.files ?? [])]));
    input.click();
  }

  private onDragOver(e: DragEvent) {
    if (e.dataTransfer?.types.includes("Files")) {
      e.preventDefault();
      this.dropping = true;
    }
  }

  private onFileDrop(e: DragEvent) {
    this.dropping = false;
    if (!e.dataTransfer?.files.length) return;
    e.preventDefault();
    this.insertFiles([...e.dataTransfer.files]);
  }

  private revert() {
    if (this.chapter) this.reset(this.chapter);
  }

  private async save(force = false) {
    const c = this.chapter;
    if (!c || this.saving) return;
    if (!this.items.length) {
      toast("至少要保留一頁；要刪除整章請到系列頁的管理模式", "error");
      return;
    }
    const plan: PlanItem[] = [];
    const uploads = new Map<string, File>();
    this.items.forEach((it, i) => {
      if (it.file) {
        const field = `u${i}`;
        uploads.set(field, it.file);
        plan.push({ upload: field });
      } else {
        plan.push({ keep: it.name! });
      }
    });
    this.saving = true;
    try {
      const nc = await api.editPages(this.sid, this.bid, this.uid, force ? "*" : c.etag, plan, uploads);
      this.reset(nc);
      toast("已儲存");
    } catch (e) {
      if (e instanceof ApiError && e.status === 412) {
        this.saving = false;
        const ok = await confirmDialog("這一章已被修改", "開啟編輯器後，這一章已在其他地方被修改。要重新載入（捨棄目前的變更）嗎？", { ok: "重新載入", danger: true });
        if (ok) await this.load();
        return;
      }
      showError(e);
    } finally {
      this.saving = false;
    }
  }

  private summary(): string {
    const c = this.chapter!;
    const kept = new Set(this.items.filter((it) => it.name).map((it) => it.name));
    const added = this.items.filter((it) => it.file).length;
    const removed = c.pages.filter((p) => !kept.has(p.name)).length;
    const parts = [];
    if (added) parts.push(`新增 ${added}`);
    if (removed) parts.push(`刪除 ${removed}`);
    const keptOrder = this.items.filter((it) => it.name).map((it) => it.name);
    const origOrder = c.pages.map((p) => p.name).filter((n) => kept.has(n));
    if (keptOrder.some((n, i) => n !== origOrder[i])) parts.push("順序變更");
    return parts.join("・");
  }

  override render() {
    // Pages are edited from manage mode: back is to it.
    const back = href("series", this.sid) + "?manage";
    const crumbs: Crumb[] = [
      { label: "書架", href: "#/" },
      { label: this.seriesName || this.sid, href: back },
    ];
    if (this.error) {
      return html`<div class="topbar"><lorek-nav .crumbs=${crumbs} .fallback=${back}></lorek-nav></div><div class="empty">${this.error}</div>`;
    }
    const c = this.chapter;
    if (!c) return html`<div class="topbar"><lorek-nav .crumbs=${crumbs} .fallback=${back}></lorek-nav></div><div class="spinner">載入中…</div>`;
    const digits = Math.max(3, String(this.items.length).length);
    const dirty = this.dirty;
    return html`<div class="topbar">
        <lorek-nav .crumbs=${[...crumbs, { label: `編輯頁面：${c.title}` }]} .fallback=${back}></lorek-nav>
        <div class="grow"></div>
        <a class="btn ghost" href=${href("read", "comic", this.sid, this.bid, this.uid)}>閱讀</a>
      </div>
      <div class="wrap">
        <div class="head">
          <h1 class="grow">編輯頁面：${c.title} <span class="muted" style="font-size:14px;font-weight:400">${c.mode === "cbz" ? "cbz" : "資料夾"}・${this.items.length} 頁</span></h1>
          <button class="btn" @click=${this.pick}>上傳圖片${this.selected ? "（插入到選取位置之後）" : ""}</button>
          ${this.selected
            ? html`<button class="btn" @click=${this.clearSelection}>取消選取</button>
                <button class="btn danger" @click=${this.deleteSelected}>刪除選取（${this.selected}）</button>`
            : ""}
        </div>
        <p class="hint">點一下選取（可多選，Shift 可連選），拖曳調整順序；選取多張時會一起拖曳。也可以把圖片檔拖進來。</p>
        ${keyed(
          this.gen,
          html`<div class="pe-grid ${this.dropping ? "dropping" : ""}" @dragover=${this.onDragOver} @dragleave=${() => (this.dropping = false)} @drop=${this.onFileDrop}>
            ${this.items.map(
              (it, i) => html`<div class="pe ${it.file ? "new" : ""}" data-key=${it.key}>
                <div class="thumb">
                  <img loading="lazy" decoding="async" alt="" src=${it.url ?? api.pageURL(this.sid, this.bid, this.uid, it.index!, c.etag)} />
                </div>
                <div class="no" title=${it.file?.name ?? it.name!}>${String(i + 1).padStart(digits, "0")}</div>
              </div>`,
            )}
            <div class="pe-insert" @click=${this.pick}>＋<br />上傳或拖放<br />圖片到這裡</div>
          </div>`,
        )}
        ${dirty
          ? html`<div class="savebar">
              <span class="dirty">● 未儲存：${this.summary()}</span>
              <span class="muted d-only" style="font-size:12px">儲存後所有頁依新順序重新命名</span>
              <div class="grow"></div>
              <button class="btn" @click=${this.revert}>還原</button>
              <button class="btn primary" ?disabled=${this.saving} @click=${() => this.save()}>${this.saving ? "儲存中…" : "儲存"}</button>
            </div>`
          : ""}
      </div>`;
  }
}
