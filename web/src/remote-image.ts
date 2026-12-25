import { noChange } from "lit";
import { AsyncDirective, directive, type ElementPart, type PartInfo, PartType } from "lit/async-directive.js";

// Images of online sources. Lorek fetches them in the background: asked with
// "Prefer: respond-async" it answers 202 with the progress until the image is
// here, and is asked again a little later. A slow site so takes up none of
// the few connections the browser opens to Lorek, which other requests need.

// ImageProgress counts bytes; total is missing when the site does not tell.
export interface ImageProgress {
  received: number;
  total?: number;
}

type OnProgress = (p: ImageProgress) => void;

// the waits before asking again; the last one repeats
const waits = [250, 500, 1000, 2000, 3000];

// maxRequests is how many of these requests run at the same time.
const maxRequests = 3;
let running = 0;
const queue: (() => void)[] = [];

async function withSlot<T>(run: () => Promise<T>): Promise<T> {
  if (running < maxRequests) running++;
  else await new Promise<void>((resolve) => queue.push(resolve)); // takes over a slot
  try {
    return await run();
  } finally {
    const next = queue.shift();
    if (next) next();
    else running--;
  }
}

function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const stop = () => {
      clearTimeout(timer);
      reject(signal.reason);
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", stop);
      resolve();
    }, ms);
    signal.addEventListener("abort", stop, { once: true });
  });
}

// fetched are the addresses of the images the browser got, which an <img>
// can show at once, such as a page fetched ahead.
const fetched = new Set<string>();

// fetchImage has the image at url fetched. Once it resolves, the browser has
// it in its cache, for an <img> of the same address.
export async function fetchImage(url: string, signal: AbortSignal, onProgress?: OnProgress): Promise<void> {
  for (let i = 0; ; i++) {
    const progress = await withSlot(async () => {
      signal.throwIfAborted();
      const res = await fetch(url, { headers: { Prefer: "respond-async" }, signal });
      if (res.status === 202) return (await res.json()) as ImageProgress;
      if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
      await res.blob();
      return null;
    });
    if (!progress) {
      fetched.add(url);
      return;
    }
    onProgress?.(progress);
    await sleep(waits[Math.min(i, waits.length - 1)]!, signal);
  }
}

// showImage shows the image at url in img once it is here, and returns what
// stops it. A failure is an error event of img. With lazy it is fetched only
// while img is near the viewport.
export function showImage(img: HTMLImageElement, url: string, opts: { lazy?: boolean; onProgress?: OnProgress } = {}): () => void {
  if (fetched.has(url)) {
    img.src = url;
    return () => {};
  }
  let ctl: AbortController | null = null;
  let observer: IntersectionObserver | null = null;
  const start = () => {
    if (ctl) return;
    const c = (ctl = new AbortController());
    fetchImage(url, c.signal, opts.onProgress).then(
      () => {
        if (c.signal.aborted) return;
        observer?.disconnect();
        img.src = url;
      },
      () => {
        if (c.signal.aborted) return;
        observer?.disconnect();
        img.dispatchEvent(new Event("error"));
      },
    );
  };
  const stop = () => {
    ctl?.abort();
    ctl = null;
  };
  if (opts.lazy) {
    observer = new IntersectionObserver((entries) => (entries.at(-1)!.isIntersecting ? start() : stop()), { rootMargin: "300px" });
    observer.observe(img);
  } else start();
  return () => {
    observer?.disconnect();
    stop();
  };
}

// remoteImage, on an <img> without src, shows the image at url with
// showImage. The address of an element must not change: use keyed.
class RemoteImage extends AsyncDirective {
  private stop: (() => void) | null = null;
  private begin: (() => void) | null = null;

  constructor(part: PartInfo) {
    super(part);
    if (part.type !== PartType.ELEMENT) throw new Error("remoteImage is for elements");
  }

  render(_url: string, _onProgress?: OnProgress, _lazy = false) {
    return noChange;
  }

  override update(part: ElementPart, [url, onProgress, lazy]: Parameters<this["render"]>) {
    if (!this.begin) {
      const img = part.element as HTMLImageElement;
      this.begin = () => (this.stop = showImage(img, url, { lazy: lazy ?? false, ...(onProgress ? { onProgress } : {}) }));
      if (this.isConnected) this.begin();
    }
    return noChange;
  }

  protected override disconnected() {
    this.stop?.();
    this.stop = null;
  }

  protected override reconnected() {
    if (!this.stop) this.begin?.();
  }
}

export const remoteImage = directive(RemoteImage);

// progressText is how far p is, or "" while nothing has come in.
export function progressText(p: ImageProgress | undefined): string {
  if (!p?.received) return "";
  if (p.total) return `${Math.min(100, Math.floor((p.received / p.total) * 100))}%`;
  return p.received < 1 << 20 ? `${Math.ceil(p.received / 1024)} KB` : `${(p.received / (1 << 20)).toFixed(1)} MB`;
}
