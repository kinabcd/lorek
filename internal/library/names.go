package library

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxNameBytes is the longest escaped file name EncodeName accepts. It leaves
// room for ".md"/".cbz" and the temporary-file suffixes.
const MaxNameBytes = 240

var ErrInvalidName = errors.New("invalid name")

// EncodeName turns a display name into a file name, escaping the characters
// that cannot appear in one as %XX.
func EncodeName(display string) (string, error) {
	s := strings.TrimSpace(display)
	if s == "" {
		return "", fmt.Errorf("%w: empty", ErrInvalidName)
	}
	var b strings.Builder
	for i, r := range s {
		last := i+utf8.RuneLen(r) == len(s)
		switch {
		case r == utf8.RuneError:
			return "", fmt.Errorf("%w: not UTF-8", ErrInvalidName)
		case mustEscape(r),
			i == 0 && (r == '.' || r == '_'),
			last && (r == '.' || r == ' '):
			escapeRune(&b, r)
		default:
			b.WriteRune(r)
		}
	}
	name := b.String()
	if len(name) > MaxNameBytes {
		return "", fmt.Errorf("%w: longer than %d bytes", ErrInvalidName, MaxNameBytes)
	}
	return name, nil
}

func mustEscape(r rune) bool {
	if r < 0x20 || r == 0x7f {
		return true
	}
	return strings.ContainsRune(`%/\:*?"<>|`, r)
}

func escapeRune(b *strings.Builder, r rune) {
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], r)
	for _, c := range buf[:n] {
		fmt.Fprintf(b, "%%%02X", c)
	}
}

// DecodeName turns a file name back into its display name. Only valid %XX
// sequences whose bytes form valid UTF-8 are decoded; anything else is kept
// as is, so hand-made names such as "100%完成" still display correctly.
func DecodeName(name string) string {
	if !strings.Contains(name, "%") {
		return name
	}
	var out strings.Builder
	for i := 0; i < len(name); {
		// collect a run of consecutive %XX sequences
		j := i
		var run []byte
		for j+2 < len(name) && name[j] == '%' && isHex(name[j+1]) && isHex(name[j+2]) {
			run = append(run, unhex(name[j+1])<<4|unhex(name[j+2]))
			j += 3
		}
		if j > i {
			if utf8.Valid(run) {
				out.Write(run)
			} else {
				out.WriteString(name[i:j])
			}
			i = j
			continue
		}
		out.WriteByte(name[i])
		i++
	}
	return out.String()
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// UnitTitle is the display title of a unit file name: the name without its
// .md/.cbz extension, decoded.
func UnitTitle(id string) string {
	lower := strings.ToLower(id)
	for _, ext := range []string{".md", ".cbz"} {
		if strings.HasSuffix(lower, ext) && len(id) > len(ext) {
			id = id[:len(id)-len(ext)]
			break
		}
	}
	return DecodeName(id)
}

// validID reports whether id can be used as one path segment inside the
// contents directory. It accepts any existing file name, including ones made
// by hand, but never a separator or a dot segment.
func validID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	return !strings.ContainsAny(id, "/\\\x00")
}

// hidden reports whether a file name is skipped by the scanner: one
// that starts with ".", as temporary files do, or with "_".
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}
