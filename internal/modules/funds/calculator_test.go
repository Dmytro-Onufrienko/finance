package funds

import (
	"slices"
	"testing"

	"finance/internal/modules/common/money"
)

var reit = Fund{ID: 1, Code: "inzhur_reit", Name: "Inzhur REIT", HasDividends: true, DividendDay: 10, DividendTaxRate: 1400}

const today = "2026-09-26"

// 1530 ₴ at 11,62 ₴ on 2026-07-01: 131 certificates, 7,78 ₴ left.
func firstDeposit() Deposit {
	return Deposit{ID: 1, Date: "2026-07-01", Amount: 153000, Price: 116200, PriceSource: SourceManual}
}

func reitPrices() []Price {
	return []Price{
		{Date: "2026-09-25", BuyPrice: 116555, NAV: 116264},
		{Date: "2026-08-10", BuyPrice: 116300, NAV: 116000},
		{Date: "2026-09-10", BuyPrice: 116500, NAV: 116200},
	}
}

// 0,0930 ₴ per certificate for July and August 2026, gross only.
func reitDividends() []Dividend {
	return []Dividend{
		{Period: "2026-07", PayoutDate: "2026-08-10", GrossPerCertificate: 930},
		{Period: "2026-08", PayoutDate: "2026-09-10", GrossPerCertificate: 930, NetPerCertificate: 800},
	}
}

func TestDepositBuysWholeCertificates(t *testing.T) {
	calculation := Calculate(Holding{Fund: reit, Deposits: []Deposit{firstDeposit()}}, "2026-07-01")
	if calculation.Certificates != 131 || calculation.Cash != 778 || calculation.Invested != 153000 {
		t.Fatalf("certificates %d, cash %d, invested %d", calculation.Certificates, calculation.Cash, calculation.Invested)
	}
	// No fund price yet: valued at the purchase price, with a warning.
	if v := calculation.Valuation; v == nil || v.IsNAV || !v.IsStale || calculation.Value != 153000 {
		t.Fatalf("valuation %+v, value %d", v, calculation.Value)
	}
}

func TestAverageBuyPrice(t *testing.T) {
	growthFund := Fund{Code: "inzhur_miltech", DividendTaxRate: 1400}
	calculation := Calculate(Holding{Fund: growthFund, Deposits: []Deposit{
		{Date: "2026-02-01", Amount: 100000, Price: 125000}, // 80 at 12,50
		{Date: "2026-01-01", Amount: 100000, Price: 100000}, // 100 at 10,00
	}}, today)
	// (100 × 10 + 80 × 12,5) / 180 = 11,1111
	if calculation.Certificates != 180 || calculation.AverageBuyPrice != 111111 {
		t.Fatalf("certificates %d, average %d", calculation.Certificates, calculation.AverageBuyPrice)
	}
	if len(calculation.MissingDividends) != 0 || calculation.NextDividend != nil {
		t.Fatal("a fund without dividends expects none")
	}
}

func TestDividendsPaidToCard(t *testing.T) {
	calculation := Calculate(Holding{Fund: reit, Deposits: []Deposit{firstDeposit()}, Prices: reitPrices(), Dividends: reitDividends()}, today)
	// July: 131 × 0,0930 = 12,183 → 12,18 gross (down); tax 14% = 1,7052 → 1,71 (half up); net 10,47.
	july := calculation.Dividends[0]
	if july.CertificatesAtRecord != 131 || july.Gross != 1218 || july.Tax != 171 || july.Net != 1047 || july.Reinvested {
		t.Fatalf("july %+v", july)
	}
	if len(calculation.Dividends) != 2 || calculation.PaidToCard != 2094 || calculation.DividendsNet != 2094 {
		t.Fatalf("paid %d, net %d, %d dividends", calculation.PaidToCard, calculation.DividendsNet, len(calculation.Dividends))
	}
	// Value: 131 × 11,6264 = 1523,0584 → 1523,06, + 7,78 cash.
	if calculation.Certificates != 131 || calculation.Cash != 778 || calculation.Value != 153084 {
		t.Fatalf("certificates %d, cash %d, value %d", calculation.Certificates, calculation.Cash, calculation.Value)
	}
	// Profit = 1530,84 + 20,94 − 1530 = 21,78, of which 20,94 dividends and 0,84 price.
	if calculation.Profit != 2178 || calculation.PriceGain != 84 || !calculation.HasYield {
		t.Fatalf("profit %d, price gain %d, yield %v", calculation.Profit, calculation.PriceGain, calculation.HasYield)
	}
	if v := calculation.Valuation; !v.IsNAV || v.IsStale || v.Date != "2026-09-25" {
		t.Fatalf("valuation %+v", v)
	}
}

func TestDividendsReinvested(t *testing.T) {
	calculation := Calculate(Holding{
		Fund: reit, Settings: Settings{AutoReinvest: true},
		Deposits: []Deposit{firstDeposit()}, Prices: reitPrices(), Dividends: reitDividends(),
	}, today)
	// July: cash 7,78 + 10,47 = 18,25 → 1 at ВЧА 11,60, 6,65 left.
	// August: 132 on record: 12,2760 → 12,27 gross, tax 1,72, net 10,55;
	// cash 6,65 + 10,55 = 17,20 → 1 at 11,62, 5,58 left.
	august := calculation.Dividends[1]
	if august.CertificatesAtRecord != 132 || august.Net != 1055 || !august.Reinvested {
		t.Fatalf("august %+v", august)
	}
	if calculation.Certificates != 133 || calculation.Cash != 558 || calculation.PaidToCard != 0 || calculation.DividendsNet != 2102 {
		t.Fatalf("certificates %d, cash %d, paid %d, net %d", calculation.Certificates, calculation.Cash, calculation.PaidToCard, calculation.DividendsNet)
	}
	reinvest := calculation.Events[1]
	if reinvest.Kind != EventReinvest || reinvest.Price != 116000 || reinvest.Certificates != 1 || reinvest.CashAfter != 665 {
		t.Fatalf("reinvest event %+v", reinvest)
	}
	// 133 × 11,6264 = 1546,3112 → 1546,31, + 5,58; profit 21,89 = 21,02 dividends + 0,87 price.
	if calculation.Value != 155189 || calculation.Profit != 2189 || calculation.PriceGain != 87 {
		t.Fatalf("value %d, profit %d, price gain %d", calculation.Value, calculation.Profit, calculation.PriceGain)
	}
	if len(calculation.ReinvestApproximated) != 0 {
		t.Fatalf("approximated %v", calculation.ReinvestApproximated)
	}
	// September: record on 30.09 (ahead), paid on Monday 12.10 (the 10th is a Saturday);
	// 133 × 0,0930 = 12,369 → 12,36, tax 1,73, net ~10,63.
	next := calculation.NextDividend
	if next == nil || next.Period != "2026-09" || next.PayoutDate != "2026-10-12" || next.Certificates != 133 || next.Net != 1063 || !next.IsEstimate {
		t.Fatalf("next %+v", next)
	}
}

func TestReinvestWithoutFundPriceIsApproximated(t *testing.T) {
	calculation := Calculate(Holding{
		Fund: reit, Settings: Settings{AutoReinvest: true},
		Deposits: []Deposit{firstDeposit()}, Dividends: reitDividends()[:1],
	}, today)
	// No ВЧА collected yet: the purchase price 11,62 stands in.
	if !slices.Equal(calculation.ReinvestApproximated, []string{"2026-07"}) || calculation.Events[1].Price != 116200 || calculation.Certificates != 132 {
		t.Fatalf("approximated %v, events %+v", calculation.ReinvestApproximated, calculation.Events)
	}
	if !slices.Equal(calculation.MissingDividends, []string{"2026-08"}) {
		t.Fatalf("missing %v", calculation.MissingDividends)
	}
}

func TestReconciliationResetsTheReplay(t *testing.T) {
	calculation := Calculate(Holding{
		Fund: reit, Deposits: []Deposit{firstDeposit()}, Prices: reitPrices(), Dividends: reitDividends()[:1],
		Reconciliations: []Reconciliation{{Date: "2026-07-15", Certificates: 130, Cash: 2000, HasCash: true}},
	}, today)
	correction := calculation.Events[1]
	if correction.Kind != EventReconciliation || correction.Certificates != -1 || correction.CashCorrection != 1222 {
		t.Fatalf("correction %+v", correction)
	}
	// July is paid on the 130 from the cabinet: 12,09 gross, 1,69 tax, 10,40 net.
	if july := calculation.Dividends[0]; july.CertificatesAtRecord != 130 || july.Net != 1040 {
		t.Fatalf("july %+v", july)
	}
	if calculation.Certificates != 130 || calculation.Cash != 2000 {
		t.Fatalf("certificates %d, cash %d", calculation.Certificates, calculation.Cash)
	}
}

func TestDepositAfterRecordDateMissesTheDividend(t *testing.T) {
	// August 2025 ends on a weekend: the record date is Friday the 29th.
	if RecordDate("2025-08") != "2025-08-29" || PayoutDate("2025-08", 10) != "2025-09-10" {
		t.Fatal(RecordDate("2025-08"), PayoutDate("2025-08", 10))
	}
	calculation := Calculate(Holding{Fund: reit, Deposits: []Deposit{
		{ID: 1, Date: "2025-08-29", Amount: 100000, Price: 100000}, // 100, on the record date: counts
		{ID: 2, Date: "2025-08-30", Amount: 50000, Price: 100000},  // 50, a day late
	}, Dividends: []Dividend{{Period: "2025-08", PayoutDate: "2025-09-10", GrossPerCertificate: 1000}}}, "2025-09-30")
	if len(calculation.Dividends) != 1 || calculation.Dividends[0].CertificatesAtRecord != 100 {
		t.Fatalf("dividends %+v", calculation.Dividends)
	}
}

func TestDeletingADepositRecalculates(t *testing.T) {
	second := Deposit{ID: 2, Date: "2026-07-20", Amount: 100000, Price: 116000}
	holding := Holding{Fund: reit, Deposits: []Deposit{firstDeposit(), second}, Prices: reitPrices(), Dividends: reitDividends()}
	both := Calculate(holding, today)
	holding.Deposits = holding.Deposits[:1]
	one := Calculate(holding, today)
	if both.Certificates != 131+86 || one.Certificates != 131 || one.Invested != 153000 || one.Dividends[0].CertificatesAtRecord != 131 {
		t.Fatalf("both %d, one %d / %d", both.Certificates, one.Certificates, one.Invested)
	}
}

func TestNothingToCalculate(t *testing.T) {
	empty := Calculate(Holding{Fund: reit}, today)
	if empty.Valuation != nil || empty.Value != 0 || empty.NextDividend != nil || empty.HasYield || empty.History != nil {
		t.Fatalf("%+v", empty)
	}
	// A dividend for a month before the first deposit belongs to nobody.
	early := Calculate(Holding{Fund: reit, Deposits: []Deposit{firstDeposit()}, Dividends: []Dividend{
		{Period: "2026-06", PayoutDate: "2026-07-10", GrossPerCertificate: 930},
	}}, today)
	if len(early.Dividends) != 0 || !slices.Equal(early.MissingDividends, []string{"2026-07", "2026-08"}) {
		t.Fatalf("dividends %+v, missing %v", early.Dividends, early.MissingDividends)
	}
}

func TestHistory(t *testing.T) {
	calculation := Calculate(Holding{Fund: reit, Deposits: []Deposit{firstDeposit()}, Prices: reitPrices(), Dividends: reitDividends()}, today)
	want := []ValuePoint{
		{Date: "2026-07-01", Invested: 153000, Value: 153000},         // at the purchase price
		{Date: "2026-08-10", Invested: 153000, Value: 131*1160 + 778}, // 131 × 11,60
		{Date: "2026-09-10", Invested: 153000, Value: 131*1162 + 778},
		{Date: "2026-09-25", Invested: 153000, Value: 153084},
	}
	if !slices.Equal(calculation.History, want) {
		t.Fatalf("history %+v", calculation.History)
	}
}

func TestCalendar(t *testing.T) {
	for period, want := range map[string][2]string{
		"2026-07": {"2026-07-31", "2026-08-10"},
		"2026-09": {"2026-09-30", "2026-10-12"}, // 10.10.2026 is a Saturday
		"2026-02": {"2026-02-27", "2026-03-10"}, // 28.02.2026 is a Saturday
	} {
		if got := [2]string{RecordDate(period), PayoutDate(period, 10)}; got != want {
			t.Errorf("%s: %v, want %v", period, got, want)
		}
	}
	if money.Kopecks(1218).Percent(1400) != 171 {
		t.Fatal("tax rounding")
	}
}
