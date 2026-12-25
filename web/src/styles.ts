import { css } from "lit";

// Shared styles for every component. Colours are the CSS variables declared
// in index.html, which reach into every shadow root.
export const theme = css`
  :host {
    color: var(--c-text);
    font-family: var(--c-font);
    -webkit-tap-highlight-color: transparent;
  }
  * {
    box-sizing: border-box;
  }
  a {
    color: var(--c-link);
    text-decoration: none;
  }
  button,
  input,
  select,
  textarea {
    font: inherit;
    color: inherit;
  }
  [hidden] {
    display: none !important;
  }
  .muted {
    color: var(--c-muted);
  }
  .faint {
    color: var(--c-faint);
  }
  .error {
    color: var(--c-danger);
    font-size: 13px;
  }
  h1 {
    margin: 0;
    font-size: 22px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }

  /* layout */
  .topbar {
    position: sticky;
    top: 0;
    z-index: 20;
    display: flex;
    align-items: center;
    gap: 8px;
    height: 52px;
    padding: 0 12px 0 16px;
    padding-top: env(safe-area-inset-top);
    box-sizing: content-box;
    background: var(--c-surface);
    border-bottom: 1px solid var(--c-border);
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  .wrap {
    max-width: 1200px;
    margin: 0 auto;
    padding: 20px 16px 60px;
    padding-bottom: calc(60px + env(safe-area-inset-bottom));
  }
  .card {
    background: var(--c-surface);
    border: 1px solid var(--c-border);
    border-radius: 8px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .wraprow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  /* buttons */
  .btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    height: 32px;
    padding: 0 12px;
    border-radius: 6px;
    border: 1px solid var(--c-border-strong);
    background: var(--c-raised);
    color: var(--c-text);
    cursor: pointer;
    white-space: nowrap;
    font-size: 14px;
    text-decoration: none;
    user-select: none;
  }
  .btn:hover {
    background: var(--c-hover);
  }
  .btn:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .btn.primary {
    background: var(--c-accent);
    color: var(--c-on-accent);
    border-color: transparent;
    font-weight: 600;
  }
  .btn.danger {
    color: var(--c-danger);
    border-color: var(--c-danger-border);
  }
  .btn.ghost {
    background: transparent;
    border-color: transparent;
  }
  .btn.ghost:hover {
    background: var(--c-hover);
  }
  .btn.sm {
    height: 28px;
    padding: 0 8px;
    font-size: 13px;
  }
  .btn.icon {
    width: 36px;
    padding: 0;
  }
  .btn.sm.icon {
    width: 28px;
  }

  /* form */
  .input {
    height: 34px;
    padding: 0 10px;
    border-radius: 6px;
    border: 1px solid var(--c-border-strong);
    background: var(--c-input);
    min-width: 0;
  }
  .input:focus,
  textarea.input:focus {
    outline: none;
    border-color: var(--c-accent);
  }
  textarea.input {
    height: auto;
    min-height: 80px;
    padding: 8px 10px;
    resize: vertical;
    line-height: 1.6;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .field > .seg {
    align-self: flex-start;
  }
  .field > label,
  .label {
    font-size: 12px;
    color: var(--c-muted);
  }
  .hint {
    font-size: 12px;
    color: var(--c-muted);
  }
  code {
    font-family: var(--c-font-mono);
    background: var(--c-raised);
    padding: 0 4px;
    border-radius: 3px;
    font-size: 0.92em;
  }

  /* segmented control */
  .seg {
    display: inline-flex;
    border: 1px solid var(--c-border-strong);
    border-radius: 6px;
    overflow: hidden;
    flex: none;
  }
  .seg button {
    all: unset;
    padding: 5px 12px;
    cursor: pointer;
    font-size: 14px;
    text-align: center;
  }
  .seg button + button {
    border-left: 1px solid var(--c-border);
  }
  .seg button.on {
    background: var(--c-accent);
    color: var(--c-on-accent);
  }

  /* chips and badges */
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 9px;
    border-radius: 999px;
    font-size: 12px;
    background: var(--c-raised);
    border: 1px solid var(--c-border);
    color: var(--c-text-soft);
    cursor: pointer;
    white-space: nowrap;
  }
  .chip.on {
    border-color: var(--c-accent);
    color: var(--c-accent);
  }
  .badge {
    font-size: 11px;
    padding: 1px 6px;
    border-radius: 4px;
    font-weight: 600;
    white-space: nowrap;
  }
  .badge.ongoing {
    background: var(--c-warn-bg);
    color: var(--c-warn);
  }
  .badge.completed {
    background: var(--c-ok-bg);
    color: var(--c-ok);
  }
  .badge.kind {
    background: var(--c-raised);
    color: var(--c-muted);
    border: 1px solid var(--c-border);
  }

  .empty {
    padding: 40px 16px;
    text-align: center;
    color: var(--c-muted);
  }
  .spinner {
    display: flex;
    justify-content: center;
    padding: 60px 0;
    color: var(--c-muted);
  }

  @media (min-width: 641px) {
    .m-only {
      display: none !important;
    }
  }
  @media (max-width: 640px) {
    .d-only {
      display: none !important;
    }
    .wrap {
      padding: 14px 12px 90px;
    }
    .topbar {
      height: 48px;
      padding-left: 8px;
      padding-right: 8px;
    }
    h1 {
      font-size: 19px;
    }
  }
`;

// The bar at the bottom of the screen with the actions of a mode of the page,
// such as picking: <div class="bottom-bar"><div class="inner">…. The page
// takes "with-bar" on its wrap to leave room for it.
export const bottomBar = css`
  .bottom-bar {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 20;
    background: var(--c-surface);
    border-top: 1px solid var(--c-border);
    box-shadow: 0 -2px 10px rgba(0, 0, 0, 0.12);
    padding-bottom: env(safe-area-inset-bottom);
  }
  .bottom-bar .inner {
    max-width: 1200px;
    margin: 0 auto;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
    padding: 10px 16px;
  }
  .bottom-bar .hint {
    font-size: 12px;
  }
  .bottom-bar .count {
    font-weight: 600;
  }
  .wrap.with-bar {
    padding-bottom: calc(160px + env(safe-area-inset-bottom));
  }
  @media (max-width: 700px) {
    .bottom-bar .inner {
      gap: 6px;
      padding: 8px 12px;
    }
    .bottom-bar .hint {
      display: none;
    }
  }
`;
