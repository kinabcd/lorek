import type { DownloadJob } from "./api.ts";

// One shared EventSource for bookshelf changes (spec §4.5).

export interface SeriesEvent {
  id: string;
  op: "create" | "update" | "delete";
}

type Listener = (ev: SeriesEvent) => void;

const listeners = new Set<Listener>();
const downloadListeners = new Set<(job: DownloadJob) => void>();
let source: EventSource | null = null;

function connect() {
  if (source) return;
  source = new EventSource("/api/events");
  source.addEventListener("series", (e) => {
    const ev = JSON.parse((e as MessageEvent).data) as SeriesEvent;
    for (const l of listeners) l(ev);
  });
  source.addEventListener("download", (e) => {
    const job = JSON.parse((e as MessageEvent).data) as DownloadJob;
    for (const l of downloadListeners) l(job);
  });
}

// onDownloadEvent subscribes to download progress (spec §8.4).
export function onDownloadEvent(l: (job: DownloadJob) => void): () => void {
  connect();
  downloadListeners.add(l);
  return () => downloadListeners.delete(l);
}

// onSeriesEvent subscribes to change events and returns the unsubscribe
// function.
export function onSeriesEvent(l: Listener): () => void {
  connect();
  listeners.add(l);
  return () => listeners.delete(l);
}
