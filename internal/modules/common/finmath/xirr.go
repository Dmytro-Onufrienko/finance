// Package finmath holds financial math shared by asset types.
package finmath

import (
	"math"
	"time"
)

// Flow is money in (+) or out (−) on a "YYYY-MM-DD" date.
type Flow struct {
	Date   string
	Amount float64
}

// XIRR finds the annual rate r where Σ amount / (1+r)^(days/365) = 0, by
// bisection. A yield is a ratio, not money, so float64 is fine here.
func XIRR(fs []Flow) (float64, bool) {
	if len(fs) < 2 {
		return 0, false
	}
	t0, err := time.Parse(time.DateOnly, fs[0].Date)
	if err != nil {
		return 0, false
	}
	var pos, neg bool
	for _, f := range fs {
		t, err := time.Parse(time.DateOnly, f.Date)
		if err != nil {
			return 0, false
		}
		if t.Before(t0) {
			t0 = t
		}
		pos = pos || f.Amount > 0
		neg = neg || f.Amount < 0
	}
	if !pos || !neg {
		return 0, false
	}
	years := make([]float64, len(fs))
	for i, f := range fs {
		t, _ := time.Parse(time.DateOnly, f.Date)
		years[i] = t.Sub(t0).Hours() / 24 / 365
	}
	npv := func(r float64) float64 {
		var v float64
		for i, f := range fs {
			v += f.Amount / math.Pow(1+r, years[i])
		}
		return v
	}
	lo, hi := -0.99, 10.0
	if npv(lo)*npv(hi) > 0 {
		return 0, false
	}
	for range 200 {
		mid := (lo + hi) / 2
		if npv(lo)*npv(mid) <= 0 {
			hi = mid
		} else {
			lo = mid
		}
	}
	return (lo + hi) / 2, true
}
