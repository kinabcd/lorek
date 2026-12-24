import { html } from "lit";
import type { UpdateMode } from "../api.ts";

const modes: [UpdateMode, string, string][] = [
  ["download", "自動下載", "定期更新目錄，並下載新章節"],
  ["catalog", "追更", "定期更新目錄；新章節列在系列頁，不下載"],
  ["off", "關閉", "不自動檢查"],
];

// updateModeSeg is the control that picks an update mode.
export function updateModeSeg(mode: UpdateMode, pick: (m: UpdateMode) => void) {
  return html`<div class="seg">
    ${modes.map(
      ([m, label, title]) => html`<button type="button" class=${mode === m ? "on" : ""} title=${title} @click=${() => mode !== m && pick(m)}>${label}</button>`,
    )}
  </div>`;
}

// updateModeField is the control in a dialog that adds a link, with what
// the mode picked does.
export function updateModeField(mode: UpdateMode, pick: (m: UpdateMode) => void) {
  return html`<div class="field" style="display:grid;gap:5px">
    <label>來源有新章節時</label>
    <div>${updateModeSeg(mode, pick)}</div>
    <div class="hint">${modes.find(([m]) => m === mode)![2]}。</div>
  </div>`;
}

// The boxes of a dialog for the update mode, to go last: the second needs
// the first. at is the place of the first among all boxes.
export function updateModeChecks(mode: UpdateMode, at: number) {
  return [
    { label: "追更（定期更新目錄）", checked: mode !== "off" },
    { label: "自動下載新章節", checked: mode === "download", needs: at },
  ];
}

export function updateModeOfChecks(update: boolean | undefined, download: boolean | undefined): UpdateMode {
  return download ? "download" : update ? "catalog" : "off";
}
