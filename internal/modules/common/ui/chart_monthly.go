package ui

import (
	"time"

	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/money"
)

// MonthlyChart sums amounts per calendar month for the next months, one
// series per name — e.g. coupons and redemptions for the next 12 months.
type MonthlyChart struct {
	months      []string       // "2026-10", …
	monthIndex  map[string]int // "2026-10" → 0
	seriesNames []string
	sums        [][]money.Kopecks // [series][month]
}

// NewMonthlyChart starts at the month of now.
func NewMonthlyChart(now time.Time, monthCount int, seriesNames ...string) *MonthlyChart {
	firstDay := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	chart := &MonthlyChart{monthIndex: map[string]int{}, seriesNames: seriesNames}
	for i := range monthCount {
		month := firstDay.AddDate(0, i, 0).Format("2006-01")
		chart.months = append(chart.months, month)
		chart.monthIndex[month] = i
	}
	for range seriesNames {
		chart.sums = append(chart.sums, make([]money.Kopecks, monthCount))
	}
	return chart
}

// Add puts an amount dated "YYYY-MM-DD" into a series; dates outside the
// window are ignored.
func (c *MonthlyChart) Add(series int, date string, amount money.Kopecks) {
	if i, ok := c.monthIndex[date[:7]]; ok {
		c.sums[series][i] += amount
	}
}

// Data is the chart for ui.Chart, or nil when there is nothing to show.
func (c *MonthlyChart) Data() *ChartData {
	data := &ChartData{Unit: "₴"}
	for _, month := range c.months {
		data.Labels = append(data.Labels, dates.MonthLabel(month))
	}
	hasValues := false
	for i, name := range c.seriesNames {
		values := make([]float64, len(c.months))
		for j, amount := range c.sums[i] {
			values[j] = amount.Hryvnias()
			hasValues = hasValues || amount != 0
		}
		data.Series = append(data.Series, ChartSeries{Name: name, Values: values})
	}
	if !hasValues {
		return nil
	}
	return data
}
