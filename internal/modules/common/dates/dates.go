// Package dates formats calendar dates. Dates are stored and compared as
// "YYYY-MM-DD" strings (they sort correctly as text) and shown as "DD.MM.YYYY".
package dates

import (
	"strconv"
	"time"
)

// Layout of stored calendar dates.
const Layout = time.DateOnly

// Format: "2026-06-24" → "24.06.2026".
func Format(isoDate string) string {
	if len(isoDate) != len(Layout) {
		return isoDate
	}
	return isoDate[8:10] + "." + isoDate[5:7] + "." + isoDate[0:4]
}

var monthAbbreviations = [...]string{"січ", "лют", "бер", "кві", "тра", "чер", "лип", "сер", "вер", "жов", "лис", "гру"}

// MonthLabel: "2026-10" → "жов 26" (chart axis).
func MonthLabel(yearMonth string) string {
	month, err := strconv.Atoi(yearMonth[5:7])
	if err != nil || month < 1 || month > 12 {
		return yearMonth
	}
	return monthAbbreviations[month-1] + " " + yearMonth[2:4]
}

// Valid reports whether s is a "YYYY-MM-DD" date.
func Valid(s string) bool {
	_, err := time.Parse(Layout, s)
	return err == nil
}

// Parse returns the date at midnight UTC (zero time for invalid input).
func Parse(s string) time.Time {
	t, _ := time.Parse(Layout, s)
	return t
}

// DaysBetween: whole days from → to.
func DaysBetween(from, to string) int {
	return int(Parse(to).Sub(Parse(from)).Hours() / 24)
}
