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

// ParseMoney parses user input like "1 030,50", "1030.5" or "1030" into
// kopecks, exactly (no float). Empty input is an error.
func ParseMoney(s string) (int64, error) {
	s = strings.NewReplacer(" ", "", nbsp, "", " ", "", "₴", "", ",", ".").Replace(strings.TrimSpace(s))
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" && !hasFrac || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("невірна сума %q", s)
	}
	if len(frac) > 2 {
		return 0, fmt.Errorf("не більше 2 знаків після коми")
	}
	frac += strings.Repeat("0", 2-len(frac))
	if whole == "" {
		whole = "0"
	}
	for _, r := range whole + frac {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("невірна сума %q", s)
		}
	}
	v, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil || v > 1e12 {
		return 0, fmt.Errorf("невірна сума %q", s)
	}
	return v, nil
}

// MoneyInput formats kopecks for an input field: "1030" or "1030,50".
func MoneyInput(k int64) string {
	if k%100 == 0 {
		return strconv.FormatInt(k/100, 10)
	}
	return fmt.Sprintf("%d,%02d", k/100, k%100)
}

// MoneyFull always shows kopecks: "6,00 ₴" (bank-statement style).
func MoneyFull(k int64) string {
	if k%100 != 0 {
		return Money(k)
	}
	return strings.TrimSuffix(Money(k), nbsp+"₴") + ",00" + nbsp + "₴"
}
