package views

import (
	"fmt"
	"strconv"
	"strings"
)

const nbsp = " " // keeps "12 937 ₴" on one line

// Money formats kopecks as "12 937,50 ₴" (kopecks shown only when non-zero).
func Money(k int64) string {
	sign := ""
	if k < 0 {
		sign, k = "−", -k
	}
	s := sign + group(k/100)
	if f := k % 100; f != 0 {
		s += fmt.Sprintf(",%02d", f)
	}
	return s + nbsp + "₴"
}

// MoneyRound formats kopecks rounded to whole hryvnias: "12 938 ₴".
func MoneyRound(k int64) string {
	if k < 0 {
		return Money(-((-k + 50) / 100 * 100))
	}
	return Money((k + 50) / 100 * 100)
}

// Signed is MoneyRound with an explicit "+" for gains.
func Signed(k int64) string {
	if k > 0 {
		return "+" + MoneyRound(k)
	}
	return MoneyRound(k)
}

func group(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteString(nbsp)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Percent formats a ratio: 0.1621 → "16,21%".
func Percent(r float64) string {
	return strings.Replace(strconv.FormatFloat(r*100, 'f', 2, 64), ".", ",", 1) + "%"
}

// PercentBP formats basis points: 1675 → "16,75%".
func PercentBP(bp int64) string { return Percent(float64(bp) / 10000) }

// Date formats "2026-06-24" as "24.06.2026".
func Date(ymd string) string {
	if len(ymd) != 10 {
		return ymd
	}
	return ymd[8:10] + "." + ymd[5:7] + "." + ymd[0:4]
}

var months = [...]string{"січ", "лют", "бер", "кві", "тра", "чер", "лип", "сер", "вер", "жов", "лис", "гру"}

// MonthLabel formats "2026-10" as "жов 26".
func MonthLabel(ym string) string {
	m, err := strconv.Atoi(ym[5:7])
	if err != nil || m < 1 || m > 12 {
		return ym
	}
	return months[m-1] + " " + ym[2:4]
}
