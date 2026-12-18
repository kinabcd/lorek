package library

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The test data is built at run time in t.TempDir(); only webp and avif,
// which Go cannot write, live in testdata/ (spec §9).

// imageBytes returns a small solid image of the given format (jpg, png, gif,
// webp, avif). webp and avif come from testdata and are always 4×6.
func imageBytes(t testing.TB, format string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 20), uint8(y * 5), 120, 255})
		}
	}
	var buf bytes.Buffer
	var err error
	switch format {
	case "jpg", "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "png":
		err = png.Encode(&buf, img)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	case "webp", "avif":
		data, rerr := os.ReadFile(filepath.Join("testdata", "4x6."+format))
		if rerr != nil {
			t.Fatal(rerr)
		}
		return data
	default:
		t.Fatalf("unknown format %s", format)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// zipEntry is one entry of a test cbz. Dir entries end with "/".
type zipEntry struct {
	name  string
	data  []byte
	store bool
}

func cbzBytes(t testing.TB, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		method := zip.Deflate
		if e.store {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const testComicInfo = `<?xml version='1.0' encoding='UTF-8' ?>
<ComicInfo xmlns:xsd="http://www.w3.org/2001/XMLSchema">
  <Title>第20话</Title>
  <Series>小精灵是恶棍</Series>
  <Summary>暂无</Summary>
  <Writer>매사, 앙우</Writer>
  <Genre>纯爱, 奇幻</Genre>
  <ty:PublishingStatusTachiyomi xmlns:ty="http://www.w3.org/2001/XMLSchema">Ongoing</ty:PublishingStatusTachiyomi>
</ComicInfo>`

// tree writes files under dir. Keys are slash-separated paths; a key ending
// in "/" creates a directory.
func tree(t testing.TB, dir string, files map[string][]byte) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// sampleLibrary builds a contents directory shaped like the example data directory (out/data):
//
//	範例小說/第一卷/第1章.md, 第2章.md, 第10章.md, images/a.png
//	範例小說/第二卷/第1章.md
//	小精灵是恶棍/-/第20话.cbz (with ComicInfo.xml), 第21话.cbz
//	範例漫畫2/神的誕生篇/第1話/001.jpg 002.png 010.gif, ComicInfo.xml
//	空系列/ (empty, unknown type)
func sampleLibrary(t testing.TB) (string, *Library) {
	t.Helper()
	dir := t.TempDir()
	tree(t, dir, map[string][]byte{
		"範例小說/第一卷/第1章.md":       []byte("# 第1章\n\n內容一"),
		"範例小說/第一卷/第2章.md":       []byte("\uFEFF第二章"),
		"範例小說/第一卷/第10章.md":      []byte("第十章"),
		"範例小說/第一卷/images/a.png": imageBytes(t, "png", 3, 5),
		"範例小說/第二卷/第1章.md":       []byte("下一卷"),
		"範例小說/notes.txt":        []byte("ignored"),
		"範例小說/.hidden/":         nil,
		"小精灵是恶棍/-/第20话.cbz": cbzBytes(t,
			zipEntry{name: "002.jpg", data: imageBytes(t, "jpg", 8, 40)},
			zipEntry{name: "001.jpg", data: imageBytes(t, "jpg", 8, 12), store: true},
			zipEntry{name: "010.webp", data: imageBytes(t, "webp", 0, 0)},
			zipEntry{name: "sub/", data: nil},
			zipEntry{name: "__MACOSX/._001.jpg", data: []byte("x")},
			zipEntry{name: ".DS_Store", data: []byte("x")},
			zipEntry{name: "notes.txt", data: []byte("x")},
			zipEntry{name: "ComicInfo.xml", data: []byte(testComicInfo)},
		),
		"小精灵是恶棍/-/第21话.cbz":             cbzBytes(t, zipEntry{name: "p1.avif", data: imageBytes(t, "avif", 0, 0)}),
		"範例漫畫2/神的誕生篇/第1話/001.jpg":       imageBytes(t, "jpg", 10, 14),
		"範例漫畫2/神的誕生篇/第1話/002.png":       imageBytes(t, "png", 10, 30),
		"範例漫畫2/神的誕生篇/第1話/010.gif":       imageBytes(t, "gif", 10, 10),
		"範例漫畫2/神的誕生篇/第1話/ComicInfo.xml": []byte(`<ComicInfo><Writer>matoba</Writer><Genre>冒险, 奇幻</Genre><ty:PublishingStatusTachiyomi xmlns:ty="x">Completed</ty:PublishingStatusTachiyomi></ComicInfo>`),
		"空系列/":  nil,
		".tmp/": nil,
	})
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return dir, l
}
