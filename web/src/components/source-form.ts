import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { CountItem, SourceConfig, SourceField, SourceOption, SourceType } from "../api.ts";
import { theme } from "../styles.ts";
import "./dialog.ts";
import { updateModeSeg } from "./update-mode.ts";
import "./tags-input.ts";

const idPattern = /^[a-z0-9][a-z0-9-]{0,31}$/;

// The add/edit dialog of an online source (spec §8.1). The fields come from
// the plugin of the source's type. It saves the whole list through
// PUT /api/sources; onDone receives the saved list, or null when cancelled.
@customElement("lorek-source-form")
export class LorekSourceForm extends LitElement {
  // index into list of the source being edited, or -1 to add one
  @property({ type: Number }) accessor index = -1;
  @property({ attribute: false }) accessor list: SourceConfig[] = [];
  @property({ attribute: false }) accessor onDone: (list: SourceConfig[] | null) => void = () => {};

  @state() accessor types: SourceType[] | null = null;
  @state() accessor src: SourceConfig = { id: "", type: "", name: "", settings: {} };
  @state() accessor busy = false;
  @state() accessor error = "";
  @state() accessor result = "";
  @state() accessor tagList: CountItem[] = [];
  // the fields the plugin adds for the settings filled in so far
  @state() accessor extra: SourceField[] = [];
  @state() accessor extraBusy = false;
  @state() accessor extraError = "";
  // extra are the fields of the settings as they are, so that values of
  // other fields are left out on saving
  private extraReady = false;
  // the field whose suggestions are shown, and them
  @state() accessor sugKey = "";
  @state() accessor sugOptions: SourceOption[] = [];
  @state() accessor sugActive = -1;
  // the user changed the id or name, so a change of type keeps them
  private touched = false;
  private extraSeq = 0;
  private extraTimer = 0;
  private sugSeq = 0;
  private sugTimer = 0;

  static override styles = [
    theme,
    css`
      .ok {
        color: var(--c-ok);
        font-size: 13px;
      }
      .test {
        display: flex;
        align-items: center;
        gap: 10px;
        flex-wrap: wrap;
      }
      select.input {
        width: 100%;
      }
      .check {
        display: flex;
        align-items: center;
        gap: 6px;
        cursor: pointer;
        font-weight: normal;
      }
      .multi {
        display: flex;
        flex-wrap: wrap;
        gap: 4px 14px;
      }
      .suggest {
        position: relative;
      }
      .sug-list {
        position: absolute;
        left: 0;
        right: 0;
        top: 100%;
        z-index: 10;
        margin: 2px 0 0;
        padding: 4px 0;
        list-style: none;
        max-height: 260px;
        overflow: auto;
        background: var(--c-raised);
        border: 1px solid var(--c-border-strong);
        border-radius: 6px;
        box-shadow: 0 4px 16px rgb(0 0 0 / 0.2);
      }
      .sug-list li {
        padding: 5px 10px;
        cursor: pointer;
      }
      .sug-list li.active,
      .sug-list li:hover {
        background: var(--c-hover);
      }
      .sug-list .detail {
        color: var(--c-muted);
        font-size: 12px;
      }
      .sug-list .value {
        color: var(--c-faint);
        font-size: 12px;
        font-family: var(--c-font-mono);
        word-break: break-all;
      }
      .extra-head {
        color: var(--c-muted);
        font-size: 13px;
        border-top: 1px solid var(--c-border);
        padding-top: 10px;
      }
    `,
  ];

  override connectedCallback(): void {
    super.connectedCallback();
    this.load();
  }

  private async load() {
    api.listTags().then((t) => (this.tagList = t), () => {});
    try {
      // Asking for the types starts their plugins, so that the stored
      // sources come back with only their passwords hidden.
      const types = await api.getSourceTypes();
      const list = await api.getSources();
      this.types = types;
      if (this.editing) {
        const id = this.list[this.index]!.id;
        const cur = list.find((x) => x.id === id) ?? this.list[this.index]!;
        this.src = { ...cur, settings: { ...cur.settings } };
        this.loadExtra();
        return;
      }
      const first = types.find((t) => !t.error) ?? types[0];
      if (first) this.pickType(first.id);
    } catch (e) {
      this.types = [];
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private get editing(): boolean {
    return this.index >= 0;
  }

  private get type(): SourceType | undefined {
    return this.types?.find((t) => t.id === this.src.type);
  }

  // pickType starts a new source of type id, with the defaults of its
  // fields and a free id.
  private pickType(id: string) {
    const t = this.types?.find((x) => x.id === id);
    const settings: Record<string, string> = {};
    for (const f of t?.settings ?? []) if (f.default) settings[f.key] = f.default;
    let { id: sid, name } = this.src;
    if (!this.touched) {
      const ids = new Set(this.list.map((x) => x.id));
      sid = idPattern.test(id) ? id : "source";
      const base = sid;
      for (let i = 2; ids.has(sid); i++) sid = `${base}-${i}`;
      const same = this.list.filter((x) => x.type === id).length;
      name = (t?.name ?? id) + (same ? ` ${same + 1}` : "");
    }
    this.src = { id: sid, type: id, name, settings, tags: this.src.tags, noAutoUpdate: this.src.noAutoUpdate, noAutoDownload: this.src.noAutoDownload };
    this.result = "";
    this.extra = [];
    this.loadExtra();
  }

  private set(key: "id" | "name", v: string) {
    this.touched = true;
    this.src = { ...this.src, [key]: v };
    this.result = "";
  }

  private setting(key: string, v: string) {
    this.src = { ...this.src, settings: { ...this.src.settings, [key]: v } };
    this.result = "";
    // The fields the plugin adds depend on its own fields only.
    if (this.type?.settings.some((f) => f.key === key)) {
      clearTimeout(this.extraTimer);
      this.extraTimer = window.setTimeout(() => this.loadExtra(), 600);
    }
  }

  private has(feature: string): boolean {
    return !!this.type?.features?.includes(feature);
  }

  private draft(): api.SettingsDraft {
    return { ...(this.editing ? { source: this.list[this.index]!.id } : {}), settings: { ...this.src.settings } };
  }

  // loadExtra asks the plugin for the fields that the settings add, once its
  // own required fields are filled in.
  private async loadExtra() {
    const t = this.type;
    const seq = ++this.extraSeq;
    this.extraError = "";
    this.extraReady = false;
    if (!t || t.error || !this.has("fields") || t.settings.some((f) => f.required && !(this.src.settings?.[f.key] ?? "").trim())) {
      this.extra = [];
      this.extraBusy = false;
      this.extraReady = true;
      return;
    }
    this.extraBusy = true;
    try {
      const fields = await api.settingFields(t.id, this.draft());
      if (seq === this.extraSeq) {
        this.extra = fields;
        this.extraReady = true;
      }
    } catch (e) {
      if (seq === this.extraSeq) {
        this.extra = [];
        this.extraError = e instanceof Error ? e.message : String(e);
      }
    } finally {
      if (seq === this.extraSeq) this.extraBusy = false;
    }
  }

  // fields are the plugin's own fields and those it adds.
  private get fields(): SourceField[] {
    return [...(this.type?.settings ?? []), ...this.extra];
  }

  private check(): string {
    const s = this.src;
    const t = this.type;
    if (!t) return "請選擇類型";
    if (t.error) return `無法使用這個類型：${t.error}`;
    if (!s.name.trim()) return "請輸入名稱";
    for (const f of this.fields) {
      if (f.required && !(s.settings?.[f.key] ?? f.default ?? "").trim()) return `請輸入${f.label}`;
      const v = (s.settings?.[f.key] ?? "").trim();
      if (f.type === "url" && v && !/^https?:\/\/[^/]+/.test(v)) return `${f.label}需以 http:// 或 https:// 開頭`;
    }
    if (!idPattern.test(s.id) || s.id === "local") return "代號只能用小寫英數與 -（最多 32 字），且不能是 local";
    if (this.list.some((x, i) => i !== this.index && x.id === s.id)) return "代號已被其他來源使用";
    return "";
  }

  private clean(): SourceConfig {
    const s = this.src;
    const settings: Record<string, string> = {};
    for (const f of this.fields) {
      let v = s.settings?.[f.key] ?? "";
      if (f.type !== "password") v = v.trim();
      if (f.type === "url") v = v.replace(/\/+$/, "");
      if (v) settings[f.key] = v;
    }
    // Until the plugin has said which fields the settings add, the values
    // of other fields stay as they are.
    if (this.has("fields") && !this.extraReady) {
      for (const [k, v] of Object.entries(s.settings ?? {})) if (!(k in settings) && v) settings[k] = v;
    }
    const tags = (s.tags ?? []).map((t) => t.trim()).filter((t, i, a) => t && a.indexOf(t) === i);
    return { id: s.id, type: s.type, name: s.name.trim(), settings, ...(tags.length ? { tags } : {}), ...(s.noAutoUpdate ? { noAutoUpdate: true } : s.noAutoDownload ? { noAutoDownload: true } : {}) };
  }

  private async test() {
    this.error = this.check();
    if (this.error) return;
    this.busy = true;
    this.result = "";
    try {
      const r = await api.testSource(this.clean());
      this.result = `✓ 連線成功：${r.catalogs} 個目錄、${r.categories} 個書庫分類`;
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private async save() {
    this.error = this.check();
    if (this.error) return;
    this.busy = true;
    try {
      const list = [...this.list];
      if (this.editing) list[this.index] = this.clean();
      else list.push(this.clean());
      this.onDone(await api.putSources(list));
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    } finally {
      this.busy = false;
    }
  }

  private onEnter = (e: KeyboardEvent) => {
    if (e.key === "Enter" && !e.isComposing) this.save();
  };

  private field(key: "id" | "name", label: string, opts: { placeholder?: string; disabled?: boolean; hint?: string } = {}) {
    return html`<div class="field">
      <label>${label}</label>
      <input class="input" .value=${this.src[key]} placeholder=${opts.placeholder ?? ""} ?disabled=${opts.disabled} autocomplete="off"
        @input=${(e: Event) => this.set(key, (e.target as HTMLInputElement).value)} @keydown=${this.onEnter} />
      ${opts.hint ? html`<div class="hint">${opts.hint}</div>` : ""}
    </div>`;
  }

  private settingField(f: SourceField) {
    const cur = this.src.settings?.[f.key];
    const label = html`<label>${f.label}${f.required ? "" : html` <span class="faint">（選填）</span>`}</label>`;
    const help = f.help ? html`<div class="hint">${f.help}</div>` : "";
    switch (f.type) {
      case "bool":
        return html`<div class="field">
          <label class="check">
            <input type="checkbox" .checked=${(cur ?? f.default) === "true"}
              @change=${(e: Event) => this.setting(f.key, String((e.target as HTMLInputElement).checked))} />
            ${f.label}
          </label>
          ${help}
        </div>`;
      case "select": {
        const v = cur ?? f.default ?? "";
        return html`<div class="field">
          ${label}
          <select class="input" @change=${(e: Event) => this.setting(f.key, (e.target as HTMLSelectElement).value)}>
            ${f.required && v ? "" : html`<option value="" ?selected=${!v}>（未設定）</option>`}
            ${(f.options ?? []).map((o) => html`<option value=${o.value} ?selected=${o.value === v}>${o.label}</option>`)}
          </select>
          ${help}
        </div>`;
      }
      case "multiselect": {
        let picked: string[] = [];
        try {
          const a = JSON.parse(cur ?? f.default ?? "[]");
          if (Array.isArray(a)) picked = a.map(String);
        } catch {
          // left empty
        }
        const toggle = (value: string, on: boolean) => {
          const next = (f.options ?? []).map((o) => o.value).filter((x) => (x === value ? on : picked.includes(x)));
          this.setting(f.key, JSON.stringify(next));
        };
        return html`<div class="field">
          ${label}
          <div class="multi">
            ${(f.options ?? []).map(
              (o) => html`<label class="check">
                <input type="checkbox" .checked=${picked.includes(o.value)} @change=${(e: Event) => toggle(o.value, (e.target as HTMLInputElement).checked)} />
                ${o.label}
              </label>`,
            )}
          </div>
          ${help}
        </div>`;
      }
    }
    if (f.suggest && this.has("suggest")) return this.suggestField(f, label, help);
    const secret = f.type === "password";
    return html`<div class="field">
      <label>${f.label}${f.required ? "" : html` <span class="faint">（選填）</span>`}</label>
      <input class="input" type=${secret ? "password" : f.type === "url" ? "url" : "text"} .value=${this.src.settings?.[f.key] ?? ""}
        placeholder=${f.placeholder ?? ""} autocomplete=${secret ? "new-password" : "off"}
        @input=${(e: Event) => this.setting(f.key, (e.target as HTMLInputElement).value)}
        @focus=${(e: Event) => {
          const input = e.target as HTMLInputElement;
          if (input.value === api.KEEP_PASSWORD) input.select();
        }}
        @keydown=${this.onEnter} />
      ${f.help ? html`<div class="hint">${f.help}</div>` : ""}
    </div>`;
  }

  // suggestField is a text field whose values the plugin suggests as one
  // types.
  private suggestField(f: SourceField, label: unknown, help: unknown) {
    const open = this.sugKey === f.key && this.sugOptions.length > 0;
    return html`<div class="field">
      ${label}
      <div class="suggest">
        <input class="input" .value=${this.src.settings?.[f.key] ?? ""} placeholder=${f.placeholder ?? ""} autocomplete="off"
          @input=${(e: Event) => {
            const v = (e.target as HTMLInputElement).value;
            this.setting(f.key, v);
            this.askSuggest(f, v, 250);
          }}
          @focus=${(e: Event) => this.askSuggest(f, (e.target as HTMLInputElement).value, 0)}
          @blur=${() => setTimeout(() => this.closeSuggest(f.key), 150)}
          @keydown=${(e: KeyboardEvent) => this.suggestKey(e, f)} />
        ${open
          ? html`<ul class="sug-list">
              ${this.sugOptions.map(
                (o, i) => html`<li class=${i === this.sugActive ? "active" : ""} @mousedown=${(e: Event) => {
                  e.preventDefault();
                  this.pickSuggest(f, o);
                }}>
                  <div>${o.label}${o.detail ? html` <span class="detail">${o.detail}</span>` : ""}</div>
                  ${o.value !== o.label ? html`<div class="value">${o.value}</div>` : ""}
                </li>`,
              )}
            </ul>`
          : ""}
      </div>
      ${help}
    </div>`;
  }

  private askSuggest(f: SourceField, query: string, delay: number) {
    const t = this.type;
    if (!t) return;
    clearTimeout(this.sugTimer);
    const seq = ++this.sugSeq;
    this.sugTimer = window.setTimeout(async () => {
      try {
        const options = await api.suggestSetting(t.id, f.key, query.trim(), this.draft());
        if (seq !== this.sugSeq) return;
        this.sugKey = f.key;
        this.sugOptions = options;
        this.sugActive = -1;
      } catch {
        if (seq === this.sugSeq) this.sugOptions = [];
      }
    }, delay);
  }

  private closeSuggest(key: string) {
    if (this.sugKey !== key) return;
    this.sugSeq++;
    this.sugKey = "";
    this.sugOptions = [];
  }

  private pickSuggest(f: SourceField, o: SourceOption) {
    this.setting(f.key, o.value);
    // A new source is named after what it is set to serve, unless named.
    if (!this.editing && !this.touched) this.src = { ...this.src, name: o.label };
    this.closeSuggest(f.key);
  }

  private suggestKey(e: KeyboardEvent, f: SourceField) {
    if (e.isComposing) return;
    const n = this.sugKey === f.key ? this.sugOptions.length : 0;
    if (e.key === "ArrowDown" && n) {
      e.preventDefault();
      this.sugActive = (this.sugActive + 1) % n;
    } else if (e.key === "ArrowUp" && n) {
      e.preventDefault();
      this.sugActive = (this.sugActive - 1 + n) % n;
    } else if (e.key === "Enter" && n && this.sugActive >= 0) {
      e.preventDefault();
      this.pickSuggest(f, this.sugOptions[this.sugActive]!);
    } else if (e.key === "Escape" && n) {
      e.preventDefault();
      e.stopPropagation();
      this.closeSuggest(f.key);
    } else {
      this.onEnter(e);
    }
  }

  private renderBody() {
    const types = this.types;
    if (!types) return html`<div class="spinner">載入中…</div>`;
    if (!types.length) {
      return html`<div class="muted">
        還沒有可用的來源類型。來源類型要在資料目錄的 config.json 的 <code>sourceTypes</code> 設定外掛的執行檔，設定後重新啟動 Lorek。
      </div>`;
    }
    const t = this.type;
    return html`${!this.editing && types.length > 1
        ? html`<div class="field">
            <label>類型</label>
            <select class="input" .value=${this.src.type} @change=${(e: Event) => this.pickType((e.target as HTMLSelectElement).value)}>
              ${types.map((x) => html`<option value=${x.id} ?selected=${x.id === this.src.type}>${x.name}${x.error ? "（無法使用）" : ""}</option>`)}
            </select>
          </div>`
        : ""}
      ${t?.error ? html`<div class="error">無法啟動這個類型的外掛：${t.error}</div>` : ""}
      ${this.field("name", "名稱")}
      ${(t?.settings ?? []).map((f) => this.settingField(f))}
      ${this.extraBusy ? html`<div class="faint">讀取其他設定…</div>` : ""}
      ${this.extraError ? html`<div class="error">無法取得其他設定：${this.extraError}</div>` : ""}
      ${this.extra.length ? html`<div class="extra-head">${t?.name}的其他設定</div>` : ""}
      ${this.extra.map((f) => this.settingField(f))}
      <div class="field">
        <label>自動標籤 <span class="faint">（選填）</span></label>
        <lorek-tags-input .value=${this.src.tags ?? []} .suggestions=${this.tagList}
          .onChange=${(v: string[]) => (this.src = { ...this.src, tags: v })}></lorek-tags-input>
        <div class="hint">從這個來源加入書架的系列，除了來源提供的標籤，還會加上這些標籤</div>
      </div>
      <div class="field">
        <label>加入書架時預設</label>
        <div>${updateModeSeg(this.src.noAutoUpdate ? "off" : this.src.noAutoDownload ? "catalog" : "download", (m) =>
          (this.src = { ...this.src, noAutoUpdate: m === "off", noAutoDownload: m === "catalog" }))}</div>
        <div class="hint">追更會定期更新目錄，自動下載還會下載新章節。作品通常不再更新的來源可以關閉，省去定期檢查。加入書架時仍可個別選擇；已在書架上的系列不受影響</div>
      </div>
      ${this.field("id", "代號", {
        disabled: this.editing,
        hint: this.editing ? "建立後不可修改" : "用於網址與閱讀進度檔，小寫英數與 -，建立後不可修改",
      })}
      <div class="test">
        <button class="btn sm" ?disabled=${this.busy || !t || !!t.error} @click=${this.test}>測試連線</button>
        ${this.result ? html`<span class="ok">${this.result}</span>` : ""}
      </div>`;
  }

  override render() {
    const t = this.type;
    const what = t ? t.name : "線上來源";
    return html`<lorek-dialog heading=${this.editing ? `編輯${what}` : `新增${what}`} .onClose=${() => this.onDone(null)}>
      ${this.renderBody()}
      ${this.error ? html`<div class="error">${this.error}</div>` : ""}
      <button slot="footer" class="btn" @click=${() => this.onDone(null)}>取消</button>
      <button slot="footer" class="btn primary" ?disabled=${this.busy || !this.types?.length} @click=${this.save}>${this.editing ? "儲存" : "新增"}</button>
    </lorek-dialog>`;
  }
}

// openSourceForm edits list[index], or adds a source when index is -1, and
// resolves with the saved list.
export function openSourceForm(list: SourceConfig[], index = -1): Promise<SourceConfig[] | null> {
  return new Promise((resolve) => {
    const f = document.createElement("lorek-source-form") as LorekSourceForm;
    f.list = list;
    f.index = index;
    f.onDone = (l) => {
      f.remove();
      resolve(l);
    };
    document.body.append(f);
  });
}
