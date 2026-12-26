// Types and calls for the HTTP API. Path segments are file names that may
// contain %XX escapes, so every segment is encoded.

export type Kind = "novel" | "comic" | "";
// SeriesKind is mixed for a series of both novel and comic books.
export type SeriesKind = Kind | "mixed";
export type Status = "ongoing" | "completed";
export type ViewMode = "single" | "webtoon";
export type Direction = "ltr" | "rtl";

export interface ProgressSummary {
  book: string;
  unit: string;
  bookTitle: string;
  unitTitle: string;
  page: number;
  finished: number;
  updatedAt: string;
}

export interface Summary {
  id: string;
  type: SeriesKind;
  name: string;
  authors: string[];
  tags: string[];
  status: Status;
  hasCover: boolean;
  coverVersion: string;
  books: number;
  units: number;
  progress: ProgressSummary | null;
  // books downloading from online sources
  origins?: { book: string; source: string; id: string }[];
  follows?: SeriesFollow[];
  updatedAt: string;
}

// linkedTo reports whether s is linked to online source rid: it follows a
// series there, or one of its books is linked to one.
export const linkedTo = (s: Summary, rid: string): boolean => linkedSources(s).includes(rid);

// linkedRemoved reports whether s is linked to an online source that is not
// one of known, the IDs of those there are.
export const linkedRemoved = (s: Summary, known: string[]): boolean => linkedSources(s).some((id) => !known.includes(id));

const linkedSources = (s: Summary): string[] => [...(s.origins ?? []), ...(s.follows ?? [])].map((o) => o.source);

// removedSources stands for all sources that are no longer there, in the
// address of the shelf; no source can have it as its ID.
export const removedSources = "!removed";

// shelfOf links to the shelf with the series linked to source rid, or to
// removedSources.
export const shelfOf = (rid: string): string => `#/?${new URLSearchParams({ source: rid })}`;

export interface Unit {
  id: string;
  title: string;
  // online: a chapter of the linked source not downloaded, read from there
  mode: "md" | "cbz" | "dir" | "online";
  finished: boolean;
}

export interface Book {
  id: string;
  title: string;
  type: Kind;
  units: Unit[];
  // the online source the book downloads from
  origin?: BookOrigin;
}

export interface BookOrigin {
  source: string;
  id: string;
  // book is the volume of the remote series whose chapters go here.
  book?: string;
  // remote chapter ID to the unit downloaded from it, "<book>/<unit>" when
  // it was moved to another book, "<book>/~<chapter>" when it was moved
  // there without being downloaded
  units?: Record<string, string>;
  // remote chapters hidden from the book
  hidden?: string[];
  // the chapters of the remote book, in the order of the source
  chapters?: { id: string; title: string; uploaded?: string }[];
}

export interface Progress {
  book: string;
  unit: string;
  page: number;
  position: number;
  updatedAt?: string;
  finished: Record<string, string[]>;
}

export interface Series {
  id: string;
  type: SeriesKind;
  name: string;
  authors: string[];
  tags: string[];
  status: Status;
  summary: string;
  viewMode: ViewMode | "";
  direction: Direction | "";
  metaSource: "series.json" | "comicinfo" | "default";
  hasCover: boolean;
  coverVersion: string;
  books: Book[];
  // follows link the series to online series for the volumes they add.
  follows: SeriesFollow[];
  progress: Progress | null;
  updatedAt: string;
}

export interface SeriesFollow {
  source: string;
  id: string;
}

// What is done by itself about what an online source adds: nothing; keep the
// chapter list up to date; or also download the new chapters.
export type UpdateMode = "off" | "catalog" | "download";

export interface EditableMeta {
  name: string;
  authors: string[];
  tags: string[];
  status: Status;
  summary: string;
  viewMode?: ViewMode | "";
  direction?: Direction | "";
}

export interface UnitRef {
  book: string;
  unit: string;
  title: string;
  bookTitle: string;
  // the type of the book; "" for online series
  type?: Kind;
}

export interface Article {
  title: string;
  markdown: string;
  prev: UnitRef | null;
  next: UnitRef | null;
  etag: string;
  // where the relative image paths of an online unit resolve
  base?: string;
}

export interface Page {
  name: string;
  w: number;
  h: number;
}

export interface Chapter {
  title: string;
  mode: "cbz" | "dir" | "remote" | "online";
  pages: Page[];
  prev: UnitRef | null;
  next: UnitRef | null;
  etag: string;
}

export interface Config {
  version: number;
  listen: string;
  maxUploadMB: number;
  // colours of the whole site; auto follows the system
  theme: "auto" | "light" | "dark" | "sepia";
  novel: { fontSize: number; lineHeight: number; maxWidth: number };
  comic: {
    defaultViewMode: ViewMode;
    defaultDirection: Direction;
    singlePreload: number;
    webtoonKeepBefore: number;
    webtoonKeepAfter: number;
    webtoonMaxWidth: number;
  };
  sources: SourceConfig[];
  // hours between checks for new chapters of downloaded online series; 0 = off
  autoUpdateHours: number;
  // FlareSolverr endpoint offered to every source plugin; absent when unset
  flaresolverr?: string;
  // MB that pages and illustrations read online may take, kept for downloading them later; 0 = none
  onlineCacheMB: number;
  // the bookshelf's default tag filters
  shelf: { includeTags: string[]; excludeTags: string[] };
  dataDir?: string;
}

// An online source: one set of settings of a source type (a plugin set up
// in config.json).
export interface SourceConfig {
  id: string;
  type: string;
  name: string;
  // stored values of password fields come back as KEEP_PASSWORD
  settings?: Record<string, string>;
  // the type and the settings that are not secret, written by the server
  // when the settings are saved
  summary?: string;
  // added to every series put on the bookshelf from this source
  tags?: string[];
  // the update mode of series put on the bookshelf from this source unless
  // asked otherwise: off, or catalog; those already there keep theirs
  noAutoUpdate?: boolean;
  noAutoDownload?: boolean;
}

// A setting of a source. Values are strings: a bool is "true" or "false", a
// multiselect a JSON array of the values picked.
export interface SourceField {
  key: string;
  label: string;
  type: "text" | "url" | "password" | "select" | "multiselect" | "bool";
  required?: boolean;
  default?: string;
  placeholder?: string;
  help?: string;
  // the choices of a select or multiselect
  options?: SourceOption[];
  // the plugin suggests values as one types (suggestSetting)
  suggest?: boolean;
}

export interface SourceOption {
  value: string;
  label: string;
  detail?: string;
}

export interface SourceType {
  id: string;
  name: string;
  settings: SourceField[];
  // the optional methods of the plugin: "suggest", "fields"
  features?: string[];
  // why the plugin could not be asked for its settings
  error?: string;
}

export const KEEP_PASSWORD = "\u2022\u2022\u2022\u2022\u2022\u2022";

export interface CountItem {
  name: string;
  count: number;
}

export interface PlanItem {
  keep?: string;
  upload?: string;
}

export class ApiError extends Error {
  constructor(readonly status: number, message: string) {
    super(message);
  }
}

export function path(...parts: string[]): string {
  return parts.map(encodeURIComponent).join("/");
}

async function request<T>(method: string, url: string, init: RequestInit = {}): Promise<{ data: T; res: Response }> {
  const res = await fetch(url, { ...init, method });
  if (!res.ok) {
    let msg = res.statusText;
    try {
      msg = (await res.json()).error ?? msg;
    } catch {
      // not JSON
    }
    throw new ApiError(res.status, errorText(res.status, msg));
  }
  const text = await res.text();
  return { data: (text ? JSON.parse(text) : undefined) as T, res };
}

function errorText(status: number, msg: string): string {
  switch (status) {
    case 409:
      if (!msg.startsWith("already exists: ")) return msg;
      return msg.includes("請先") ? msg.replace(/^already exists: /, "") : "名稱已存在：" + msg.replace(/^already exists: /, "");
    case 412:
      return "檔案已在其他地方被修改";
    case 413:
      return "上傳的檔案太大";
    default:
      return msg;
  }
}

function json<T>(method: string, url: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  return request<T>(method, url, {
    ...(signal ? { signal } : {}),
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  }).then((r) => r.data);
}

function form<T>(method: string, url: string, fd: FormData, headers: Record<string, string> = {}): Promise<{ data: T; res: Response }> {
  return request<T>(method, url, { body: fd, headers });
}

// ---- bookshelf ----

export const listSeries = () => json<Summary[]>("GET", "/api/series");
export const listTags = () => json<CountItem[]>("GET", "/api/tags");
export const listAuthors = () => json<CountItem[]>("GET", "/api/authors");
export const rescan = () => json<Summary[]>("POST", "/api/rescan");
export const getConfig = () => json<Config>("GET", "/api/config");
// putConfig leaves the online sources alone when c has none.
export const putConfig = (c: Omit<Config, "sources"> & { sources?: SourceConfig[] }) => json<Config>("PUT", "/api/config", c);
export const getSources = () => json<SourceConfig[]>("GET", "/api/sources");
export const putSources = (list: SourceConfig[]) => json<SourceConfig[]>("PUT", "/api/sources", list);
export const testSource = (src: SourceConfig) => json<{ catalogs: number; categories: number }>("POST", "/api/sources/test", src);
// testFlareSolverr has the FlareSolverr at url open a page; url need not be
// saved.
export const testFlareSolverr = (url: string) => json<{ userAgent: string; ms: number }>("POST", "/api/flaresolverr/test", { url });
export const getSourceTypes = () => json<SourceType[]>("GET", "/api/source-types");

// The settings form of a source as filled in so far; source is the ID of the
// stored source it edits, whose hidden passwords the server puts back.
export interface SettingsDraft {
  source?: string;
  settings: Record<string, string>;
}

// suggestSetting asks the plugin of type for the values of field key that
// match query.
export const suggestSetting = (type: string, key: string, query: string, draft: SettingsDraft) =>
  json<{ options: SourceOption[] }>("POST", `/api/source-types/${path(type)}/suggest`, { ...draft, key, query }).then((r) => r.options);

// settingFields asks the plugin of type for the fields that the settings
// filled in so far add.
export const settingFields = (type: string, draft: SettingsDraft) =>
  json<{ fields: SourceField[] }>("POST", `/api/source-types/${path(type)}/fields`, draft).then((r) => r.fields);

export function coverURL(id: string, version: string): string {
  return `/api/series/${path(id)}/cover?v=${encodeURIComponent(version)}`;
}

// ---- series ----

export const getSeries = (sid: string, signal?: AbortSignal) => json<Series>("GET", `/api/series/${path(sid)}`, undefined, signal);
export const createSeries = (folder: string, type: Kind, meta: EditableMeta) =>
  json<Series>("POST", "/api/series", { folder, type, ...meta });
export const renameSeries = (sid: string, folder: string) => json<Series>("PATCH", `/api/series/${path(sid)}`, { folder });
export const deleteSeries = (sid: string) => json<void>("DELETE", `/api/series/${path(sid)}`);
export const saveMeta = (sid: string, meta: EditableMeta) => json<Series>("PUT", `/api/series/${path(sid)}/meta`, meta);
export const saveOrder = (sid: string, order: { books: string[]; units: Record<string, string[]> }) =>
  json<Series>("PUT", `/api/series/${path(sid)}/order`, order);
export const deleteCover = (sid: string) => json<Series>("DELETE", `/api/series/${path(sid)}/cover`);
export async function putCover(sid: string, file: File): Promise<Series> {
  const { data } = await request<Series>("PUT", `/api/series/${path(sid)}/cover`, {
    body: file,
    headers: { "Content-Type": file.type },
  });
  return data;
}

export interface ProgressUpdate {
  book: string;
  unit: string;
  page: number;
  position: number;
  finished?: boolean;
}

export const putProgress = (sid: string, p: ProgressUpdate) => json<Progress>("PUT", `/api/series/${path(sid)}/progress`, p);

// sendProgress reports progress while the page is being hidden or closed,
// when a normal fetch may be cancelled.
export function sendProgress(sid: string, p: ProgressUpdate): void {
  fetch(`/api/series/${path(sid)}/progress`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(p),
    keepalive: true,
  }).catch(() => {});
}

export const setFinished = (sid: string, book: string, unit: string, finished: boolean) =>
  json<Series>("PUT", `/api/series/${path(sid)}/finished`, { book, unit, finished });
// setUnitsFinished marks units of a book as read, or as not read.
export const setUnitsFinished = (sid: string, book: string, units: string[], finished: boolean) =>
  json<Series>("PUT", `/api/series/${path(sid)}/finished`, { book, units, finished });
// setBookFinished marks every unit of a book as read, or as not read.
export const setBookFinished = (sid: string, book: string, finished: boolean) =>
  json<Series>("PUT", `/api/series/${path(sid)}/finished`, { book, finished });

// ---- books ----

// RemoteRef names an online series, or one book of it.
export interface RemoteRef {
  source: string;
  id: string;
  book?: string;
  // what is done about what it adds, by default as the source says
  update?: UpdateMode;
}

// createBook adds a book; with link, one following that book of an online
// series, of its type.
export const createBook = (sid: string, name: string, type: Kind = "", link?: RemoteRef) =>
  json<Series>("POST", `/api/series/${path(sid)}/books`, { name, type, link });
export const renameBook = (sid: string, bid: string, name: string) =>
  json<Series>("PATCH", `/api/series/${path(sid, "books", bid)}`, { name });
export const deleteBook = (sid: string, bid: string) => json<Series>("DELETE", `/api/series/${path(sid, "books", bid)}`);

// ---- units ----

export interface UnitResult {
  series: Series;
  unit: string;
}

const unitBase = (kind: "novel" | "comic", sid: string, bid: string, uid: string) => `/api/${kind}/${path(sid, bid, uid)}`;

export const moveUnit = (kind: "novel" | "comic", sid: string, bid: string, uid: string, title: string, book: string) =>
  json<UnitResult>("PATCH", unitBase(kind, sid, bid, uid), { title, book });
// deleteUnit deletes a unit; hide also hides the remote chapters it was
// downloaded from.
export const deleteUnit = (kind: "novel" | "comic", sid: string, bid: string, uid: string, hide = false) =>
  json<Series>("DELETE", unitBase(kind, sid, bid, uid) + (hide ? "?hide=1" : ""));

// ---- novels ----

export async function getArticle(sid: string, bid: string, uid: string, signal?: AbortSignal): Promise<Article> {
  const { data, res } = await request<Omit<Article, "etag">>("GET", unitBase("novel", sid, bid, uid), signal ? { signal } : {});
  return { ...data, etag: res.headers.get("ETag") ?? "" };
}

export async function saveArticle(sid: string, bid: string, uid: string, markdown: string, etag: string): Promise<string> {
  const { res } = await request<unknown>("PUT", unitBase("novel", sid, bid, uid), {
    body: markdown,
    headers: { "Content-Type": "text/markdown; charset=utf-8", "If-Match": etag },
  });
  return res.headers.get("ETag") ?? "";
}

export const createArticle = (sid: string, bid: string, title: string, markdown = "") =>
  json<UnitResult>("POST", `/api/novel/${path(sid, bid)}`, { title, markdown });

export async function importArticles(sid: string, bid: string, files: File[]): Promise<Series> {
  const fd = new FormData();
  for (const f of files) fd.append("files", f);
  return (await form<Series>("POST", `/api/novel/${path(sid, bid)}`, fd)).data;
}

export async function uploadAsset(sid: string, bid: string, file: File): Promise<string> {
  const fd = new FormData();
  fd.append("file", file);
  return (await form<{ path: string }>("POST", `/api/novel/${path(sid, bid)}/asset`, fd)).data.path;
}

export function assetBase(sid: string, bid: string): string {
  return `/api/novel/${path(sid, bid)}/asset/`;
}

// ---- comics ----

export async function getChapter(sid: string, bid: string, uid: string, signal?: AbortSignal): Promise<Chapter> {
  const { data, res } = await request<Omit<Chapter, "etag">>("GET", unitBase("comic", sid, bid, uid), signal ? { signal } : {});
  return { ...data, etag: res.headers.get("ETag") ?? "" };
}

export function pageURL(sid: string, bid: string, uid: string, index: number, etag = ""): string {
  const v = etag ? `?v=${encodeURIComponent(etag.replaceAll('"', ""))}` : "";
  return `${unitBase("comic", sid, bid, uid)}/${index}${v}`;
}

export async function uploadCBZ(sid: string, bid: string, files: File[]): Promise<Series> {
  const fd = new FormData();
  for (const f of files) fd.append("files", f);
  return (await form<Series>("POST", `/api/comic/${path(sid, bid)}`, fd)).data;
}

export async function uploadImageChapter(sid: string, bid: string, title: string, files: File[]): Promise<UnitResult> {
  const fd = new FormData();
  fd.append("title", title);
  for (const f of files) fd.append("files", f);
  return (await form<UnitResult>("POST", `/api/comic/${path(sid, bid)}`, fd)).data;
}

export async function editPages(
  sid: string,
  bid: string,
  uid: string,
  etag: string,
  plan: PlanItem[],
  uploads: Map<string, File>,
): Promise<Chapter> {
  const fd = new FormData();
  fd.append("plan", JSON.stringify(plan));
  for (const [field, file] of uploads) fd.append(field, file);
  const { data, res } = await form<Omit<Chapter, "etag">>("PUT", `${unitBase("comic", sid, bid, uid)}/pages`, fd, { "If-Match": etag });
  return { ...data, etag: res.headers.get("ETag") ?? "" };
}

// ---- online sources ----

export interface RemoteInfo {
  id: string;
  name: string;
  type: string;
  // the default update mode of series put on the bookshelf from it
  update: UpdateMode;
}

export interface Catalog {
  id: string;
  name: string;
  lang: string;
  nsfw: boolean;
  latest: boolean;
}

export interface Category {
  id: string;
  name: string;
}

export interface RemoteItem {
  id: string;
  type: Kind;
  name: string;
  authors: string[];
  tags: string[];
  status: Status;
  inLibrary: boolean;
  categories: string[];
  local: string;
}

export interface RemoteChapter {
  id: string;
  // the book (volume) it belongs to; unit IDs are unique within a series
  book: string;
  title: string;
  number?: number;
  group?: string;
  uploaded?: string;
  finished: boolean;
  downloaded: string;
}

export interface RemoteSeries {
  source: RemoteInfo;
  id: string;
  type: Kind;
  name: string;
  authors: string[];
  tags: string[];
  status: Status;
  summary: string;
  url: string;
  // local is the book of the bookshelf series linked to the book, if any
  books: { id: string; title: string; local?: string }[];
  chapters: RemoteChapter[];
  progress: Progress | null;
  viewMode: ViewMode | "";
  direction: Direction | "";
  // the bookshelf series, and its book, that this series downloads into
  local: string;
  localBook: string;
}

// unitRefs lists the units of a series in reading order.
export function unitRefs(s: Series | RemoteSeries): UnitRef[] {
  if ("source" in s) {
    const titles = new Map(s.books.map((b) => [b.id, b.title]));
    return s.chapters.map((c) => ({ book: c.book, unit: c.id, title: c.title, bookTitle: titles.get(c.book) ?? "", type: "" }));
  }
  return s.books.flatMap((b) => b.units.map((u) => ({ book: b.id, unit: u.id, title: u.title, bookTitle: b.title, type: b.type })));
}

// around finds a unit in refs, and the ones before and after it. Unit IDs of
// an online series are unique in it, so book may be left out.
export function around(refs: UnitRef[], unit: string, book?: string): { self?: UnitRef; prev: UnitRef | null; next: UnitRef | null } {
  const i = refs.findIndex((r) => r.unit === unit && (book === undefined || r.book === book));
  if (i < 0) return { prev: null, next: null };
  return { self: refs[i]!, prev: refs[i - 1] ?? null, next: refs[i + 1] ?? null };
}

// An entry of the reading history: a bookshelf series (series), or an
// online one (source and remote).
export interface HistoryItem {
  series?: string;
  source?: string;
  remote?: string;
  sourceName?: string;
  type: Kind;
  name: string;
  book: string;
  bookTitle?: string;
  unit: string;
  unitTitle: string;
  page: number;
  position: number;
  updatedAt: string;
  hasCover?: boolean;
  coverVersion?: string;
}

export interface DownloadJob {
  id: string;
  source: string;
  series: string;
  local: string;
  name: string;
  state: "queued" | "running" | "waiting" | "done" | "failed" | "cancelled";
  total: number;
  done: number;
  failed: number;
  current: string;
  error?: string;
  auto?: boolean;
  created: string;
  // a waiting job retries its failed chapters at retryAt
  attempts?: number;
  retryAt?: string;
}

// The automatic update of a series downloaded from an online source.
export interface UpdateInfo {
  book: string;
  source: string;
  id: string;
  sourceName: string;
  // name of the online series, as last seen
  name?: string;
  // title there of the linked book, when the online series has several
  bookName?: string;
  update: UpdateMode;
  hours: number;
  checked?: string;
  tried?: string;
  error?: string;
  next?: string;
}

export type BrowseMode = "library" | "popular" | "latest" | "search";

const rbase = (rid: string, sid: string) => `/api/remote/${path(rid)}/series/${path(sid)}`;

export const listRemotes = () => json<RemoteInfo[]>("GET", "/api/remotes");
export const remoteCatalogs = (rid: string) => json<{ catalogs: Catalog[]; categories: Category[] }>("GET", `/api/remote/${path(rid)}/catalogs`);
// remoteLinks maps the series of a source that are on the bookshelf to
// their bookshelf series.
export const remoteLinks = (rid: string) => json<Record<string, string>>("GET", `/api/remote/${path(rid)}/links`);

export function remoteBrowse(
  rid: string,
  req: { mode: BrowseMode; catalog?: string; category?: string; q?: string; page?: number },
): Promise<{ items: RemoteItem[]; hasMore: boolean }> {
  const q = new URLSearchParams({ mode: req.mode, page: String(req.page ?? 1) });
  if (req.catalog) q.set("catalog", req.catalog);
  if (req.category) q.set("category", req.category);
  if (req.q) q.set("q", req.q);
  return json("GET", `/api/remote/${path(rid)}/browse?${q}`);
}

export const remoteSeries = (rid: string, sid: string, refresh = false, signal?: AbortSignal) =>
  json<RemoteSeries>("GET", rbase(rid, sid) + (refresh ? "?refresh=1" : ""), undefined, signal);

export const remoteCoverURL = (rid: string, sid: string) => `${rbase(rid, sid)}/cover`;

export const remoteChapter = (rid: string, sid: string, uid: string, signal?: AbortSignal) =>
  json<Omit<Chapter, "etag">>("GET", `${rbase(rid, sid)}/chapter/${path(uid)}`, undefined, signal).then((c) => ({ ...c, etag: "" }));

export const remotePageURL = (rid: string, sid: string, uid: string, index: number) => `${rbase(rid, sid)}/chapter/${path(uid)}/${index}`;

// remoteArticle is a unit of an online novel, with the book it is in.
export const remoteArticle = (rid: string, sid: string, uid: string, signal?: AbortSignal) =>
  json<Omit<Article, "etag"> & { book: string }>("GET", `${rbase(rid, sid)}/article/${path(uid)}`, undefined, signal).then((a) => ({ ...a, etag: "" }));

// remoteAssetBase is where relative image paths of an online novel unit
// resolve.
export const remoteAssetBase = (rid: string, sid: string, bid: string, uid: string) => `${rbase(rid, sid)}/asset/${path(bid, uid)}/`;

export const putRemoteProgress = (rid: string, sid: string, p: ProgressUpdate) => json<Progress>("PUT", `${rbase(rid, sid)}/progress`, p);

export function sendRemoteProgress(rid: string, sid: string, p: ProgressUpdate): void {
  fetch(`${rbase(rid, sid)}/progress`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(p),
    keepalive: true,
  }).catch(() => {});
}

export const setRemoteFinished = (rid: string, sid: string, unit: string, finished: boolean) =>
  json<Progress | null>("PUT", `${rbase(rid, sid)}/finished`, { unit, finished });

export const setRemoteView = (rid: string, sid: string, viewMode: string, direction: string) =>
  json<void>("PUT", `${rbase(rid, sid)}/view`, { viewMode, direction });

// startDownload queues chapters of a remote series into the bookshelf books
// linked to it: one job for each book (a novel volume gets its own).
// folder names the bookshelf series when this first download creates it,
// and update is its update mode (by default as the source says).
export const startDownload = (rid: string, sid: string, chapters: string[], folder = "", update?: UpdateMode) =>
  json<DownloadJob & { jobs: DownloadJob[] }>("POST", `${rbase(rid, sid)}/download`, { chapters, ...(folder ? { folder } : {}), update });

// downloadAll puts a remote series on the bookshelf, when it is not there
// yet, and queues every chapter not downloaded.
export const downloadAll = (rid: string, sid: string, update?: UpdateMode) =>
  json<DownloadJob & { jobs: DownloadJob[] }>("POST", `${rbase(rid, sid)}/download`, { chapters: [], all: true, update });

// addRemote puts a remote series on the bookshelf as a new series named
// folder, linked to it, without downloading anything. A novel gets a book
// for each volume.
// With books, a series of several books gets all of them as books at once.
export const addRemote = (rid: string, sid: string, folder: string, update?: UpdateMode, books = false) =>
  json<Series>("POST", `${rbase(rid, sid)}/add`, { folder, update, ...(books ? { books } : {}) });

// remoteLink is the text that identifies a remote series for linking a
// bookshelf book to it: the address of its page here.
export const remoteLink = (rid: string, sid: string) => `${location.origin}${location.pathname}#/remote/${path(rid)}/series/${path(sid)}`;

// remoteBookLink is the text that identifies one book of a remote series:
// the address of the series page, with the book.
export const remoteBookLink = (rid: string, sid: string, book: string) => `${remoteLink(rid, sid)}?book=${encodeURIComponent(book)}`;

// parseRemoteLink reads the text made by remoteLink or remoteBookLink, or
// null; book is "" for the former.
export function parseRemoteLink(text: string): { rid: string; sid: string; book: string } | null {
  const m = /#\/remote\/([^/?#\s]+)\/series\/([^/?#\s]+)(?:\?book=([^&#\s]+))?/.exec(text.trim());
  if (!m) return null;
  try {
    return { rid: decodeURIComponent(m[1]!), sid: decodeURIComponent(m[2]!), book: m[3] ? decodeURIComponent(m[3]) : "" };
  } catch {
    return null;
  }
}

const bpath = (sid: string, bid: string) => `/api/series/${path(sid)}/books/${path(bid)}`;
export const getUpdates = (sid: string) => json<UpdateInfo[]>("GET", `/api/series/${path(sid)}/updates`);
export const setUpdateMode = (sid: string, bid: string, update: UpdateMode) => json<UpdateInfo>("PUT", `${bpath(sid, bid)}/update`, { update });
export const checkUpdate = (sid: string, bid: string) =>
  json<{ new: number; job?: DownloadJob; jobs?: DownloadJob[]; info: UpdateInfo }>("POST", `${bpath(sid, bid)}/update`);
export const unlinkBook = (sid: string, bid: string) => json<Series>("DELETE", `${bpath(sid, bid)}/origin`);
// setHidden hides remote chapters from a linked book, or shows them again.
export const setHidden = (sid: string, bid: string, chapters: string[], hidden: boolean) =>
  json<Series>("PUT", `${bpath(sid, bid)}/hidden`, { chapters, hidden });

// mapChapter makes unit uid of a book stand for remote chapter, as
// if downloaded from there; chapter "" makes it stand for none. The book need
// not be linked: units standing for chapters can be moved there.
export const mapChapter = (sid: string, bid: string, unit: string, chapter: string) =>
  json<Series>("PUT", `${bpath(sid, bid)}/mapping`, { unit, chapter });

export const checkAllUpdates = () => json<void>("POST", "/api/updates");

// The series-wide link: new volumes of the online series become books.
// addFollow makes a series follow an online series too, for its new volumes,
// and adds those of books, by their remote IDs, right away.
export const addFollow = (sid: string, ref: { source: string; id: string; update?: UpdateMode; books?: string[] }) => json<Series>("POST", `/api/series/${path(sid)}/follows`, ref);
const fpath = (sid: string, f: SeriesFollow) => `/api/series/${path(sid, "follows", f.source, f.id)}`;
export const setFollowUpdate = (sid: string, f: SeriesFollow, update: UpdateMode) => json<UpdateInfo>("PUT", fpath(sid, f), { update });
export const checkFollow = (sid: string, f: SeriesFollow) =>
  json<{ new: number; job?: DownloadJob; jobs?: DownloadJob[]; info: UpdateInfo }>("POST", fpath(sid, f));
export const unfollow = (sid: string, f: SeriesFollow) => json<Series>("DELETE", fpath(sid, f));

// MergeBook is where a book goes when series are merged.
export interface MergeBook {
  series: string;
  from: string;
  to: string;
  title: string;
  type: Kind;
}

export interface MergePlan {
  books: MergeBook[];
  follows: SeriesFollow[];
  // merged series whose folders stayed, as they held other files
  left?: string[];
}

// planMerge tells what merging the series from into sid would do.
export const planMerge = (sid: string, from: string[]) => json<MergePlan>("POST", `/api/series/${path(sid)}/merge`, { from, dry: true });
export const mergeSeries = (sid: string, from: string[]) =>
  json<{ series: Series; plan: MergePlan }>("POST", `/api/series/${path(sid)}/merge`, { from });

export interface RelinkResult {
  matched: number;
  local: number;
  chapters: number;
  unmatched: string[];
  missing: number;
  series?: Series;
  info?: UpdateInfo;
}

// relinkBook links a book of a bookshelf comic to a remote series, or to one
// book of a remote comic of several; with dry set it only reports how the
// chapters would match.
export const relinkBook = (sid: string, bid: string, source: string, id: string, book: string, update?: UpdateMode, dry = false) =>
  json<RelinkResult>("POST", `${bpath(sid, bid)}/origin${dry ? "?dry=1" : ""}`, { source, id, ...(book ? { book } : {}), update });

export const listDownloads = () => json<DownloadJob[]>("GET", "/api/downloads");
export const retryDownload = (id: string) => json<void>("POST", `/api/downloads/${path(id)}/retry`);
export const cancelDownload = (id: string) => json<void>("DELETE", `/api/downloads/${path(id)}`);

// The reading history, newest first; clearing it changes no progress.
export const getHistory = () => json<HistoryItem[]>("GET", "/api/history");
export const clearHistory = () => json<void>("DELETE", "/api/history");
