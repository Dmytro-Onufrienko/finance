// Package devui is the component showcase at /dev/ui (development only).
package devui

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"finance/internal/modules/common/app"
	"finance/internal/modules/common/ui"
)

// Register adds GET /dev/ui; call it only in development.
func Register(router chi.Router, deps app.Deps) {
	router.Get("/dev/ui", func(w http.ResponseWriter, r *http.Request) {
		deps.Render(w, r, http.StatusOK, ShowcasePage(demoCharts()))
	})
}

// demoCharts: fixed sample data (values in UAH, display-only).
func demoCharts() map[string]ui.ChartData {
	months := []string{"Січ", "Лют", "Бер", "Кві", "Тра", "Чер"}
	return map[string]ui.ChartData{
		"bar": {Labels: months, Unit: "₴", Series: []ui.ChartSeries{
			{Name: "Купони", Values: []float64{1200, 950, 1800, 1100, 2100, 1650}},
			{Name: "Погашення", Values: []float64{0, 5000, 0, 0, 10000, 0}},
		}},
		"line": {Labels: months, Unit: "₴", Series: []ui.ChartSeries{
			{Name: "Вартість портфеля", Values: []float64{120000, 124500, 123900, 129300, 131000, 134250}},
		}},
		"pie": {Labels: []string{"ОВДП", "Акції", "Депозити"}, Unit: "₴", Series: []ui.ChartSeries{
			{Name: "Структура", Values: []float64{85000, 32000, 17250}},
		}},
	}
}
