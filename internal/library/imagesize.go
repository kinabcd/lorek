package library

import (
	"bufio"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"strings"

	_ "golang.org/x/image/webp"
)

// imageExts are the page and cover formats (spec §2.1).
var imageExts = map[string]string{
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
	"gif":  "image/gif",
	"avif": "image/avif",
}

// imageType returns the content type of an image file name, or "" when the
// name is not an image.
func imageType(name string) string {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	return imageExts[ext]
}

// imageSize reads the width and height from an image header. It returns
// zeros when the format is unknown or the header cannot be parsed.
func imageSize(r io.Reader, name string) (w, h int) {
	br := bufio.NewReaderSize(r, 64<<10)
	if imageType(name) == "image/avif" {
		return avifSize(br)
	}
	cfg, _, err := image.DecodeConfig(br)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// avifSize finds the first "ispe" (image spatial extents) property in an
// AVIF/HEIF file: meta > iprp > ipco > ispe. Only the first 64 KiB are read.
func avifSize(r io.Reader) (w, h int) {
	data, _ := io.ReadAll(io.LimitReader(r, 64<<10))
	return findIspe(data, 0)
}

// findIspe walks the ISOBMFF boxes in data. depth guards against malformed
// nesting.
func findIspe(data []byte, depth int) (w, h int) {
	if depth > 4 {
		return 0, 0
	}
	for len(data) >= 8 {
		size := int(binary.BigEndian.Uint32(data))
		typ := string(data[4:8])
		hdr := 8
		if size == 1 && len(data) >= 16 {
			size = int(binary.BigEndian.Uint64(data[8:16]))
			hdr = 16
		} else if size == 0 {
			size = len(data)
		}
		if size < hdr || size > len(data) {
			// truncated box: still look inside what we have
			size = len(data)
		}
		body := data[hdr:size]
		switch typ {
		case "meta":
			// full box: skip version and flags
			if len(body) >= 4 {
				if w, h := findIspe(body[4:], depth+1); w > 0 {
					return w, h
				}
			}
		case "iprp", "ipco":
			if w, h := findIspe(body, depth+1); w > 0 {
				return w, h
			}
		case "ispe":
			if len(body) >= 12 {
				return int(binary.BigEndian.Uint32(body[4:8])), int(binary.BigEndian.Uint32(body[8:12]))
			}
		}
		data = data[size:]
	}
	return 0, 0
}
