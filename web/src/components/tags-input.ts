import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import type { CountItem } from "../api.ts";
import { theme } from "../styles.ts";

// A list of values shown as chips. Enter or a comma adds the typed value,
// Backspace on an empty input removes the last one, and known values are
// suggested while typing.
@customElement("lorek-tags-input")
export class LorekTagsInput extends LitElement {
  @property({ attribute: false })
  accessor value: string[] = [];

  @property({ attribute: false })
  accessor suggestions: CountItem[] = [];

  @property()
  accessor placeholder = "輸入後按 Enter";

  @property({ attribute: false })
  accessor onChange: (v: string[]) => void = () => {};

  @state()
  accessor text = "";

  @state()
  accessor active = 0;

  static override styles = [
    theme,
    css`
      :host {
        display: block;
        position: relative;
      }
      .box {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        align-items: center;
        min-height: 34px;
        padding: 4px 6px;
        border: 1px solid var(--c-border-strong);
        border-radius: 6px;
        background: var(--c-input);
        cursor: text;
      }
      .box:focus-within {
        border-color: var(--c-accent);
      }
      .chip {
        cursor: default;
      }
      .chip button {
        all: unset;
        cursor: pointer;
        color: var(--c-faint);
        padding: 0 2px;
      }
      input {
        flex: 1;
        min-width: 80px;
        border: 0;
        background: transparent;
        outline: 0;
        height: 24px;
      }
      .suggest {
        position: absolute;
        left: 0;
        right: 0;
        top: 100%;
        z-index: 5;
        margin-top: 4px;
        border: 1px solid var(--c-border);
        border-radius: 6px;
        background: var(--c-raised);
        font-size: 13px;
        box-shadow: 0 8px 20px var(--c-shadow);
        max-height: 200px;
        overflow-y: auto;
      }
      .suggest div {
        padding: 6px 10px;
        cursor: pointer;
      }
      .suggest div.on {
        background: var(--c-hover);
      }
    `,
  ];

  private get suggested(): CountItem[] {
    const t = this.text.trim().toLowerCase();
    if (!t) return [];
    return this.suggestions.filter((s) => s.name.toLowerCase().includes(t) && !this.value.includes(s.name)).slice(0, 8);
  }

  private add(v: string) {
    const parts = v
      .split(/[,，、]/)
      .map((s) => s.trim())
      .filter((s) => s && !this.value.includes(s));
    this.text = "";
    this.active = 0;
    if (parts.length) this.onChange([...this.value, ...new Set(parts)]);
  }

  private removeAt(i: number) {
    this.onChange(this.value.filter((_, j) => j !== i));
  }

  // commit adds any pending text; forms call this before saving.
  commit(): string[] {
    if (this.text.trim()) {
      const v = [...this.value, ...this.text.split(/[,，、]/).map((s) => s.trim()).filter((s) => s && !this.value.includes(s))];
      this.text = "";
      this.onChange(v);
      return v;
    }
    return this.value;
  }

  private onKey(e: KeyboardEvent) {
    const m = this.suggested;
    if (e.isComposing) return;
    if (e.key === "Enter" || e.key === ",") {
      e.preventDefault();
      if (m.length && this.active < m.length && e.key === "Enter") this.add(m[this.active]!.name);
      else this.add(this.text);
    } else if (e.key === "Escape" && this.text) {
      e.stopPropagation();
      this.text = "";
    } else if (e.key === "Backspace" && this.text === "" && this.value.length) {
      this.removeAt(this.value.length - 1);
    } else if (e.key === "ArrowDown" && m.length) {
      e.preventDefault();
      this.active = (this.active + 1) % m.length;
    } else if (e.key === "ArrowUp" && m.length) {
      e.preventDefault();
      this.active = (this.active + m.length - 1) % m.length;
    }
  }

  override render() {
    const m = this.suggested;
    return html`<div class="box" @click=${() => this.renderRoot.querySelector("input")?.focus()}>
        ${this.value.map((v, i) => html`<span class="chip">${v}<button title="移除" @click=${() => this.removeAt(i)}>✕</button></span>`)}
        <input
          .value=${this.text}
          placeholder=${this.value.length ? "" : this.placeholder}
          @input=${(e: Event) => {
            this.text = (e.target as HTMLInputElement).value;
            this.active = 0;
          }}
          @keydown=${this.onKey}
          @blur=${() => setTimeout(() => this.text.trim() && this.add(this.text), 150)}
        />
      </div>
      ${m.length
        ? html`<div class="suggest">
            ${m.map(
              (s, i) => html`<div class=${i === this.active ? "on" : ""} @mousedown=${(e: Event) => {
                e.preventDefault();
                this.add(s.name);
              }}>${s.name}（${s.count}）</div>`,
            )}
          </div>`
        : ""}`;
  }
}
