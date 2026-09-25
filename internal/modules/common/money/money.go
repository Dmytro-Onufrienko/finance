// Package money holds the two numeric types every asset module uses:
// Kopecks for amounts and BasisPoints for rates. Money is never a float —
// floats appear only in display-only chart values and yields (ratios).
package money

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Kopecks is an amount of money in kopecks: 100 = 1 ₴.
type Kopecks int64

// BasisPoints is a rate: 100 = 1%, 1600 = 16%.
type BasisPoints int64

const nonBreakingSpace = " " // keeps "12 937 ₴" on one line

// FromHryvnias converts whole hryvnias to kopecks.
func FromHryvnias(hryvnias int64) Kopecks { return Kopecks(hryvnias * 100) }

// Hryvnias is a display-only value for charts.
func (k Kopecks) Hryvnias() float64 { return float64(k) / 100 }

// Format: "12 937,50 ₴"; kopecks are shown only when non-zero.
func (k Kopecks) Format() string {
	sign, amount := "", k
	if amount < 0 {
		sign, amount = "−", -amount
	}
	text := sign + groupThousands(int64(amount/100))
	if rest := amount % 100; rest != 0 {
		text += fmt.Sprintf(",%02d", rest)
	}
	return text + nonBreakingSpace + "₴"
}

// FormatExact always shows kopecks: "6,00 ₴" (bank-statement style).
func (k Kopecks) FormatExact() string {
	if k%100 != 0 {
		return k.Format()
	}
	return strings.TrimSuffix(k.Format(), nonBreakingSpace+"₴") + ",00" + nonBreakingSpace + "₴"
}

// FormatRounded rounds to whole hryvnias: "12 938 ₴" (summary cards).
func (k Kopecks) FormatRounded() string {
	if k < 0 {
		return (-(-k).roundToHryvnia()).Format()
	}
	return k.roundToHryvnia().Format()
}

// FormatSigned is FormatRounded with an explicit "+" for gains.
func (k Kopecks) FormatSigned() string {
	if k > 0 {
		return "+" + k.FormatRounded()
	}
	return k.FormatRounded()
}

// FormatSignedExact: "+1 000,00 ₴" / "−17,29 ₴" (statement lines).
func (k Kopecks) FormatSignedExact() string {
	if k > 0 {
		return "+" + k.FormatExact()
	}
	return k.FormatExact()
}

// InputValue formats for a form field: "1030" or "1030,50".
func (k Kopecks) InputValue() string {
	if k%100 == 0 {
		return strconv.FormatInt(int64(k/100), 10)
	}
	return fmt.Sprintf("%d,%02d", k/100, k%100)
}

// Percent returns rate of the amount, rounded half up to the kopeck.
func (k Kopecks) Percent(rate BasisPoints) Kopecks {
	return Kopecks(RoundHalfUp(big.NewRat(int64(k)*int64(rate), 10000)))
}

func (k Kopecks) roundToHryvnia() Kopecks { return (k + 50) / 100 * 100 }

// RoundHalfUp rounds an exact non-negative amount (in kopecks) to whole kopecks.
func RoundHalfUp(exact *big.Rat) int64 {
	numerator := new(big.Int).Mul(exact.Num(), big.NewInt(2))
	numerator.Add(numerator, exact.Denom())
	denominator := new(big.Int).Mul(exact.Denom(), big.NewInt(2))
	return new(big.Int).Div(numerator, denominator).Int64() // floor division for positive values
}

var ErrInvalidAmount = errors.New("invalid amount")

// Parse reads user input like "1 030,50", "1030.5" or "1030 ₴" exactly (no
// float). Negative numbers and more than two decimals are rejected.
func Parse(input string) (Kopecks, error) {
	hundredths, err := parseHundredths(input)
	return Kopecks(hundredths), err
}

// ParseBasisPoints reads a percentage like "16" or "15,5" (at most 100%).
func ParseBasisPoints(input string) (BasisPoints, error) {
	hundredths, err := parseHundredths(input)
	if err != nil || hundredths > 10000 {
		return 0, ErrInvalidAmount
	}
	return BasisPoints(hundredths), nil
}

// Format: 1675 → "16,75%".
func (b BasisPoints) Format() string { return FormatRatio(float64(b) / 10000) }

// InputValue formats for a form field: "16" or "16,5".
func (b BasisPoints) InputValue() string { return Kopecks(b).InputValue() }

// FormatRatio formats a ratio as a percentage: 0.1621 → "16,21%" (yields).
func FormatRatio(ratio float64) string {
	return strings.Replace(strconv.FormatFloat(ratio*100, 'f', 2, 64), ".", ",", 1) + "%"
}

// parseHundredths: "1 030,50" → 103050.
func parseHundredths(input string) (int64, error) {
	cleaned := strings.NewReplacer(" ", "", nonBreakingSpace, "", " ", "", "₴", "", ",", ".").Replace(strings.TrimSpace(input))
	whole, fraction, hasFraction := strings.Cut(cleaned, ".")
	if (whole == "" && !hasFraction) || strings.HasPrefix(cleaned, "-") || strings.HasPrefix(cleaned, "+") || len(fraction) > 2 {
		return 0, ErrInvalidAmount
	}
	if whole == "" {
		whole = "0"
	}
	fraction += strings.Repeat("0", 2-len(fraction))
	for _, r := range whole + fraction {
		if r < '0' || r > '9' {
			return 0, ErrInvalidAmount
		}
	}
	value, err := strconv.ParseInt(whole+fraction, 10, 64)
	if err != nil || value > 1e12 {
		return 0, ErrInvalidAmount
	}
	return value, nil
}

func groupThousands(n int64) string {
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteString(nonBreakingSpace)
		}
		b.WriteRune(r)
	}
	return b.String()
}
