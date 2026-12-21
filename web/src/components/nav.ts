import { css, html, LitElement } from "lit";
import { customElement, property } from "lit/decorators.js";
import { backTo, goBack } from "../router.ts";
import { dialogOpen } from "./dialog.ts";
import { theme } from "../styles.ts";

export interface Crumb {
  label: string;
  // omitted for the current page
  href?: string;
}

// The start of every top bar: a back button (browser history), the app icon
// (home, the shelf) and, on wide screens, breadcrumbs. On the shelf itself,
// pass no crumbs to show the app name instead. The "c" key goes up one level
// of the breadcrumbs.
@customElement("lorek-nav")
export class LorekNav extends LitElement {
  @property({ attribute: false }) accessor crumbs: Crumb[] = [];
  // where the back button goes when there is no earlier page of this app
  @property() accessor fallback = "#/";

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("keydown", this.onKey);
  }

  override disconnectedCallback(): void {
    window.removeEventListener("keydown", this.onKey);
    super.disconnectedCallback();
  }

  private onKey = (e: KeyboardEvent) => {
    if (e.key !== "c" || e.altKey || e.ctrlKey || e.metaKey || e.isComposing || e.defaultPrevented) return;
    const t = e.composedPath()[0] as HTMLElement | undefined;
    if (t?.closest?.("input,textarea,select,[contenteditable]") || t?.isContentEditable || dialogOpen()) return;
    if (this.crumbs.length === 0) return;
    // the home icon stands before the first crumb
    const up = this.crumbs.findLast((c) => c.href)?.href ?? "#/";
    e.preventDefault();
    if (!backTo(up)) location.hash = up;
  };

  static override styles = [
    theme,
    css`
      :host {
        display: flex;
        align-items: center;
        gap: 4px;
        min-width: 0;
        flex: 0 1 auto;
      }
      .home {
        display: flex;
        align-items: center;
        gap: 8px;
        flex: none;
        padding: 4px;
        border-radius: 6px;
        color: var(--c-text);
        font-weight: 700;
        font-size: 18px;
      }
      .home:hover {
        background: var(--c-hover);
      }
      .home img {
        width: 24px;
        height: 24px;
        display: block;
      }
      .back {
        font-size: 18px;
        flex: none;
      }
      .crumbs {
        display: flex;
        align-items: center;
        min-width: 0;
        margin-left: 4px;
        font-size: 14px;
        white-space: nowrap;
      }
      .crumbs a {
        color: var(--c-muted);
        padding: 4px 6px;
        border-radius: 6px;
        flex: none;
      }
      .crumbs a:hover {
        color: var(--c-text);
        background: var(--c-hover);
      }
      .crumbs .sep {
        color: var(--c-faint);
        padding: 0 2px;
        flex: none;
      }
      .crumbs .cur {
        padding: 4px 6px;
        font-weight: 600;
        overflow: hidden;
        text-overflow: ellipsis;
        min-width: 0;
      }
    `,
  ];

  // follow goes back to the page of a crumb when it is the one before,
  // rather than opening it again at the top.
  private follow(e: MouseEvent, to: string) {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (backTo(to)) e.preventDefault();
  }

  override render() {
    const root = this.crumbs.length === 0;
    return html`${root
        ? ""
        : html`<button class="btn ghost icon back" title="上一頁" aria-label="上一頁" @click=${() => goBack(this.fallback)}>←</button>`}
      <a class="home" href="#/" title="書架"><img src="icon.svg" alt="" />${root ? "Lorek" : ""}</a>
      ${root
        ? ""
        : html`<nav class="crumbs d-only">
            ${this.crumbs.map(
              (c, i) => html`${i ? html`<span class="sep">›</span>` : ""}${c.href ? html`<a href=${c.href} @click=${(e: MouseEvent) => this.follow(e, c.href!)}>${c.label}</a>` : html`<span class="cur">${c.label}</span>`}`,
            )}
          </nav>`}`;
  }
}
