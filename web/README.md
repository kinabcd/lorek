# Lorek 前端

Lit 元件，以 TypeScript 撰寫（`src/`），建置到 `dist/` 後由 `internal/server` 內嵌到執行檔。`dist/` 不進版控。

## 1. 建置

不需要 Node.js 或 npm，全部透過 `go tool`：

```bash
go generate ./web
```

步驟寫在 `embed.go` 的 `go:generate`：

1. 以 `tsc` 做型別檢查（`go tool -modfile=tools.mod tsc -p .`）。
2. 以 `esbuild` 把 `src/main.ts` 打包成 `dist/main.js`，並把 `src/index.html`、`src/icon.svg` 複製到 `dist/`。

兩個工具都宣告在這個目錄的 `tools.mod`（`tools.sum`），讓它們不進專案的 `go.mod`。`-modfile` 只替換 go.mod 的內容，模組根目錄仍由專案的 `go.mod` 決定，所以 `tools.mod` 的 module 名稱與專案相同。第一次執行需要編譯這兩個工具，約需數分鐘。

開發時可設定 `LOREK_UI=<路徑>/web/dist`，讓伺服器直接從磁碟讀取前端，改完只要重新 `go generate ./web`，不必重新編譯執行檔。

`tsconfig.json` 的 `paths` 把 import 對應到 `vendor/`，`tsc` 與 `esbuild` 都讀它。

- DOMPurify 的程式（`.mjs`）與型別（`.d.mts`）無法放在同一個 `paths` 項目：esbuild 會把 `.d.mts` 當成程式載入，所以型別另外以 `dompurify-types` 這個名稱對應，由 `src/vendor.d.ts` 宣告給 `dompurify`。
- SortableJS 沒有附型別（型別在另一個套件 `@types/sortablejs`，不引入），由 `src/vendor.d.ts` 宣告用到的部分。

| 工具 | 版本 | 宣告於 |
|---|---|---|
| esbuild（`github.com/evanw/esbuild`） | v0.28.2 | `tools.mod` |
| tsc（`github.com/microsoft/TypeScript/tsc`） | v0.0.0-20261203234819-752806420946（7.1.1-rc） | `tools.mod` |

更新工具（在這個目錄執行）：

```bash
go get -modfile=tools.mod -tool github.com/evanw/esbuild/cmd/esbuild@<version>
go get -modfile=tools.mod -tool github.com/microsoft/TypeScript/tsc@<version>
```

不要執行 `go mod tidy -modfile=tools.mod`：它會掃描整個專案，把主模組的相依套件拉進 `tools.mod`。

## 2. 第三方套件

放在 `vendor/`，取自 npm registry 的 tarball。Lit、marked、DOMPurify 從 loam（`plugins/webui/web/vendor`）複製，SortableJS 於 2026-12-13 取得。

| 套件 | 版本 | 位置 | Tarball sha256 |
|---|---|---|---|
| `lit` | 3.3.3 | `vendor/lit` | `92f8d5bcd63e2d5efc41afd0a3d58a0a0f554ef826af9c8e368887c71949fd4d` |
| `lit-html` | 3.3.3 | `vendor/lit-html` | `ae004138a6327c362fee8e48db2a8ee9619a6ca3014c802857395e6ac447a0eb` |
| `lit-element` | 4.2.2 | `vendor/lit-element` | `436004379d2f0ce912435c9cbcf9cabb28a3cfd9fb6823c7a7c6d686124b162e` |
| `@lit/reactive-element` | 2.1.2 | `vendor/@lit/reactive-element` | `1fdaf29e5284fc7ffeab352c51edb3c017d73c4e98f0cd3dc53fb8dd555775e5` |
| `marked` | 18.1.2 | `vendor/marked` | `9e3e0f5beb9c15a671025eb588c64dc8078a529121d1de809f8752bc422ad09d` |
| `dompurify` | 3.4.17 | `vendor/dompurify` | `056cbdae276897208b88c21d1d779adfa09ad7be488a2f510a28e900d3bbffe7` |
| `sortablejs` | 1.15.7 | `vendor/sortablejs` | `66cbfc8fa18860783584fe0c346baf6cbf3399da72d23d21053425ba232abed4` |

檔案內容未修改，只刪除瀏覽器打包用不到的檔案：

- Lit 各套件：刪除 `development/`、`node/`、`*.map`、`README.md`、`logo.svg`、`polyfill-support.*`。
- `marked`：只保留 `package.json`、`LICENSE`、`lib/marked.esm.js`、`lib/marked.d.ts`。
- `dompurify`：只保留 `package.json`、`LICENSE`、`LICENSE-MPL`、`dist/purify.es.mjs`、`dist/purify.es.d.mts`。
- `sortablejs`：只保留 `package.json`、`LICENSE`、`modular/sortable.esm.js`。

### 更新

```bash
cd web/vendor
npm pack lit@<version>          # lit-html、lit-element、@lit/reactive-element、marked、dompurify、sortablejs 同樣
rm -rf lit && mkdir lit && tar xzf lit-<version>.tgz -C lit --strip-components=1
find . \( -name development -o -name node \) -type d -prune -exec rm -rf {} +
find . \( -name '*.map' -o -name README.md -o -name logo.svg -o -name 'polyfill-support*' -o -name '*.tgz' \) -delete
```

`marked`、`dompurify`、`sortablejs` 依上面的清單只保留需要的檔案。之後更新上面的表格，並執行 `go generate ./web`。
