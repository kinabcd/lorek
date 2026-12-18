# 測試圖片

Go 標準庫與 golang/x 都無法寫出 webp、avif，所以這兩種格式各放一張 4×6 的小圖；其餘格式（jpg、png、gif）與 cbz 都在測試執行時產生（見 `fixture_test.go`）。

| 檔案 | 大小 | 產生方式 |
|---|---|---|
| `4x6.webp` | 40 bytes | `vips black base.png 4 6 && vips copy base.png 4x6.webp[lossless,keep=none]` |
| `4x6.avif` | 298 bytes | `vips copy base.png s.png[keep=none] && avifenc -y 400 -d 8 --ignore-exif --ignore-xmp --ignore-icc -q 60 s.png 4x6.avif` |
