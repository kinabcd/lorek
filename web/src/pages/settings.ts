import { css, html, LitElement } from "lit";
import { customElement, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { Config, CountItem } from "../api.ts";
import { saveTheme, setConfig } from "../config.ts";
import { href } from "../router.ts";
import { theme } from "../styles.ts";
import { currentTheme, type Theme } from "../theme.ts";
import { showError, toast } from "../toast.ts";
import "../components/nav.ts";
import "../components/tags-input.ts";

// The themes of the site, with their labels on the settings page.
const themes: [Theme, string][] = [
  ["auto", "自動"],
  ["light", "亮"],
  ["dark", "暗"],
  ["sepia", "米"],
];

@customElement("lorek-settings")
export class LorekSettings extends LitElement {
  @state() accessor cfg: Config | null = null;
  @state() accessor error = "";
  @state() accessor busy = false;
  // the test of the FlareSolverr address: running, or how it went
  @state() accessor fsTest: { busy?: boolean; ok?: string; error?: string } = {};
  @state() accessor tagList: CountItem[] = [];

  static override styles = [
    theme,
    css`
      .wrap {
        max-width: 760px;
      }
      .set-sec {
        margin-bottom: 18px;
      }
      .set-sec h2 {
        font-size: 15px;
        margin: 0;
        padding: 12px 18px;
        border-bottom: 1px solid var(--c-divider);
      }
      .set-row {
        display: flex;
        align-items: center;
        flex-wrap: wrap;
        gap: 8px 16px;
        padding: 12px 18px;
        border-bottom: 1px solid var(--c-divider);
      }
      .set-row:last-child {
        border-bottom: 0;
      }
      .l {
        flex: 1;
        min-width: 160px;
      }
      .l small {
        display: block;
        color: var(--c-muted);
        font-size: 12px;
        margin-top: 2px;
      }
      .set-row .input {
        width: 120px;
      }
      .set-row lorek-tags-input {
        flex: 1 1 260px;
        min-width: 0;
      }
      .set-row .input.short {
        width: 64px;
      }
      .set-row .input.addr {
        width: 230px;
      }
      .result {
        flex-basis: 100%;
        text-align: right;
        font-size: 13px;
        overflow-wrap: anywhere;
      }
      .result.ok {
        color: var(--c-ok);
      }
      code {
        overflow-wrap: anywhere;
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    document.title = "設定 - Lorek";
    window.addEventListener("lorek-theme", this.onTheme);
    api.getConfig().then(
      (c) => (this.cfg = c),
      (e) => (this.error = e instanceof Error ? e.message : String(e)),
    );
    api.listTags().then((t) => (this.tagList = t), () => {});
  }

  override disconnectedCallback(): void {
    window.removeEventListener("lorek-theme", this.onTheme);
    super.disconnectedCallback();
  }

  // Keeps the theme shown in step with the site's, which loading the
  // settings may change.
  private onTheme = () => {
    if (this.cfg) this.set((c) => (c.theme = currentTheme()));
  };

  private set(fn: (c: Config) => void) {
    const c = structuredClone(this.cfg!);
    fn(c);
    this.cfg = c;
  }

  private num(value: number, set: (c: Config, v: number) => void, step = 1, cls = "") {
    return html`<input class="input ${cls}" type="number" step=${step} .value=${String(value)}
      @change=${(e: Event) => this.set((c) => set(c, Number((e.target as HTMLInputElement).value)))} />`;
  }

  private seg<T extends string>(value: T, opts: [T, string][], set: (c: Config, v: T) => void) {
    return html`<div class="seg">${opts.map(([v, l]) => html`<button class=${value === v ? "on" : ""} @click=${() => this.set((c) => set(c, v))}>${l}</button>`)}</div>`;
  }

  private async setTheme(t: Theme) {
    try {
      await saveTheme(t);
      this.set((c) => (c.theme = t));
    } catch (e) {
      showError(e);
    }
  }

  private async save() {
    this.busy = true;
    try {
      // Sources are edited on the explore page; leaving them out keeps them.
      const { dataDir: _, sources: __, ...c } = this.cfg!;
      const saved = await api.putConfig(c);
      this.cfg = saved;
      setConfig(saved);
      toast("已儲存設定");
    } catch (e) {
      showError(e);
    } finally {
      this.busy = false;
    }
  }

  private setFlareSolverr(url: string) {
    this.set((c) => (c.flaresolverr = url.trim()));
    this.fsTest = {};
  }

  // Tests the address in the field, saved or not. An address changed
  // meanwhile leaves its result out.
  private async testFlareSolverr() {
    const url = this.cfg?.flaresolverr ?? "";
    const run = { busy: true };
    this.fsTest = run;
    let done: typeof this.fsTest;
    try {
      const r = await api.testFlareSolverr(url);
      const browser = /Chrome\/\d+/.exec(r.userAgent)?.[0].replace("/", " ");
      done = { ok: `✓ 運作正常，${(r.ms / 1000).toFixed(1)} 秒開啟測試網頁${browser ? `（${browser}）` : ""}` };
    } catch (e) {
      done = { error: e instanceof Error ? e.message : String(e) };
    }
    if (this.fsTest === run) this.fsTest = done;
  }

  private async checkAll() {
    try {
      await api.checkAllUpdates();
      toast("已開始檢查，有新章節會出現在右上角的下載進度");
    } catch (e) {
      showError(e);
    }
  }

  private async rescan() {
    this.busy = true;
    try {
      const list = await api.rescan();
      toast(`重新掃描完成，共 ${list.length} 個系列`);
    } catch (e) {
      showError(e);
    } finally {
      this.busy = false;
    }
  }

  override render() {
    const c = this.cfg;
    return html`<div class="topbar"><lorek-nav .crumbs=${[{ label: "書架", href: "#/" }, { label: "設定" }]}></lorek-nav><div class="grow"></div></div>
      <div class="wrap">
        <h1 style="margin-bottom:16px">設定</h1>
        ${this.error ? html`<div class="error">${this.error}</div>` : ""}
        ${!c
          ? html`<div class="spinner">載入中…</div>`
          : html`<div class="card set-sec">
                <h2>外觀</h2>
                <div class="set-row">
                  <div class="l">主題<small>整個網站的配色，點選後立即套用並儲存</small></div>
                  <div class="seg">${themes.map(([v, l]) => html`<button class=${c.theme === v ? "on" : ""} @click=${() => this.setTheme(v)}>${l}</button>`)}</div>
                </div>
              </div>
              <div class="card set-sec">
                <h2>書架</h2>
                <div class="set-row">
                  <div class="l">預設顯示標籤<small>只顯示同時含有這些標籤的系列</small></div>
                  <lorek-tags-input .value=${c.shelf.includeTags} .suggestions=${this.tagList}
                    .onChange=${(v: string[]) => this.set((c) => (c.shelf.includeTags = v))}></lorek-tags-input>
                </div>
                <div class="set-row">
                  <div class="l">預設隱藏標籤<small>含有任一個這些標籤的系列不顯示</small></div>
                  <lorek-tags-input .value=${c.shelf.excludeTags} .suggestions=${this.tagList}
                    .onChange=${(v: string[]) => this.set((c) => (c.shelf.excludeTags = v))}></lorek-tags-input>
                </div>
              </div>
              <div class="card set-sec">
                <h2>小說閱讀器</h2>
                <div class="set-row"><div class="l">字級<small>px</small></div>${this.num(c.novel.fontSize, (c, v) => (c.novel.fontSize = v))}</div>
                <div class="set-row"><div class="l">行高</div>${this.num(c.novel.lineHeight, (c, v) => (c.novel.lineHeight = v), 0.1)}</div>
                <div class="set-row"><div class="l">內文最大寬度<small>em</small></div>${this.num(c.novel.maxWidth, (c, v) => (c.novel.maxWidth = v))}</div>
              </div>
              <div class="card set-sec">
                <h2>漫畫閱讀器</h2>
                <div class="set-row">
                  <div class="l">預設瀏覽方式<small>系列沒有設定時使用</small></div>
                  ${this.seg(c.comic.defaultViewMode, [["single", "單頁"], ["webtoon", "條漫"]], (c, v) => (c.comic.defaultViewMode = v))}
                </div>
                <div class="set-row">
                  <div class="l">預設翻頁方向</div>
                  ${this.seg(c.comic.defaultDirection, [["ltr", "左→右"], ["rtl", "右→左"]], (c, v) => (c.comic.defaultDirection = v))}
                </div>
                <div class="set-row"><div class="l">單頁預先載入<small>張</small></div>${this.num(c.comic.singlePreload, (c, v) => (c.comic.singlePreload = v))}</div>
                <div class="set-row">
                  <div class="l">條漫保留前後張數<small>可視範圍外仍保留的圖片數</small></div>
                  <span class="row">
                    ${this.num(c.comic.webtoonKeepBefore, (c, v) => (c.comic.webtoonKeepBefore = v), 1, "short")} ／
                    ${this.num(c.comic.webtoonKeepAfter, (c, v) => (c.comic.webtoonKeepAfter = v), 1, "short")}
                  </span>
                </div>
                <div class="set-row"><div class="l">條漫最大寬度<small>px</small></div>${this.num(c.comic.webtoonMaxWidth, (c, v) => (c.comic.webtoonMaxWidth = v))}</div>
              </div>
              <div class="card set-sec">
                <h2>線上來源</h2>
                <div class="set-row">
                  <div class="l">來源<small>在探索頁新增、編輯與移除；可用的來源類型在 config.json 的 sourceTypes 設定</small></div>
                  <a class="btn" href=${href("explore")}>前往探索 →</a>
                </div>
                <div class="set-row">
                  <div class="l">自動檢查新章節<small>每隔幾小時向上游更新設為追更或自動下載的作品的目錄；自動下載的會接著下載新章節；0 為關閉</small></div>
                  <span class="row">${this.num(c.autoUpdateHours, (c, v) => (c.autoUpdateHours = Math.max(0, Math.round(v))), 1, "short")} 小時</span>
                  <button class="btn" @click=${this.checkAll}>立即全部檢查</button>
                </div>
                <div class="set-row">
                  <div class="l">FlareSolverr<small>例如 http://localhost:8191/v1；提供給所有來源，用來通過 Cloudflare 驗證，各來源可在自己的設定中改用其他位址或關閉；留空為不使用</small></div>
                  <input class="input addr" type="url" placeholder="http://localhost:8191/v1" .value=${c.flaresolverr ?? ""}
                    @input=${(e: Event) => this.setFlareSolverr((e.target as HTMLInputElement).value)} />
                  <button class="btn" ?disabled=${this.fsTest.busy || !c.flaresolverr} @click=${this.testFlareSolverr}>${this.fsTest.busy ? "測試中…" : "測試"}</button>
                  ${this.fsTest.ok ? html`<div class="result ok">${this.fsTest.ok}</div>` : ""}
                  ${this.fsTest.error ? html`<div class="result error">${this.fsTest.error}</div>` : ""}
                </div>
                <div class="set-row">
                  <div class="l">線上閱讀快取上限<small>線上看過的漫畫頁面與小說插圖暫存在資料目錄的 cache/（Lorek 未執行時可整個刪除），之後下載時直接使用，不再向來源重抓；7 天未使用或超過上限時從最久沒用的開始刪除；0 為不保留</small></div>
                  <span class="row">${this.num(c.onlineCacheMB, (c, v) => (c.onlineCacheMB = Math.max(0, Math.round(v))), 1, "short")} MB</span>
                </div>
              </div>
              <div class="card set-sec">
                <h2>系統</h2>
                <div class="set-row"><div class="l">單次上傳上限<small>MB</small></div>${this.num(c.maxUploadMB, (c, v) => (c.maxUploadMB = v))}</div>
                <div class="set-row">
                  <div class="l">重新掃描<small>檔案監看失效時（例如網路磁碟）手動更新書架</small></div>
                  <button class="btn" ?disabled=${this.busy} @click=${this.rescan}>重新掃描</button>
                </div>
                <div class="set-row">
                  <div class="l">監聽位址<small>修改 config.json 或使用 -listen 參數，重新啟動後生效</small></div>
                  <code class="muted">${c.listen}</code>
                </div>
                <div class="set-row"><div class="l">資料目錄<small>啟動參數 -data，唯讀</small></div><code class="muted">${c.dataDir ?? ""}</code></div>
              </div>
              <div style="text-align:right"><button class="btn primary" ?disabled=${this.busy} @click=${this.save}>儲存設定</button></div>`}
      </div>`;
  }
}
