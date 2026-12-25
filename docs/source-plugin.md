# 來源外掛協定（v1）

Lorek 的線上來源由「來源外掛」提供。外掛是一個獨立的程式，Lorek 啟動它，透過它的標準輸入／輸出用 JSON-RPC 2.0 溝通。外掛可以用任何語言撰寫，例如 Go（可用 `pkg/plugin`）或 Java（`java -jar xxx.jar`）。

內建的外掛是 `lorek-sources`（`cmd/lorek-sources`），一個外掛提供多種來源，由每組來源的設定 `source` 選擇，其他欄位再用 `fields`（見 4.8）依選擇列出：`suwayomi`（Suwayomi 伺服器）、`folder`（本機資料夾：每個子資料夾是一部漫畫，裡面的圖片資料夾或 .cbz／.zip 是一話）。它也是實作範例。其他外掛可以是另外建置的執行檔，在 config.json 一樣以 `sourceTypes` 設定。

## 1. 設定

### 1.1 來源類型（只能在 config.json 設定）

`sourceTypes` 定義要執行哪些外掛。它指定了會被執行的程式，所以網頁 API 不會回傳也不能修改它，只能直接編輯資料目錄的 `config.json`，改完要重新啟動 Lorek。

```jsonc
"sourceTypes": {
  "builtin": { "command": "/usr/lib/lorek/lorek-sources" },
  "foo": {
    "name": "Foo 漫畫",                        // 選填；預設用外掛自己回報的名稱
    "command": "java",
    "args": ["-jar", "/opt/lorek/foo.jar"],
    "env": { "JAVA_TOOL_OPTIONS": "-Xmx256m" }, // 選填；附加在 Lorek 的環境變數之後
    "dir": "/opt/lorek",                        // 選填；工作目錄，預設是 Lorek 的工作目錄
    "idleMinutes": 30                           // 選填；預設 10，0 表示不因閒置關閉
  }
}
```

- 類型代號：1–32 個小寫英數或 `-`。
- `command` 不含路徑時從 `PATH` 尋找；相對路徑以 `dir`（未設定時為 Lorek 的工作目錄）為準。

### 1.2 來源（網頁上設定）

同一個類型可以設定多組來源，每組有自己的設定值（帳號、密碼、位址等）。設定值的欄位由外掛在 `initialize` 回報，網頁依此產生表單。

```jsonc
"sources": [
  { "id": "home", "type": "builtin", "name": "家裡", "settings": { "source": "suwayomi", "url": "http://localhost:4567", "username": "me", "password": "…" } },
  { "id": "nas",  "type": "builtin", "name": "NAS",  "settings": { "source": "suwayomi", "url": "https://nas.lan:4567" } }
]
```

`password` 類型的欄位值不會回傳給瀏覽器。

儲存設定時，Lorek 會把來源類型的名稱和不是密碼的設定值寫進該來源的 `summary`，探索頁的來源列表直接顯示它，所以列出來源不會啟動外掛。外掛還沒啟動過時，`GET /api/sources` 會把所有設定值都遮起來，因為 Lorek 這時不知道哪些是密碼。

## 2. 生命週期

1. **啟動**：某個類型的來源第一次被使用時（瀏覽、閱讀、下載、設定頁讀取欄位），Lorek 啟動該類型的外掛程式，送出 `initialize`。一個類型只會有一個行程，所有同類型的來源都是這個行程裡的 instance。
2. **開啟 instance**：某個來源第一次收到請求時，Lorek 送 `open`，instance 名稱就是來源代號（`sources[].id`）。設定頁的「測試連線」會用 `$test-<n>` 這種名稱開一個暫時的 instance，測完就關閉。
3. **請求**：之後該來源的請求都帶著 `instance`。
4. **關閉 instance**：一個 instance 閒置超過 `idleMinutes`（從最後一個請求結束起算，期間沒有處理中的請求），Lorek 送 `close`。來源在網頁上被刪除時也會送 `close`。
5. **停止**：所有 instance 都關閉後，Lorek 送 `shutdown`、關閉外掛的標準輸入，等 5 秒，還沒結束就強制終止。只為了讀取欄位而啟動的行程，閒置 `idleMinutes` 後也會停止。

其他規則：

- 已關閉的 instance 再被使用時，Lorek 會再送一次 `open`；行程已停止的話會先重新啟動。
- 設定在網頁上被修改後，下一個請求前 Lorek 會用新設定再送一次 `open`（不先送 `close`）。**對已開啟的 instance 送 `open`，表示用新設定取代它。**
- 對同一個 instance，Lorek 會等 `open`／`close` 回應後才送下一個 `open`／`close`，也只在 `open` 成功之後、`close` 之前送其他請求。
- `close` 不保證一定會送：Lorek 結束或強制終止外掛時不會逐一關閉。外掛不能只依賴 `close` 收尾。
- 外掛自己結束或當掉時，處理中的請求會失敗；下一個請求會重新啟動外掛。啟動失敗或啟動後 10 秒內就結束的話，會先等一段時間（1 秒起，加倍，最多 1 分鐘）才再試。
- 在 Linux 上，Lorek 意外結束時外掛會收到 SIGKILL。

## 3. 傳輸格式

- 每則訊息是一個 JSON 物件，單獨佔一行（以 `\n` 結尾，訊息內不能有換行）。
- Lorek → 外掛：標準輸入。外掛 → Lorek：標準輸出。
- **標準輸出只能寫協定訊息。** 外掛的 log 請一律寫到標準錯誤，Lorek 會把它記進自己的 log，並用最後一行說明外掛結束的原因。標準輸出若出現不是 JSON-RPC 的行，Lorek 會記下並略過，不會中斷連線；但仍應避免，例如 Java 的 logging 設定要輸出到 stderr。
- 請求的 `id` 是整數。Lorek 可能同時送出多個請求，外掛可以並行處理、不照順序回應。
- 外掛不會主動送請求給 Lorek。

```json
{"jsonrpc":"2.0","id":3,"method":"pages","params":{"instance":"home","series":"7","book":"-","unit":"11"}}
{"jsonrpc":"2.0","id":3,"result":{"pages":[{"name":"001","w":0,"h":0},{"name":"002","w":0,"h":0}]}}
```

## 4. 方法

4.3 以後的來源方法，params 裡可能多一個 `"background": true`，表示這是下載或自動檢查這類背景工作，不是使用者正在看的內容。外掛可以讓背景請求慢一點（例如限速），讓線上閱讀不用排在下載後面。沒有這個欄位就是使用者正在看的請求。用 `pkg/plugin` 時，可以用 `source.IsBackground(ctx)` 判斷。

### 4.1 `initialize`

```jsonc
// params
{ "protocol": 1 }
// result
{
  "protocol": 1,
  "name": "Suwayomi",
  "settings": [
    { "key": "url", "label": "位址", "type": "url", "required": true, "default": "http://localhost:4567", "placeholder": "http://localhost:4567" },
    { "key": "username", "label": "帳號", "type": "text" },
    { "key": "password", "label": "密碼", "type": "password", "help": "選填" }
  ]
}
```

- `protocol` 必須回 `1`，不同的話 Lorek 會停止這個外掛。
- 欄位 `type`：
  - `text`、`url`（網頁會檢查以 http(s):// 開頭）、`password`（不會回傳給瀏覽器）。
  - `select`：從 `options` 選一個。`multiselect`：從 `options` 選多個，值是所選值的 JSON 陣列，例如 `"[\"a\",\"b\"]"`。`options` 的每一項是 `{ "value", "label", "detail"（選填） }`。
  - `bool`：勾選框，值是 `"true"` 或 `"false"`。
- `text` 欄位可以加 `"suggest": true`：使用者輸入時，網頁用 `suggest` 向外掛要建議的值（見 4.8）。
- 所有設定值都是字串；選填欄位沒填時不會出現在 `settings` 裡。
- `features`（選填）列出外掛支援的選用方法：`suggest`、`fields`（見 4.8）。
- `secrets`（選填）列出 `fields` 可能回傳的 `password` 欄位的 `key`，例如 `["login"]`。Lorek 會隱藏這些值（見 4.8）。
- Lorek 會快取這個結果，外掛重新啟動前不會再問。

### 4.2 `open` / `close`

```jsonc
// open params
{ "instance": "home", "settings": { "url": "http://localhost:4567", "username": "me", "password": "…" },
  "services": { "flaresolverr": "http://localhost:8191/v1" } }
// close params
{ "instance": "home" }
// result：都是 null
```

`open` 應該檢查設定；設定錯誤時回 `invalid`（-32002），網頁的「測試連線」會顯示這個訊息。

`services` 是 Lorek 設定頁提供給所有來源共用的服務，沒有設定時整個省略，外掛應當作選用：

- `flaresolverr`：FlareSolverr 的位址（config.json 的 `flaresolverr`）。網站有 Cloudflare 驗證時可以用它取得 cookie。Go 外掛可直接用 `pkg/flaresolverr`：`flaresolverr.Choose(plugin.ServicesOf(ctx).FlareSolverr, 來源自己的設定)` 選出位址，`flaresolverr.New(位址).Transport(…)` 包住 HTTP transport，回傳 Blob 時把 `Headers(url, "")` 加進 headers。慣例上來源可以有自己的 `flaresolverr` 設定欄位：留空用 Lorek 的、`off` 不用、或填別的位址。

設定頁修改 `services` 後，Lorek 會在每個 instance 的下一個請求前用新值再送一次 `open`，與修改來源設定相同。

### 4.3 瀏覽

`catalogs`：列出可以瀏覽的目錄（例如 Suwayomi 的各個擴充來源）與書庫分類。

```jsonc
// params
{ "instance": "home" }
// result
{
  "catalogs": [ { "id": "111", "name": "某站 (ZH)", "lang": "zh", "nsfw": false, "latest": true } ],
  "categories": [ { "id": "0", "name": "Default" } ]
}
```

`browse`：

```jsonc
// params
{ "instance": "home", "mode": "search", "catalog": "111", "query": "勇者", "page": 1 }
// mode：library（來源自己的書庫，用 category 篩選，"" 為全部）、popular、latest、search（用 catalog 與 query）
// result
{
  "items": [
    { "id": "7", "type": "comic", "name": "勇者", "authors": ["作者"], "tags": ["冒險"], "status": "ongoing",
      "inLibrary": true, "categories": ["0"] }
  ],
  "hasMore": true
}
```

`status` 是 `ongoing` 或 `completed`；`type` 是 `comic` 或 `novel`。

### 4.4 系列

`series`：

```jsonc
// params
{ "instance": "home", "series": "7" }
// result
{
  "id": "7", "type": "comic", "name": "勇者", "authors": ["作者"], "tags": ["冒險"], "status": "ongoing",
  "summary": "簡介", "url": "https://example.com/7",
  "books": [
    { "id": "-", "title": "-", "units": [
      { "id": "11", "title": "第1話", "number": 1, "group": "漢化組", "uploaded": "2026-03-07T16:00:00Z" }
    ] }
  ]
}
```

一個系列可以有多本（小說的分卷）；只有一本時（漫畫通常如此）`id` 用 `"-"`。章節依閱讀順序（舊到新）排列。**章節 `id` 在整個系列內必須唯一**（跨本也不可重複），Lorek 用它找出章節所在的本。`number`、`group`、`uploaded` 可省略。

系列與章節的 `id` 可以是任何非空字串，例如帶有網址的編碼。只由英數、`_`、`-` 組成且不超過 64 字的 ID 直接當作 Lorek 的檔名（閱讀進度、頁面暫存）；其他的改用它的雜湊當檔名，所以外掛不需要把 ID 改短或另外記對照表。

下載到書架時，小說和漫畫的流程相同：

- 加入書架時是空系列，系列本身記錄追蹤的線上作品。某一本（卷）的章節第一次下載完成時，才在書架上建立那一本並連結到它；也可以在加入時一次建立所有的本。只有一本（`"-"`）的作品，在系列還沒有任何本時建立成書架上的本 `"-"`。
- 漫畫每章存成一個 cbz。
- 小說每章存成一個 Markdown 檔，內文以相對路徑引用的圖片會透過 `asset` 一起下載到該本的 `images/`。

自動檢查有兩種模式，可以對系列追蹤的作品和每一本分別設定，也可以關閉：

- **追更**：只更新目錄，新章節列在書架上供線上閱讀，不下載。
- **自動下載**：更新目錄後下載新章節。只下載這次檢查才出現的章節；追更期間已經列出的，之後改成自動下載也不會補下載。

檢查分兩層：

- **系列追本**：來源出現新的一本（其中沒有任何章節是之前看過的）時，建立那一本；自動下載時下載其中所有章節。之前就有、但不在書架上的本不會動。
- **本追章**：更新已連結的每一本的目錄；自動下載時下載新章節。

`refresh`：要求來源重新向原網站取得系列與章節列表。params 同 `series`，result 為 `null`。

### 4.5 閱讀

`article`（小說）：

```jsonc
// params
{ "instance": "home", "series": "7", "book": "-", "unit": "11" }
// result
{ "markdown": "# 第1話\n\n內文…" }
```

內文裡的圖片用相對路徑，例如 `![](img/1.jpg)`；Lorek 讀到時會用 `asset` 向外掛要檔案（見 4.6）。

`pages`（漫畫）：params 同 `article`，result 為 `{ "pages": [ { "name": "001", "w": 0, "h": 0 } ] }`，寬高不知道時填 0。

漫畫來源呼叫 `article`、小說來源呼叫 `pages` 時，回 `wrong_kind`（-32003）。

### 4.6 圖片：`cover` / `page` / `asset`

```jsonc
// cover params
{ "instance": "home", "series": "7" }
// page params（index 從 0 起）
{ "instance": "home", "series": "7", "book": "-", "unit": "11", "index": 0 }
// asset params：小說內文以相對路徑引用的檔案，例如插圖
{ "instance": "home", "series": "7", "book": "v1", "unit": "11", "path": "img/1.jpg" }
```

`asset` 的 `path` 來自瀏覽器，外掛必須自行檢查（例如只允許自己網站的圖片主機），不合法時回 `not_found`。

result 是下面兩種之一：

```jsonc
// 1. 圖片網址：Lorek 帶著 headers 自己下載（建議）
{ "url": "http://localhost:4567/api/v1/manga/7/thumbnail", "headers": { "Authorization": "Basic …" } }
// 2. 圖片內容：base64，適合沒有網址可給的外掛
{ "data": "iVBORw0KGgo…", "type": "image/png" }
```

`type` 是 Content-Type。給網址時可省略，Lorek 會用下載回應的 Content-Type；下載回 404 時視為 `not_found`。

### 4.7 通知

- `shutdown`：外掛應該盡快結束。之後標準輸入會被關閉；讀到 EOF 也應該結束。
- `$/cancelRequest`：`{ "id": 3 }`。Lorek 不再需要這個請求的結果（例如使用者翻頁了）。外掛應該停止處理；之後回不回應都可以，Lorek 會忽略。

### 4.8 設定表單：`suggest` / `fields`（選用）

外掛在 `initialize` 的 `features` 列出的方法，設定頁才會使用。兩者都在使用者編輯來源設定時呼叫，不屬於任何 instance；`settings` 是表單目前填的值（編輯既有來源時，隱藏的密碼已換回存著的值）。

`suggest`：標記 `"suggest": true` 的欄位，在使用者輸入時要建議的值。

```jsonc
// params
{ "key": "package", "query": "nhent", "settings": { "repo": "https://example.com/index.json" } }
// result
{ "options": [ { "value": "eu.kanade.tachiyomi.extension.all.nhentai", "label": "NHentai", "detail": "all/en/ja/zh・1.4.1" } ] }
```

使用者選了一項時，網頁把欄位設為 `value`；新增來源且還沒改過名稱時，也把來源名稱設為 `label`。

`fields`：依已填的設定，回傳要多顯示的欄位，例如所選項目自己的選項。外掛的必填欄位都填了之後，網頁才會詢問，之後這些欄位一改就再問一次。

```jsonc
// params
{ "settings": { "repo": "https://example.com/index.json", "package": "eu.kanade.tachiyomi.extension.all.nhentai" } }
// result
{ "fields": [
  { "key": "pref.lang", "label": "顯示語言", "type": "select", "default": "en", "options": [ { "value": "zh", "label": "中文" }, { "value": "en", "label": "English" } ] },
  { "key": "pref.blur", "label": "模糊封面", "type": "bool", "default": "false" }
] }
```

- 這些欄位的值和其他設定一起存在來源的 `settings`，在 `open` 時送給外掛。儲存時，只留下 `initialize` 與這次 `fields` 列出的欄位的值。
- `password` 欄位的 `key` 必須列在 `initialize` 的 `secrets`，Lorek 才知道要隱藏它的值；沒列出的會當成 `text`。
- 回應可能要花一點時間（例如外掛要先下載東西），網頁會顯示讀取中。

## 5. 錯誤

錯誤回應的 `code` 決定 Lorek 怎麼回報：

| code | 名稱 | 意義 | Lorek 回給瀏覽器 |
|---|---|---|---|
| -32001 | `not_found` | 系列、章節或頁面不存在 | 404 |
| -32002 | `invalid` | 無法處理的請求，例如未知的 mode、錯誤的設定 | 400 |
| -32003 | `wrong_kind` | 對漫畫要內文、對小說要頁面 | 400 |
| -32004 | `remote` | 原網站或背後的伺服器失敗、連不上、驗證失敗 | 502 |
| -32005 | `not_open` | instance 沒有開啟（正常情況不會發生） | 502 |
| -32800 | `cancelled` | 已被 `$/cancelRequest` 取消 | — |
| -32700 / -32600 / -32601 / -32602 / -32603 | JSON-RPC 標準錯誤 | -32602 視為 `invalid`，其他視為 `remote` | 400 / 502 |

`message` 會直接顯示給使用者，請寫清楚原因。

```json
{"jsonrpc":"2.0","id":5,"error":{"code":-32004,"message":"suwayomi: authentication failed"}}
```

## 6. 用 Go 撰寫

`pkg/plugin` 處理了協定的所有細節：

```go
func main() {
	plugin.Serve(plugin.Plugin{
		Name:     "Foo",
		Settings: []plugin.Field{{Key: "token", Label: "Token", Type: plugin.FieldPassword, Required: true}},
		Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
			return newFoo(settings["token"])
		},
	})
}
```

- instance 實作 `source.Online`（`pkg/source`）。若也實作 `io.Closer`，`close` 時會呼叫 `Close`。
- 若實作 `plugin.Locator`，`cover`／`page` 會回傳圖片網址；否則讀出 `Cover`／`OpenPage` 的內容以 base64 回傳。`plugin.AssetLocator` 之於 `asset`／`Asset` 也一樣。
- 想把來源加進 `lorek-sources`，在 `cmd/lorek-sources/plugin.go` 的 `sources` 登記一個 `plugin.Plugin` 即可。
- 回傳 `source.ErrNotFound`、`source.ErrInvalid`、`source.ErrWrongKind`、`*source.RemoteError` 會自動對應到錯誤碼；其他錯誤視為 `remote`。
- `Plugin` 設了 `Suggest`、`Fields` 時，會自動列在 `features` 並回應 `suggest`、`fields`。`Fields` 會回傳 `password` 欄位時，把它們的 `key` 列在 `Secrets`。
- `Serve` 會把 `os.Stdout` 改指向標準錯誤，避免誤印的內容破壞協定。

## 7. 手動測試

```bash
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}' \
  '{"jsonrpc":"2.0","id":2,"method":"open","params":{"instance":"a","settings":{"source":"suwayomi","url":"http://localhost:4567"}}}' \
  | ./lorek-sources
```

注意這樣一次送出時，後面的請求可能在 `open` 完成前就被處理；Lorek 本身會等 `open` 回應後才送其他請求。
