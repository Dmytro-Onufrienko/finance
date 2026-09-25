package dates

import "testing"

func TestDates(t *testing.T) {
	if Format("2026-06-24") != "24.06.2026" || MonthLabel("2026-10") != "жов 26" {
		t.Fatal("format")
	}
	if !Valid("2026-02-28") || Valid("2026-02-30") || Valid("24.06.2026") {
		t.Fatal("valid")
	}
	if DaysBetween("2026-05-12", "2028-05-12") != 731 {
		t.Fatal("days")
	}
}
