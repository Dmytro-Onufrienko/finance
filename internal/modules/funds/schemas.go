package funds

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/money"
	"finance/internal/modules/common/web"
)

// Form field names (the HTML name attributes). The forms are separate, so
// they share names like "date".
const (
	fieldDate         = "date"
	fieldAmount       = "amount"
	fieldPrice        = "price"
	fieldNote         = "note"
	fieldNAV          = "nav"
	fieldBuyPrice     = "buy_price"
	fieldPeriod       = "period"
	fieldGross        = "gross"
	fieldNet          = "net"
	fieldCertificates = "certificates"
	fieldCash         = "cash"
	fieldAutoReinvest = "auto_reinvest"
	fieldRunID        = "run_id"
)

const (
	maxNoteLength = 500
	// Sanity limits: a certificate above 1000 ₴ or a monthly dividend above
	// 10 ₴ per certificate is a typo, not Inzhur.
	maxCertificatePrice money.PriceE4 = 10_000_000
	maxDividend         money.PriceE4 = 100_000
)

func formValue(r *http.Request, name string) string { return strings.TrimSpace(r.PostFormValue(name)) }

// --- deposit ---

// DepositForm is money spent on certificates. The price may be left empty:
// then the fund's purchase price of that day is used.
type DepositForm struct {
	Date   string
	Amount string
	Price  string
	Note   string
}

func NewDepositForm(today string) DepositForm { return DepositForm{Date: today} }

// DepositFormOf fills the form for editing. A price that came from the site
// stays empty, so a new date takes that day's price.
func DepositFormOf(deposit Deposit) DepositForm {
	form := DepositForm{Date: deposit.Date, Amount: deposit.Amount.InputValue(), Note: deposit.Note}
	if deposit.PriceSource == SourceManual {
		form.Price = deposit.Price.InputValue()
	}
	return form
}

func ReadDepositForm(r *http.Request) DepositForm {
	return DepositForm{Date: formValue(r, fieldDate), Amount: formValue(r, fieldAmount), Price: formValue(r, fieldPrice), Note: formValue(r, fieldNote)}
}

// priceLookup finds the fund's price of exactly that day (Repository.PriceOn).
type priceLookup func(date string) (Price, bool)

func (form DepositForm) Validate(today string, priceOn priceLookup) (Deposit, web.FieldErrors) {
	errors := web.FieldErrors{}
	deposit := Deposit{Date: form.Date, Note: form.Note}
	dateValid := checkPastDate(errors, fieldDate, form.Date, today)
	if amount, err := money.Parse(form.Amount); err != nil || amount == 0 {
		errors[fieldAmount] = "Вкажіть суму, напр. 1530"
	} else {
		deposit.Amount = amount
	}
	switch {
	case form.Price != "":
		if price, err := money.ParsePriceE4(form.Price); err != nil || price == 0 || price > maxCertificatePrice {
			errors[fieldPrice] = "Ціна одного сертифіката, напр. 11,62"
		} else {
			deposit.Price, deposit.PriceSource = price, SourceManual
		}
	case dateValid:
		if price, found := priceOn(form.Date); found {
			deposit.Price, deposit.PriceSource = price.BuyPrice, SourceAuto
		} else {
			errors[fieldPrice] = "На " + dates.Format(form.Date) + " ціни з сайту немає — введіть ціну купівлі з кабінету Інжур"
		}
	}
	checkNote(errors, form.Note)
	return deposit, errors
}

// --- manual price ---

// PriceForm enters or corrects the price of a day.
type PriceForm struct {
	Date     string
	NAV      string
	BuyPrice string
}

func ReadPriceForm(r *http.Request) PriceForm {
	return PriceForm{Date: formValue(r, fieldDate), NAV: formValue(r, fieldNAV), BuyPrice: formValue(r, fieldBuyPrice)}
}

func (form PriceForm) Validate(today string) (Price, web.FieldErrors) {
	errors := web.FieldErrors{}
	price := Price{Date: form.Date, Source: SourceManual}
	checkPastDate(errors, fieldDate, form.Date, today)
	price.NAV = parseCertificatePrice(errors, fieldNAV, form.NAV)
	price.BuyPrice = parseCertificatePrice(errors, fieldBuyPrice, form.BuyPrice)
	if price.NAV > 0 && price.BuyPrice > 0 && price.BuyPrice < price.NAV {
		errors[fieldBuyPrice] = "Ціна купівлі не буває нижчою за ВЧА"
	}
	return price, errors
}

func parseCertificatePrice(errors web.FieldErrors, field, input string) money.PriceE4 {
	price, err := money.ParsePriceE4(input)
	if err != nil || price == 0 || price > maxCertificatePrice {
		errors[field] = "Ціна одного сертифіката, напр. 11,5866"
		return 0
	}
	return price
}

// --- manual dividend ---

// DividendForm enters or corrects a month's dividend per certificate.
type DividendForm struct {
	Period string // "2026-08" (input type="month")
	Gross  string
	Net    string
}

func ReadDividendForm(r *http.Request) DividendForm {
	return DividendForm{Period: formValue(r, fieldPeriod), Gross: formValue(r, fieldGross), Net: formValue(r, fieldNet)}
}

func (form DividendForm) Validate(today string) (Dividend, web.FieldErrors) {
	errors := web.FieldErrors{}
	dividend := Dividend{Period: form.Period, Source: SourceManual}
	if !dates.Valid(form.Period+"-01") || form.Period >= today[:7] {
		errors[fieldPeriod] = "Місяць, що вже минув"
	}
	if gross, err := money.ParsePriceE4(form.Gross); err != nil || gross == 0 || gross > maxDividend {
		errors[fieldGross] = "Дивіденд на 1 сертифікат до податків, напр. 0,0930"
	} else {
		dividend.GrossPerCertificate = gross
	}
	if form.Net != "" {
		net, err := money.ParsePriceE4(form.Net)
		switch {
		case err != nil || net == 0:
			errors[fieldNet] = "Напр. 0,0800 або порожньо"
		case dividend.GrossPerCertificate > 0 && net >= dividend.GrossPerCertificate:
			errors[fieldNet] = "Після податків менше, ніж до"
		default:
			dividend.NetPerCertificate = net
		}
	}
	return dividend, errors
}

// --- reconciliation ---

// ReconciliationForm: the numbers from the Inzhur cabinet on a date.
type ReconciliationForm struct {
	Date         string
	Certificates string
	Cash         string
	Note         string
}

func NewReconciliationForm(today string) ReconciliationForm { return ReconciliationForm{Date: today} }

func ReadReconciliationForm(r *http.Request) ReconciliationForm {
	return ReconciliationForm{
		Date: formValue(r, fieldDate), Certificates: formValue(r, fieldCertificates),
		Cash: formValue(r, fieldCash), Note: formValue(r, fieldNote),
	}
}

func (form ReconciliationForm) Validate(today string) (Reconciliation, web.FieldErrors) {
	errors := web.FieldErrors{}
	reconciliation := Reconciliation{Date: form.Date, Note: form.Note}
	checkPastDate(errors, fieldDate, form.Date, today)
	if certificates, err := strconv.ParseInt(form.Certificates, 10, 64); err != nil || certificates < 0 || certificates > 1e9 {
		errors[fieldCertificates] = "Ціле число сертифікатів з кабінету"
	} else {
		reconciliation.Certificates = certificates
	}
	if form.Cash != "" {
		if cash, err := money.Parse(form.Cash); err != nil {
			errors[fieldCash] = "Сума, напр. 7,78, або порожньо"
		} else {
			reconciliation.Cash, reconciliation.HasCash = cash, true
		}
	}
	checkNote(errors, form.Note)
	return reconciliation, errors
}

// --- shared checks ---

// checkPastDate: a valid date, not in the future.
func checkPastDate(errors web.FieldErrors, field, date, today string) bool {
	switch {
	case !dates.Valid(date):
		errors[field] = "Вкажіть дату"
	case date > today:
		errors[field] = "Дата не може бути в майбутньому"
	default:
		return true
	}
	return false
}

func checkNote(errors web.FieldErrors, note string) {
	if utf8.RuneCountInString(note) > maxNoteLength {
		errors[fieldNote] = "Не більше 500 символів"
	}
}
