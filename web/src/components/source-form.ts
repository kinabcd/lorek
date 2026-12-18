import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import * as api from "../api.ts";
import type { CountItem, SourceConfig, SourceField, SourceType } from "../api.ts";
import { theme } from "../styles.ts";
import "./dialog.ts";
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
  // the user changed the id or name, so a change of type keeps them
  private touched = false;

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
    this.src = { id: sid, type: id, name, settings, tags: this.src.tags, noAutoUpdate: this.src.noAutoUpdate };
    this.result = "";
  }

  private set(key: "id" | "name", v: string) {
    this.touched = true;
    this.src = { ...this.src, [key]: v };
    this.result = "";
  }

  private setting(key: string, v: string) {
    this.src = { ...this.src, settings: { ...this.src.settings, [key]: v } };
    this.result = "";
  }

  private check(): string {
    const s = this.src;
    const t = this.type;
    if (!t) return "請選擇類型";
    if (t.error) return `無法使用這個類型：${t.error}`;
    if (!s.name.trim()) return "請輸入名稱";
    for (const f of t.settings) {
      if (f.required && !(s.settings?.[f.key] ?? "").trim()) return `請輸入${f.label}`;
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
    for (const f of this.type?.settings ?? []) {
      let v = s.settings?.[f.key] ?? "";
      if (f.type !== "password") v = v.trim();
      if (f.type === "url") v = v.replace(/\/+$/, "");
      if (v) settings[f.key] = v;
    }
    const tags = (s.tags ?? []).map((t) => t.trim()).filter((t, i, a) => t && a.indexOf(t) === i);
    return { id: s.id, type: s.type, name: s.name.trim(), settings, ...(tags.length ? { tags } : {}), ...(s.noAutoUpdate ? { noAutoUpdate: true } : {}) };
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
      <div class="field">
        <label>自動標籤 <span class="faint">（選填）</span></label>
        <lorek-tags-input .value=${this.src.tags ?? []} .suggestions=${this.tagList}
          .onChange=${(v: string[]) => (this.src = { ...this.src, tags: v })}></lorek-tags-input>
        <div class="hint">從這個來源加入書架的系列，除了來源提供的標籤，還會加上這些標籤</div>
      </div>
      <div class="field">
        <label style="display:flex;align-items:center;gap:6px;cursor:pointer">
          <input type="checkbox" .checked=${!this.src.noAutoUpdate}
            @change=${(e: Event) => (this.src = { ...this.src, noAutoUpdate: !(e.target as HTMLInputElement).checked })} />
          加入書架時預設自動追更
        </label>
        <div class="hint">作品通常不再更新的來源可以關閉，省去定期檢查。加入書架時仍可個別選擇；已在書架上的系列不受影響</div>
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
