import { css, html, LitElement } from "lit";
import { customElement, property } from "lit/decorators.js";

// A thin reading-progress line along the bottom of the screen, shown while
// a reader's bars are hidden. Readers that track scrolling set value on the
// element directly, so the page itself does not render again on each scroll.
@customElement("lorek-read-progress")
export class LorekReadProgress extends LitElement {
  // how far through the unit, from 0 to 1
  @property({ type: Number }) accessor value = 0;
  // fill from the right, for right-to-left comics
  @property({ type: Boolean }) accessor rtl = false;
  // faded out, while the reader's own bars are shown
  @property({ type: Boolean, reflect: true }) accessor off = false;

  static override styles = css`
    :host {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      height: 3px;
      z-index: 5;
      pointer-events: none;
      background: rgba(128, 128, 128, 0.15);
      transition: opacity 0.2s;
    }
    :host([off]) {
      opacity: 0;
    }
    i {
      position: absolute;
      top: 0;
      bottom: 0;
      left: 0;
      background: var(--c-accent, #3b82f6);
      opacity: 0.75;
    }
    i.rtl {
      left: auto;
      right: 0;
    }
  `;

  override render() {
    const pct = Math.min(1, Math.max(0, this.value)) * 100;
    return html`<i class=${this.rtl ? "rtl" : ""} style=${`width:${pct}%`}></i>`;
  }
}
