package handlers

import (
	"net/http"

	"finance/internal/auth"
	"finance/internal/views/components/ui"
	"finance/internal/views/pages"
)

func (h *Handlers) Dashboard(w http.ResponseWriter, r *http.Request) {
	var demo *ui.ChartData
	if !h.Cfg.IsProd() {
		d := demoCharts()["bar"]
		demo = &d
	}
	h.render(w, r, http.StatusOK, pages.Dashboard(auth.UserFrom(r.Context()).Username, demo))
}

// DevUI is the component showcase; the route is registered only in development.
func (h *Handlers) DevUI(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, http.StatusOK, pages.DevUI(demoCharts()))
}

// demoCharts: fixed test data for dev pages (values in UAH, display-only).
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
