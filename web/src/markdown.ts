import DOMPurify from "dompurify";
import { marked } from "marked";

// renderMarkdown turns a novel unit into sanitized HTML (spec §5.3).
// Relative image paths are resolved against assetBase, the asset URL of the
// book; links to other sites open in a new tab. With deferred, their address
// is put in data-src instead of src, for showImage.
export function renderMarkdown(src: string, assetBase: string, deferred = false): string {
  const html = marked.parse(prepare(src), { gfm: true, breaks: false, async: false }) as string;
  currentBase = assetBase;
  defer = deferred;
  try {
    return DOMPurify.sanitize(html);
  } finally {
    currentBase = "";
  }
}

// prepare turns plain text without blank-line paragraphs into one paragraph
// per line, so text files read as intended (spec §5.3).
function prepare(src: string): string {
  const text = src.replace(/\r\n?/g, "\n");
  const lines = text.split("\n").filter((l) => l.trim() !== "");
  const hasBlank = /\n[ \t]*\n/.test(text.trim());
  if (hasBlank || lines.length < 2) return text;
  return lines.join("\n\n");
}

let currentBase = "";
let defer = false;

const absolute = /^[a-z][a-z0-9+.-]*:/i;

DOMPurify.addHook("afterSanitizeAttributes", (node) => {
  if (node instanceof HTMLAnchorElement) {
    const href = node.getAttribute("href") ?? "";
    if (absolute.test(href)) {
      node.target = "_blank";
      node.rel = "noopener noreferrer";
    }
  }
  if (node instanceof HTMLImageElement) {
    const src = node.getAttribute("src") ?? "";
    if (src && !absolute.test(src) && !src.startsWith("/") && currentBase) {
      // marked already percent-encodes non-ASCII paths ("插圖" becomes
      // "%E6%8F%92%E5%9C%96"), so each part is decoded before it is encoded
      // once; encoding it again made such images 404.
      const clean = src.replace(/^\.\//, "").split("/").map((p) => encodeURIComponent(decodePart(p))).join("/");
      node.setAttribute(defer ? "data-src" : "src", currentBase + clean);
      if (defer) node.removeAttribute("src");
    }
    node.setAttribute("loading", "lazy");
  }
});

// decodePart undoes percent-encoding of a path part, leaving a part that is
// not valid percent-encoding, such as "100%.png", as it is.
function decodePart(p: string): string {
  try {
    return decodeURIComponent(p);
  } catch {
    return p;
  }
}
