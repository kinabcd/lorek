package library

import (
	"errors"
	"strings"
	"testing"
)

func TestEncodeName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"第1章 是/否？", "第1章 是%2F否？"},
		{"Re:Zero", "Re%3AZero"},
		{".hack", "%2Ehack"},
		{"_x", "%5Fx"},
		{"100%", "100%25"},
		{".", "%2E"},
		{"..", "%2E%2E"},
		{"  a b  ", "a b"},
		{"end.", "end%2E"},
		{"a\tb", "a%09b"},
		{`<>|*?"\`, "%3C%3E%7C%2A%3F%22%5C"},
		{"-", "-"},
		{"一般名稱", "一般名稱"},
	} {
		got, err := EncodeName(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("EncodeName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestEncodeNameErrors(t *testing.T) {
	for _, in := range []string{"", "   ", strings.Repeat("長", 81), "bad\xff"} {
		if _, err := EncodeName(in); !errors.Is(err, ErrInvalidName) {
			t.Errorf("EncodeName(%q): got %v", in, err)
		}
	}
}

func TestDecodeName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"第1章 是%2F否？", "第1章 是/否？"},
		{"Re%3AZero", "Re:Zero"},
		{"%2E%2E", ".."},
		{"100%25", "100%"},
		{"100%完成", "100%完成"},
		{"50%", "50%"},
		{"%zz", "%zz"},
		{"%E7%AF%84", "範"},
		{"%E7%AF", "%E7%AF"}, // not valid UTF-8, kept
		{"plain", "plain"},
	} {
		if got := DecodeName(tc.in); got != tc.want {
			t.Errorf("DecodeName(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for _, in := range []string{"a/b", "%", ".x.", "Re:Zero 第2卷", "%41", "a\nb"} {
		enc, err := EncodeName(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := DecodeName(enc); got != in {
			t.Errorf("round trip %q -> %q -> %q", in, enc, got)
		}
	}
}

func TestUnitTitle(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"第1章.md", "第1章"},
		{"第20话.CBZ", "第20话"},
		{"第1話", "第1話"},
		{"a%2Fb.md", "a/b"},
		{".md", ".md"},
	} {
		if got := UnitTitle(tc.in); got != tc.want {
			t.Errorf("UnitTitle(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidID(t *testing.T) {
	for _, id := range []string{"a", "-", "第1章.md", "%2E", "_x"} {
		if !validID(id) {
			t.Errorf("%q should be valid", id)
		}
	}
	for _, id := range []string{"", ".", "..", "a/b", `a\b`, "a\x00"} {
		if validID(id) {
			t.Errorf("%q should be invalid", id)
		}
	}
}
