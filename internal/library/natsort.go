package library

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// NaturalLess orders names naturally (spec §2.2): runs of digits, including
// decimals such as "12.5" and Chinese numerals such as "十二", compare by
// value; everything else compares as text.
func NaturalLess(a, b string) bool {
	return NaturalCompare(a, b) < 0
}

func NaturalCompare(a, b string) int {
	ta, tb := tokenize(a), tokenize(b)
	for i := 0; i < len(ta) && i < len(tb); i++ {
		x, y := ta[i], tb[i]
		if x.num && y.num {
			if c := cmp.Compare(x.val, y.val); c != 0 {
				return c
			}
			continue
		}
		if c := strings.Compare(x.text, y.text); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(len(ta), len(tb)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// SortNatural sorts names in place with NaturalCompare.
func SortNatural(names []string) {
	slices.SortFunc(names, NaturalCompare)
}

type token struct {
	text string
	num  bool
	val  float64
}

func tokenize(s string) []token {
	rs := []rune(s)
	var out []token
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case isDigit(r):
			j := i
			for j < len(rs) && isDigit(rs[j]) {
				j++
			}
			// a decimal part, only when a digit follows the dot
			if j+1 < len(rs) && rs[j] == '.' && isDigit(rs[j+1]) {
				j++
				for j < len(rs) && isDigit(rs[j]) {
					j++
				}
			}
			text := string(rs[i:j])
			v, _ := strconv.ParseFloat(asciiDigits(text), 64)
			out = append(out, token{text: text, num: true, val: v})
			i = j
		case isCNNumeral(r):
			j := i
			for j < len(rs) && isCNNumeral(rs[j]) {
				j++
			}
			text := string(rs[i:j])
			out = append(out, token{text: text, num: true, val: parseCN(rs[i:j])})
			i = j
		default:
			j := i
			for j < len(rs) && !isDigit(rs[j]) && !isCNNumeral(rs[j]) {
				j++
			}
			out = append(out, token{text: string(rs[i:j])})
			i = j
		}
	}
	return out
}

// isDigit accepts ASCII and full-width digits.
func isDigit(r rune) bool {
	return '0' <= r && r <= '9' || '０' <= r && r <= '９'
}

func asciiDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if '０' <= r && r <= '９' {
			return r - '０' + '0'
		}
		return r
	}, s)
}

var cnDigits = map[rune]float64{
	'〇': 0, '零': 0, '一': 1, '二': 2, '兩': 2, '两': 2, '三': 3, '四': 4,
	'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
}

var cnUnits = map[rune]float64{'十': 10, '百': 100, '千': 1000}

func isCNNumeral(r rune) bool {
	_, d := cnDigits[r]
	_, u := cnUnits[r]
	return d || u || r == '萬' || r == '万'
}

// parseCN parses a run of Chinese numerals: "十二" is 12, "一百零五" is 105,
// "二萬三千" is 23000. A run without units, such as "二〇二六", is read digit
// by digit.
func parseCN(rs []rune) float64 {
	hasUnit := false
	for _, r := range rs {
		if _, ok := cnDigits[r]; !ok {
			hasUnit = true
			break
		}
	}
	if !hasUnit {
		var v float64
		for _, r := range rs {
			v = v*10 + cnDigits[r]
		}
		return v
	}
	var total, section, num float64
	for _, r := range rs {
		if d, ok := cnDigits[r]; ok {
			num = d
			continue
		}
		if u, ok := cnUnits[r]; ok {
			if num == 0 {
				num = 1 // "十二" means one ten
			}
			section += num * u
			num = 0
			continue
		}
		// 萬
		section += num
		if section == 0 {
			section = 1
		}
		total += section * 10000
		section, num = 0, 0
	}
	return total + section + num
}
