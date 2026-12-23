# Lorek

Lorek 是小說與漫畫二合一的個人書架。它是一個 Go 執行檔，提供網頁介面瀏覽、閱讀與管理書籍；不使用資料庫，所有內容、閱讀進度與設定都以資料夾和檔案存在一個資料目錄裡，可以直接用檔案總管整理，也能搭配 Syncthing 等工具跨裝置同步（見[跨裝置同步](#跨裝置同步)）。

名字來自 lore（故事）與 locker（收納櫃）的組合。

> [!WARNING]
> 這是作者為了自己的需求而開發的專案，**不接受 Pull Request**。
> 歡迎開 Issue 回報問題或提出建議，但不保證會處理或實作。
> 若有不同的需求，歡迎 fork 後自行修改。

Lorek 沒有登入功能，假設只有一位使用者。預設只聽 `127.0.0.1`，若要從其他裝置連線，請放在反向代理或 VPN 之後，不要直接暴露到網際網路。

## 功能

- **書架**：封面列表，依類型、狀態、標籤、作者篩選與搜尋；外部修改資料夾時自動更新。
- **主題**：整個網站可選亮色、暗色、米色或跟隨系統，在設定頁切換，所有裝置共用。
- **小說閱讀器**：Markdown 或純文字，可調整字級、行高與寬度，記住捲動位置。
- **漫畫閱讀器**：單頁或條漫模式，左右翻頁方向可設定；章可以是圖片資料夾或 `.cbz`。
- **管理**：在網頁上新增、刪除、排序系列、本與單元；上傳 cbz 或圖片建立章、編輯頁面順序；編輯小說內容；編輯作者、標籤、簡介、封面。
- **小說與漫畫混合**：每一本各自是小說或漫畫，同一部作品的小說版與漫畫版可以放在同一個系列；在書架上選取多個系列即可合併成一個。
- **線上來源**：透過來源外掛瀏覽線上的作品，線上閱讀或下載到書架，並定期檢查新章節自動下載。線上看過的頁面會暫存，之後下載時不必重抓。
- 支援手機瀏覽器。

## 建置

需要 Go 1.27 以上。前端的型別檢查與打包也透過 `go tool` 執行，不需要 Node.js。

```bash
go tool make              # 建置 linux/amd64、linux/arm64、windows/amd64 到 out/
go tool make buildcurrent # 只建置目前平台
go tool make test         # 執行測試
```

會產生兩個執行檔：

- `lorek`：書架伺服器。
- `lorek-sources`：內建的來源外掛（見[線上來源](#線上來源)）。

第一次建置需要編譯前端工具（tsc、esbuild），約需數分鐘。前端的細節見 [web/README.md](web/README.md)。

## 執行

```bash
lorek -data /path/to/data
```

然後用瀏覽器開啟 <http://127.0.0.1:8080>。

| 參數 | 說明 |
|---|---|
| `-data <路徑>` | 資料目錄，必填；不存在時會建立 |
| `-listen <位址>` | 監聽位址，例如 `0.0.0.0:8080`；覆寫 `config.json` 的 `listen` |
| `-version` | 顯示版本後結束 |

## 資料目錄

```
<data>/
├── config.json          # 設定，大部分可在網頁的設定頁修改
├── contents/            # 書架，每個子資料夾是一個系列
├── online/              # 線上來源的閱讀進度與下載佇列
└── cache/               # 線上閱讀的暫存，Lorek 未執行時可整個刪除
```

`contents/` 的結構：

```
contents/
├── 某部小說/
│   ├── series.json      # 作者、標籤、簡介等（選用，網頁上編輯時會寫入）
│   ├── cover.jpg        # 封面（選用）
│   ├── 第一卷/          # 本
│   │   ├── 第1章.md     # 篇（Markdown 或純文字，UTF-8）
│   │   └── images/      # 篇內插圖（選用）
│   └── 第二卷/
│       └── 第1章.md
└── 某部漫畫/
    └── -/               # 只有一本時命名為 "-"，介面上不顯示這一層
        ├── 第1話/       # 章：圖片資料夾
        │   ├── 001.jpg
        │   └── 002.jpg
        └── 第2話.cbz    # 章：cbz
```

- 每一本依內容判斷是小說（有 `.md`）或漫畫（有 `.cbz` 或章資料夾；只有 `images/` 不算），`series.json` 的 `type`、`bookTypes` 可以指定。
- 本、單元與頁依名稱自然排序（`第2章` 排在 `第10章` 之前，也認得中文數字）；本與單元也可以在網頁上拖曳排序。
- 以 `.` 或 `_` 開頭的檔案與資料夾會被忽略。
- 閱讀進度存在各系列的 `progress.json`。

### 跨裝置同步

資料目錄可以用 [Syncthing](https://syncthing.net/) 之類的檔案同步工具在多台裝置間同步，其他裝置同步過來的變更會自動反映在書架上，不必重新啟動。

因為不使用資料庫，每個系列的進度與設定都是各自的小檔案：讀了一章只會改動那個系列的 `progress.json`，編輯簡介只會改動 `series.json`，同步時只傳這幾個檔案，而不是整個資料庫。

`cache/` 是暫存，不必同步。Syncthing 的暫存檔與 `.stfolder`、`.stversions` 以 `.` 開頭，Lorek 會忽略。

## 線上來源

線上來源由來源外掛提供。外掛是獨立的程式，Lorek 透過標準輸入／輸出以 JSON-RPC 與它溝通，可以用任何語言撰寫。要執行哪些外掛只能在 `config.json` 的 `sourceTypes` 設定，改完要重新啟動：

```jsonc
"sourceTypes": {
  "builtin": { "command": "/usr/lib/lorek/lorek-sources" }
}
```

`lorek-sources` 內建的來源種類，新增來源時在網頁上選擇（設定 `source`）：

- `suwayomi`：[Suwayomi](https://github.com/Suwayomi/Suwayomi-Server) 伺服器。
- `folder`：本機資料夾，每個子資料夾是一部漫畫，裡面的圖片資料夾或 `.cbz`／`.zip` 是一話。

設定好類型後，在網頁的「探索」頁新增來源。

v0.1.0 及更早的版本用命令列參數選擇（`"args": ["suwayomi"]`），現在不再接受參數。升級時先停止 Lorek，把 `sourceTypes` 裡的 `suwayomi`、`folder` 換成上面的 `builtin`，再把 `sources` 裡這些來源的 `type` 改成 `builtin`，並在 `settings` 加上 `"source": "suwayomi"` 或 `"source": "folder"`；`id` 保持不變，書架與閱讀進度才會接續。

協定與撰寫外掛的方式見 [docs/source-plugin.md](docs/source-plugin.md)。

## 開發

- 設定環境變數 `LOREK_UI=<repo>/web/dist`，伺服器會直接從磁碟讀取前端；修改前端後執行 `go generate ./web` 即可，不必重新編譯執行檔。
- 第三方前端套件放在 `web/vendor/`，各自保有原本的授權，來源與校驗值見 [web/README.md](web/README.md)。

## 授權

[MIT](LICENSE)
