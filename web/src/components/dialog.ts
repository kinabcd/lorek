import { css, html, LitElement } from "lit";
import { customElement, property } from "lit/decorators.js";
import { theme } from "../styles.ts";

// A modal dialog with a header, a body slot and a footer slot. The parent
// removes it from the page in onClose.
let openDialogs = 0;

// dialogOpen tells page shortcuts to stay quiet while a dialog is shown.
export function dialogOpen(): boolean {
  return openDialogs > 0;
}

// isShortcut reports whether e is key pressed alone as a shortcut of the
// page: not while typing, nor with a dialog open.
export function isShortcut(e: KeyboardEvent, key: string): boolean {
  if (e.key !== key || e.altKey || e.ctrlKey || e.metaKey || e.isComposing || e.defaultPrevented) return false;
  const t = e.composedPath()[0] as HTMLElement | undefined;
  return !t?.closest?.("input:not([type=checkbox]),textarea,select,[contenteditable]") && !t?.isContentEditable && !dialogOpen();
}

@customElement("lorek-dialog")
export class LorekDialog extends LitElement {
  @property()
  accessor heading = "";

  @property({ type: Boolean })
  accessor wide = false;

  @property({ attribute: false })
  accessor onClose: () => void = () => {};

  static override styles = [
    theme,
    css`
      :host {
        position: fixed;
        inset: 0;
        z-index: 100;
        display: flex;
        justify-content: center;
        align-items: flex-start;
        padding: 6vh 16px 16px;
        background: var(--c-backdrop);
        overflow-y: auto;
      }
      .dialog {
        width: 100%;
        max-width: 560px;
        background: var(--c-surface);
        border: 1px solid var(--c-border);
        border-radius: 10px;
        box-shadow: 0 20px 50px var(--c-shadow);
      }
      :host([wide]) .dialog {
        max-width: 760px;
      }
      header,
      footer {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 14px 18px;
      }
      header {
        border-bottom: 1px solid var(--c-divider);
        font-weight: 600;
        font-size: 15px;
      }
      header > span {
        flex: 1;
        overflow-wrap: anywhere;
      }
      footer {
        border-top: 1px solid var(--c-divider);
        justify-content: flex-end;
      }
      .body {
        padding: 16px 18px;
        display: grid;
        gap: 14px;
        grid-template-columns: minmax(0, 1fr);
      }
      @media (max-width: 640px) {
        :host {
          padding: 0;
          align-items: flex-end;
        }
        .dialog {
          border-radius: 14px 14px 0 0;
          max-height: 92dvh;
          overflow-y: auto;
          padding-bottom: env(safe-area-inset-bottom);
        }
      }
    `,
  ];

  private onKey = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      this.onClose();
    }
  };

  override connectedCallback(): void {
    super.connectedCallback();
    openDialogs++;
    document.addEventListener("keydown", this.onKey);
  }

  override disconnectedCallback(): void {
    openDialogs--;
    document.removeEventListener("keydown", this.onKey);
    super.disconnectedCallback();
  }

  override firstUpdated(): void {
    // Focus the first input of the slotted content.
    requestAnimationFrame(() => {
      const first = this.querySelector<HTMLElement>("input:not([type=file]), textarea, select")
        ?? this.querySelector<HTMLElement>("*")?.shadowRoot?.querySelector<HTMLElement>("input:not([type=file]), textarea");
      first?.focus();
    });
  }

  override render() {
    return html`<div class="dialog" role="dialog" aria-modal="true" @click=${(e: Event) => e.stopPropagation()}>
        <header><span>${this.heading}</span><button class="btn ghost sm icon" title="關閉" @click=${() => this.onClose()}>✕</button></header>
        <div class="body"><slot></slot></div>
        <footer><slot name="footer"></slot></footer>
      </div>`;
  }
}

// ---- promise helpers built on lorek-dialog ----

function open(heading: string, build: (close: (v: unknown) => void, dlg: LorekDialog) => void): Promise<unknown> {
  return new Promise((resolve) => {
    const dlg = document.createElement("lorek-dialog") as LorekDialog;
    dlg.heading = heading;
    const close = (v: unknown) => {
      dlg.remove();
      resolve(v);
    };
    dlg.onClose = () => close(undefined);
    dlg.addEventListener("click", () => close(undefined));
    build(close, dlg);
    document.body.append(dlg);
  });
}

function button(label: string, cls: string, onClick: () => void): HTMLButtonElement {
  const b = document.createElement("button");
  b.className = "btn " + cls;
  b.textContent = label;
  b.slot = "footer";
  // Light DOM buttons are styled through the document; give them inline
  // styles that match .btn.
  Object.assign(b.style, {
    height: "32px",
    padding: "0 14px",
    borderRadius: "6px",
    border: "1px solid var(--c-border-strong)",
    background: "var(--c-raised)",
    color: "var(--c-text)",
    cursor: "pointer",
    font: "inherit",
  });
  if (cls === "primary") Object.assign(b.style, { background: "var(--c-accent)", color: "var(--c-on-accent)", borderColor: "transparent", fontWeight: "600" });
  if (cls === "danger") Object.assign(b.style, { color: "var(--c-danger)", borderColor: "var(--c-danger-border)" });
  b.addEventListener("click", onClick);
  return b;
}

const inputStyle = {
  height: "34px",
  padding: "0 10px",
  borderRadius: "6px",
  border: "1px solid var(--c-border-strong)",
  background: "var(--c-input)",
  color: "var(--c-text)",
  font: "inherit",
  width: "100%",
  boxSizing: "border-box",
};

export interface ConfirmOptions {
  ok?: string;
  danger?: boolean;
  // typeToConfirm requires typing this text before OK is enabled.
  typeToConfirm?: string;
}

export function confirmDialog(heading: string, message: string, opts: ConfirmOptions = {}): Promise<boolean> {
  return open(heading, (close, dlg) => {
    const p = document.createElement("div");
    p.style.lineHeight = "1.6";
    p.style.whiteSpace = "pre-wrap";
    p.textContent = message;
    dlg.append(p);
    const ok = button(opts.ok ?? "確定", opts.danger ? "danger" : "primary", () => close(true));
    if (opts.typeToConfirm) {
      const hint = document.createElement("div");
      hint.style.fontSize = "13px";
      hint.style.color = "var(--c-muted)";
      hint.textContent = `請輸入「${opts.typeToConfirm}」確認：`;
      const input = document.createElement("input");
      Object.assign(input.style, inputStyle);
      ok.disabled = true;
      ok.style.opacity = "0.5";
      input.addEventListener("input", () => {
        ok.disabled = input.value !== opts.typeToConfirm;
        ok.style.opacity = ok.disabled ? "0.5" : "1";
      });
      input.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && !ok.disabled) close(true);
      });
      dlg.append(hint, input);
    }
    dlg.append(button("取消", "", () => close(false)), ok);
  }).then((v) => v === true);
}

// confirmCheckDialog is confirmDialog with checkboxes under the message. It
// resolves to whether the boxes were ticked (checked is the first, checks
// all of them), or null when cancelled.
export function confirmCheckDialog(
  heading: string,
  message: string,
  check: CheckOption | CheckOption[],
  opts: Pick<ConfirmOptions, "ok" | "danger"> = {},
): Promise<{ checked: boolean; checks: boolean[] } | null> {
  const checks = Array.isArray(check) ? check : [check];
  return open(heading, (close, dlg) => {
    const p = document.createElement("div");
    p.style.lineHeight = "1.6";
    p.style.whiteSpace = "pre-wrap";
    p.textContent = message;
    dlg.append(p);
    const boxes = checks.map((c) => {
      const row = document.createElement("label");
      Object.assign(row.style, { display: "flex", alignItems: "center", gap: "6px", cursor: "pointer" });
      const box = document.createElement("input");
      box.type = "checkbox";
      box.checked = c.checked;
      row.append(box, document.createTextNode(c.label));
      dlg.append(row);
      return box;
    });
    bindChecks(checks, boxes);
    const result = () => ({ checked: !!boxes[0]?.checked, checks: boxes.map((b) => b.checked) });
    dlg.append(
      button("取消", "", () => close(null)),
      button(opts.ok ?? "確定", opts.danger ? "danger" : "primary", () => close(result())),
    );
  }).then((v) => (v && typeof v === "object" ? (v as { checked: boolean; checks: boolean[] }) : null));
}

export function promptDialog(heading: string, label: string, value = "", hint = ""): Promise<string | null> {
  return promptCheckDialog(heading, label, value, hint).then((r) => r?.value ?? null);
}

// A checkbox of a dialog. Ticking one of a group unticks the others. One
// that needs another, given by its place, is ticked only together with it.
export interface CheckOption {
  label: string;
  checked: boolean;
  group?: string;
  needs?: number;
}

function bindChecks(checks: CheckOption[], boxes: HTMLInputElement[]) {
  boxes.forEach((b, i) => {
    const c = checks[i]!;
    b.addEventListener("change", () => {
      checks.forEach((o, k) => {
        if (b.checked && k !== i && c.group && o.group === c.group) boxes[k]!.checked = false;
        if (b.checked && c.needs === k) boxes[k]!.checked = true;
        if (!b.checked && o.needs === i) boxes[k]!.checked = false;
      });
    });
  });
}

// promptCheckDialog is promptDialog with checkboxes under the input, when
// check is given: checked is the first box, checks all of them.
export function promptCheckDialog(
  heading: string,
  label: string,
  value = "",
  hint = "",
  check?: CheckOption | CheckOption[],
): Promise<{ value: string; checked: boolean; checks: boolean[] } | null> {
  const checks = check ? (Array.isArray(check) ? check : [check]) : [];
  const boxes: HTMLInputElement[] = [];
  return open(heading, (close, dlg) => {
    const l = document.createElement("label");
    l.style.fontSize = "12px";
    l.style.color = "var(--c-muted)";
    l.textContent = label;
    const input = document.createElement("input");
    Object.assign(input.style, inputStyle);
    input.value = value;
    const submit = () => {
      const v = input.value.trim();
      if (v) close({ value: v, checked: boxes[0]?.checked ?? false, checks: boxes.map((b) => b.checked) });
    };
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") submit();
    });
    const box = document.createElement("div");
    Object.assign(box.style, { display: "grid", gap: "5px" });
    box.append(l, input);
    if (hint) {
      const h = document.createElement("div");
      Object.assign(h.style, { fontSize: "12px", color: "var(--c-muted)" });
      h.textContent = hint;
      box.append(h);
    }
    for (const c of checks) {
      const row = document.createElement("label");
      Object.assign(row.style, { display: "flex", alignItems: "center", gap: "6px", marginTop: "6px", cursor: "pointer" });
      const b = document.createElement("input");
      b.type = "checkbox";
      b.checked = c.checked;
      boxes.push(b);
      row.append(b, document.createTextNode(c.label));
      box.append(row);
    }
    bindChecks(checks, boxes);
    dlg.append(box);
    dlg.append(button("取消", "", () => close(null)), button("確定", "primary", submit));
    requestAnimationFrame(() => {
      input.focus();
      input.select();
    });
  }).then((v) => (v && typeof v === "object" ? (v as { value: string; checked: boolean; checks: boolean[] }) : null));
}

// copyDialog shows text to copy elsewhere, with a copy button.
export function copyDialog(heading: string, message: string, text: string, hint = ""): Promise<void> {
  return open(heading, (close, dlg) => {
    const box = document.createElement("div");
    Object.assign(box.style, { display: "grid", gap: "8px" });
    const p = document.createElement("div");
    Object.assign(p.style, { lineHeight: "1.6", whiteSpace: "pre-wrap" });
    p.textContent = message;
    const input = document.createElement("input");
    Object.assign(input.style, inputStyle, { fontFamily: "var(--font-mono, monospace)", fontSize: "13px" });
    input.readOnly = true;
    input.value = text;
    input.addEventListener("focus", () => input.select());
    box.append(p, input);
    if (hint) {
      const h = document.createElement("div");
      Object.assign(h.style, { fontSize: "12px", color: "var(--c-muted)", lineHeight: "1.6" });
      h.textContent = hint;
      box.append(h);
    }
    dlg.append(box);
    const copy = button("複製", "primary", async () => {
      input.select();
      let ok = false;
      try {
        // The clipboard API is only there on https or localhost.
        await navigator.clipboard.writeText(text);
        ok = true;
      } catch {
        input.select();
        ok = document.execCommand("copy");
      }
      copy.textContent = ok ? "已複製" : "請手動複製";
    });
    dlg.append(button("關閉", "", () => close(undefined)), copy);
    requestAnimationFrame(() => input.select());
  }).then(() => undefined);
}

export interface Choice {
  value: string;
  label: string;
}

export function chooseDialog(heading: string, label: string, choices: Choice[], value: string): Promise<string | null> {
  return open(heading, (close, dlg) => {
    const l = document.createElement("label");
    l.style.fontSize = "12px";
    l.style.color = "var(--c-muted)";
    l.textContent = label;
    const sel = document.createElement("select");
    Object.assign(sel.style, inputStyle);
    for (const c of choices) {
      const o = document.createElement("option");
      o.value = c.value;
      o.textContent = c.label;
      o.selected = c.value === value;
      sel.append(o);
    }
    const box = document.createElement("div");
    Object.assign(box.style, { display: "grid", gap: "5px" });
    box.append(l, sel);
    dlg.append(box);
    dlg.append(button("取消", "", () => close(null)), button("確定", "primary", () => close(sel.value)));
  }).then((v) => (typeof v === "string" ? v : null));
}

export interface MenuItem {
  label: string;
  danger?: boolean;
  run: () => void;
}

// menuDialog lists actions as full-width buttons (the mobile "⋯" menu).
export function menuDialog(heading: string, items: MenuItem[]): void {
  void open(heading, (close, dlg) => {
    const box = document.createElement("div");
    Object.assign(box.style, { display: "grid", gap: "8px" });
    for (const it of items) {
      const b = button(it.label, it.danger ? "danger" : "", () => {
        close(undefined);
        it.run();
      });
      b.removeAttribute("slot");
      Object.assign(b.style, { height: "42px", width: "100%" });
      box.append(b);
    }
    dlg.append(box);
    dlg.append(button("取消", "", () => close(undefined)));
  });
}
