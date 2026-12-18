package library

import (
	"slices"
	"testing"
)

func TestSortNatural(t *testing.T) {
	for _, tc := range [][]string{
		{"第1章", "第2章", "第10章", "第11章"},
		{"第一卷", "第二卷", "第九卷", "第十卷", "第十一卷", "第二十卷", "第一百零五卷"},
		{"第12卷", "第12.5卷", "第13卷"},
		{"001.jpg", "002.jpg", "010.jpg", "100.jpg"},
		{"1.jpg", "2.jpg", "10.jpg"},
		{"第１話", "第２話", "第１０話"},
		{"a", "a1", "a2", "b"},
		{"番外", "第1話"},
		{"第1話", "第1話.cbz"},
	} {
		got := slices.Clone(tc)
		slices.Reverse(got)
		SortNatural(got)
		if !slices.Equal(got, tc) {
			t.Errorf("got %q, want %q", got, tc)
		}
	}
}

func TestParseCN(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
	}{
		{"一", 1}, {"十", 10}, {"十二", 12}, {"二十", 20}, {"二十三", 23},
		{"一百零五", 105}, {"兩百", 200}, {"三千", 3000}, {"二萬三千", 23000},
		{"二〇二六", 2026}, {"萬", 10000},
	} {
		if got := parseCN([]rune(tc.in)); got != tc.want {
			t.Errorf("parseCN(%q) = %v; want %v", tc.in, got, tc.want)
		}
	}
}

func TestNaturalCompareStable(t *testing.T) {
	// equal values with different text must still order deterministically
	if NaturalCompare("第01話", "第1話") == 0 {
		t.Fatal("different names compared equal")
	}
	if NaturalCompare("x", "x") != 0 {
		t.Fatal("same name compared unequal")
	}
}
