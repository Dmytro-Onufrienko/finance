package bonds

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"finance/internal/modules/common/money"
)

// NBUSecuritiesURL is the NBU open-data list of every government bond in its
// depository, with full payment schedules. No authentication.
const NBUSecuritiesURL = "https://bank.gov.ua/depo_securities?json"

// nbuSecurity is one entry of the NBU response (field names are the NBU's).
type nbuSecurity struct {
	ISIN             string      `json:"cpcode"`
	Nominal          json.Number `json:"nominal"`
	AuctionRate      json.Number `json:"auk_proc"`
	MaturityDate     string      `json:"pgs_date"`
	IssueDate        string      `json:"razm_date"`
	Kind             string      `json:"cpdescr"`
	CouponPeriodDays int         `json:"pay_period"`
	Currency         string      `json:"val_code"`
	Payments         []struct {
		Date   string      `json:"pay_date"`
		Kind   string      `json:"pay_type"` // "1" coupon, "2" redemption
		Amount json.Number `json:"pay_val"`
	} `json:"payments"`
}

var nbuPaymentKinds = map[string]PaymentKind{"1": PaymentCoupon, "2": PaymentRedemption}

// FetchFromNBU downloads the NBU list and returns hryvnia bonds only.
func FetchFromNBU(ctx context.Context, url string) ([]Bond, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close() //nolint:errcheck // read-only
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nbu: %s", response.Status)
	}
	return ParseNBUResponse(io.LimitReader(response.Body, 50<<20))
}

// ParseNBUResponse decodes the NBU JSON. Amounts and rates are read as exact
// decimals, never through float.
func ParseNBUResponse(body io.Reader) ([]Bond, error) {
	decoder := json.NewDecoder(body)
	decoder.UseNumber()
	var securities []nbuSecurity
	if err := decoder.Decode(&securities); err != nil {
		return nil, fmt.Errorf("nbu: decode: %w", err)
	}
	var bonds []Bond
	for _, security := range securities {
		if security.Currency != "UAH" {
			continue
		}
		bond, err := security.toBond()
		if err != nil {
			return nil, fmt.Errorf("nbu: %s: %w", security.ISIN, err)
		}
		bonds = append(bonds, bond)
	}
	return bonds, nil
}

func (s nbuSecurity) toBond() (Bond, error) {
	nominal, err := parseNBUNumber(s.Nominal)
	if err != nil {
		return Bond{}, err
	}
	auctionRate, err := parseNBUNumber(s.AuctionRate)
	if err != nil {
		return Bond{}, err
	}
	bond := Bond{
		ISIN: s.ISIN, Nominal: money.Kopecks(nominal), AuctionRate: money.BasisPoints(auctionRate), Kind: s.Kind,
		IssueDate: s.IssueDate, MaturityDate: s.MaturityDate, CouponPeriodDays: s.CouponPeriodDays,
	}
	for _, payment := range s.Payments {
		kind, known := nbuPaymentKinds[payment.Kind]
		if !known {
			continue // unknown payment kind: skip rather than miscount
		}
		amount, err := parseNBUNumber(payment.Amount)
		if err != nil {
			return Bond{}, err
		}
		bond.Payments = append(bond.Payments, Payment{Date: payment.Date, Kind: kind, AmountPerBond: money.Kopecks(amount)})
	}
	slices.SortFunc(bond.Payments, func(a, b Payment) int {
		return strings.Compare(a.Date+string(a.Kind), b.Date+string(b.Kind))
	})
	return bond, nil
}

// parseNBUNumber reads an NBU decimal like "62.5" or "4.170" as hundredths
// (kopecks or basis points): 6250, 417.
func parseNBUNumber(number json.Number) (int64, error) {
	text := number.String()
	whole, fraction, _ := strings.Cut(text, ".")
	if len(fraction) > 2 {
		if strings.Trim(fraction[2:], "0") != "" {
			return 0, fmt.Errorf("more than 2 decimals: %s", text)
		}
		fraction = fraction[:2]
	}
	fraction += strings.Repeat("0", 2-len(fraction))
	value, err := strconv.ParseInt(whole+fraction, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad number %q", text)
	}
	return value, nil
}
