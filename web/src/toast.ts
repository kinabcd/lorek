// A small message at the bottom of the screen, for errors and confirmations.

let box: HTMLDivElement | null = null;

export function toast(message: string, kind: "error" | "info" = "info"): void {
  if (!box) {
    box = document.createElement("div");
    Object.assign(box.style, {
      position: "fixed",
      left: "50%",
      bottom: "calc(24px + env(safe-area-inset-bottom))",
      transform: "translateX(-50%)",
      zIndex: "1000",
      display: "flex",
      flexDirection: "column",
      gap: "8px",
      alignItems: "center",
      pointerEvents: "none",
      maxWidth: "calc(100vw - 32px)",
    });
    document.body.append(box);
  }
  const el = document.createElement("div");
  el.textContent = message;
  Object.assign(el.style, {
    padding: "10px 16px",
    borderRadius: "8px",
    background: kind === "error" ? "var(--c-danger)" : "var(--c-raised)",
    color: kind === "error" ? "#fff" : "var(--c-text)",
    border: "1px solid var(--c-border-strong)",
    boxShadow: "0 8px 24px var(--c-shadow)",
    fontSize: "14px",
    pointerEvents: "auto",
  });
  box.append(el);
  setTimeout(() => el.remove(), kind === "error" ? 6000 : 3000);
}

// showError reports a failed action.
export function showError(err: unknown): void {
  console.error(err);
  toast(err instanceof Error ? err.message : String(err), "error");
}
