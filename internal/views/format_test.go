package views

import "testing"

func TestFormat(t *testing.T) {
	const n = " "
	for _, tc := range []struct{ got, want string }{
		{Money(2060300), "20" + n + "603" + n + "₴"},
		{Money(1293750), "12" + n + "937,50" + n + "₴"},
		{Money(5), "0,05" + n + "₴"},
		{Money(-320000), "−3" + n + "200" + n + "₴"},
		{Money(123456789000), "1" + n + "234" + n + "567" + n + "890" + n + "₴"},
		{MoneyRound(1293750), "12" + n + "938" + n + "₴"},
		{MoneyRound(-1293750), "−12" + n + "938" + n + "₴"},
		{Signed(463100), "+4" + n + "631" + n + "₴"},
		{Signed(0), "0" + n + "₴"},
		{Percent(0.1621), "16,21%"},
		{PercentBP(1675), "16,75%"},
		{Date("2026-06-24"), "24.06.2026"},
		{MonthLabel("2026-10"), "жов 26"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestParseMoney(t *testing.T) {
	for in, want := range map[string]int64{
		"1030": 103000, "1 030,50": 103050, "1030.5": 103050, "0,05": 5, ",5": 50,
		"1 090": 109000, " 12 ₴ ": 1200, "0": 0,
	} {
		if got, err := ParseMoney(in); err != nil || got != want {
			t.Errorf("%q → %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "1,234", "-5", "1.2.3", "1e3", "+1"} {
		if _, err := ParseMoney(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
	if MoneyInput(103050) != "1030,50" || MoneyInput(103000) != "1030" {
		t.Error("MoneyInput")
	}
}

func TestMoneyFull(t *testing.T) {
	const n = " "
	if got := MoneyFull(600); got != "6,00"+n+"₴" {
		t.Fatal(got)
	}
	if got := MoneyFull(-600000); got != "−6"+n+"000,00"+n+"₴" {
		t.Fatal(got)
	}
	if got := MoneyFull(1729); got != "17,29"+n+"₴" {
		t.Fatal(got)
	}
}
