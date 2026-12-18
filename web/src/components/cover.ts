import { css, html, LitElement } from "lit";
import { customElement, property, state } from "lit/decorators.js";
import { coverURL } from "../api.ts";

// A 3:4 series cover. Without an image (or when it fails to load) it shows
// the series name on a coloured background derived from the name.
@customElement("lorek-cover")
export class LorekCover extends LitElement {
  @property()
  accessor sid = "";

  @property()
  accessor name = "";

  @property()
  accessor version = "";

  // src overrides the cover address, for covers of online sources.
  @property()
  accessor src = "";

  // progress is 0..1; negative hides the bar.
  @property({ type: Number })
  accessor progress = -1;

  @state()
  accessor failed = false;

  static override styles = css`
    :host {
      display: block;
      position: relative;
      aspect-ratio: 3 / 4;
      border-radius: 6px;
      overflow: hidden;
      background: var(--c-raised);
    }
    img {
      display: block;
      width: 100%;
      height: 100%;
      object-fit: cover;
    }
    .text {
      position: absolute;
      inset: 0;
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 12%;
      text-align: center;
      font-family: serif;
      font-weight: 700;
      font-size: var(--cover-font, 17px);
      line-height: 1.35;
      color: #fff;
      text-shadow: 0 1px 3px rgba(0, 0, 0, 0.45);
      overflow-wrap: anywhere;
      overflow: hidden;
    }
    .bar {
      position: absolute;
      left: 0;
      right: 0;
      bottom: 0;
      height: 4px;
      background: rgba(0, 0, 0, 0.35);
    }
    .bar i {
      display: block;
      height: 100%;
      background: var(--c-accent);
    }
  `;

  override willUpdate(changed: Map<string, unknown>): void {
    if (changed.has("version") || changed.has("sid") || changed.has("src")) this.failed = false;
  }

  override render() {
    const url = this.src || (this.version ? coverURL(this.sid, this.version) : "");
    return html`${url && !this.failed
        ? html`<img src=${url} alt="" loading="lazy" decoding="async" @error=${() => (this.failed = true)} />`
        : html`<div class="text" style=${`background:${gradient(this.name)}`}>${this.name}</div>`}
      ${this.progress >= 0 ? html`<div class="bar"><i style=${`width:${Math.round(Math.min(1, this.progress) * 100)}%`}></i></div>` : ""}`;
  }
}

function gradient(name: string): string {
  let h = 0;
  for (const c of name) h = (h * 31 + c.codePointAt(0)!) >>> 0;
  const a = h % 360;
  return `linear-gradient(160deg, hsl(${a} 55% 52%), hsl(${(a + 40) % 360} 60% 28%))`;
}
