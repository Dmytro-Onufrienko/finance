package money

import "testing"

const nbsp = " "

func TestFormat(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{Kopecks(2060300).Format(), "20" + nbsp + "603" + nbsp + "₴"},
		{Kopecks(1293750).Format(), "12" + nbsp + "937,50" + nbsp + "₴"},
		{Kopecks(5).Format(), "0,05" + nbsp + "₴"},
		{Kopecks(-320000).Format(), "−3" + nbsp + "200" + nbsp + "₴"},
		{Kopecks(1293750).FormatRounded(), "12" + nbsp + "938" + nbsp + "₴"},
		{Kopecks(-1293750).FormatRounded(), "−12" + nbsp + "938" + nbsp + "₴"},
		{Kopecks(463100).FormatSigned(), "+4" + nbsp + "631" + nbsp + "₴"},
		{Kopecks(600).FormatExact(), "6,00" + nbsp + "₴"},
		{Kopecks(-600000).FormatExact(), "−6" + nbsp + "000,00" + nbsp + "₴"},
		{Kopecks(100000).FormatSignedExact(), "+1" + nbsp + "000,00" + nbsp + "₴"},
		{Kopecks(103050).InputValue(), "1030,50"},
		{BasisPoints(1675).Format(), "16,75%"},
		{BasisPoints(1650).InputValue(), "16,50"},
		{FormatRatio(0.1621), "16,21%"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestParse(t *testing.T) {
	for input, want := range map[string]Kopecks{
		"1030": 103000, "1 030,50": 103050, "1030.5": 103050, "0,05": 5, ",5": 50, "1 090": 109000, " 12 ₴ ": 1200, "0": 0,
	} {
		if got, err := Parse(input); err != nil || got != want {
			t.Errorf("%q → %d, %v; want %d", input, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "1,234", "-5", "1.2.3", "1e3", "+1"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
	if rate, err := ParseBasisPoints("16,5"); err != nil || rate != 1650 {
		t.Errorf("rate %d %v", rate, err)
	}
	if _, err := ParseBasisPoints("101"); err == nil {
		t.Error("rate above 100% accepted")
	}
}

func TestPercent(t *testing.T) {
	// 9.30 ₴ × 18% = 1.674 → 1.67; 9.30 × 5% = 0.465 → 0.47 (half up)
	if Kopecks(930).Percent(1800) != 167 || Kopecks(930).Percent(500) != 47 {
		t.Fatal("percent rounding")
	}
}

func TestPriceE4(t *testing.T) {
	for input, want := range map[string]PriceE4{
		"11,5866": 115866, "11.62": 116200, "від 11,66 ₴": 116600, "11": 110000, "0,0930": 930,
	} {
		if got, err := ParsePriceE4(input); err != nil || got != want {
			t.Errorf("%q → %d, %v; want %d", input, got, err, want)
		}
	}
	for _, bad := range []string{"", "11,58661", "-1", "abc"} {
		if _, err := ParsePriceE4(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
	for price, want := range map[PriceE4]string{115866: "11,5866", 116200: "11,62", 116000: "11,60", 930: "0,093", 116555: "11,6555", 116550: "11,655"} {
		if got := price.InputValue(); got != want {
			t.Errorf("%d → %q, want %q", price, got, want)
		}
	}
}
