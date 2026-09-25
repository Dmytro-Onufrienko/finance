package bonds

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"finance/internal/modules/common/banks"
	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/money"
	"finance/internal/modules/common/web"
)

// PurchaseForm is the raw purchase form, kept as typed so it can be shown
// again with error messages.
type PurchaseForm struct {
	ISIN         string
	Bank         string
	Quantity     string
	PricePerBond string
	Fee          string
	PurchaseDate string
	Funding      string
	Shared       bool
	Note         string
}

// Form field names (the HTML name attributes).
const (
	fieldISIN         = "isin"
	fieldBank         = "bank"
	fieldQuantity     = "quantity"
	fieldPricePerBond = "price"
	fieldFee          = "fee"
	fieldPurchaseDate = "purchase_date"
	fieldFunding      = "funding"
	fieldShared       = "shared"
	fieldNote         = "note"
)

const maxNoteLength = 500

// NewPurchaseForm has the defaults: one bond, bought today, with new money.
func NewPurchaseForm(today string, shared bool) PurchaseForm {
	return PurchaseForm{Quantity: "1", PurchaseDate: today, Funding: string(FundingNewSavings), Shared: shared}
}

// PurchaseFormOf fills the form with a saved purchase, for editing.
func PurchaseFormOf(purchase Purchase) PurchaseForm {
	form := PurchaseForm{
		ISIN: purchase.Bond.ISIN, Bank: purchase.Bank, Quantity: strconv.FormatInt(purchase.Quantity, 10),
		PricePerBond: purchase.PricePerBond.InputValue(), PurchaseDate: purchase.PurchaseDate,
		Funding: string(purchase.Funding), Shared: purchase.GroupID != 0, Note: purchase.Note,
	}
	if purchase.Fee != 0 {
		form.Fee = purchase.Fee.InputValue()
	}
	return form
}

// ReadPurchaseForm takes the submitted values.
func ReadPurchaseForm(r *http.Request) PurchaseForm {
	value := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	return PurchaseForm{
		ISIN: value(fieldISIN), Bank: value(fieldBank), Quantity: value(fieldQuantity),
		PricePerBond: value(fieldPricePerBond), Fee: value(fieldFee), PurchaseDate: value(fieldPurchaseDate),
		Funding: value(fieldFunding), Shared: value(fieldShared) != "", Note: value(fieldNote),
	}
}

// bondLookup finds a bond by ISIN (Repository.FindBondByISIN).
type bondLookup func(ctx context.Context, isin string) (Bond, error)

// Validate checks the form and converts it; errors are keyed by field name.
func (form PurchaseForm) Validate(ctx context.Context, findBond bondLookup, today string) (PurchaseInput, web.FieldErrors) {
	errors := web.FieldErrors{}
	input := PurchaseInput{
		ISIN: form.ISIN, Bank: form.Bank, PurchaseDate: form.PurchaseDate,
		Funding: FundingSource(form.Funding), Shared: form.Shared, Note: form.Note,
	}

	var bond Bond
	if form.ISIN == "" {
		errors[fieldISIN] = "Оберіть облігацію"
	} else if found, err := findBond(ctx, form.ISIN); err != nil {
		errors[fieldISIN] = "Такої ОВДП немає в переліку НБУ"
	} else {
		bond = found
	}

	if !slices.Contains(banks.BondSellers, form.Bank) {
		errors[fieldBank] = "Оберіть банк або брокера зі списку"
	}

	if quantity, err := strconv.ParseInt(form.Quantity, 10, 64); err != nil || quantity < 1 || quantity > 1_000_000 {
		errors[fieldQuantity] = "Ціле число від 1"
	} else {
		input.Quantity = quantity
	}

	if price, err := money.Parse(form.PricePerBond); err != nil || price == 0 {
		errors[fieldPricePerBond] = "Вкажіть ціну, напр. 1030,50"
	} else {
		input.PricePerBond = price
	}

	if form.Fee != "" {
		if fee, err := money.Parse(form.Fee); err != nil {
			errors[fieldFee] = "Невірна сума"
		} else {
			input.Fee = fee
		}
	}

	switch {
	case !dates.Valid(form.PurchaseDate):
		errors[fieldPurchaseDate] = "Вкажіть дату"
	case form.PurchaseDate > today:
		errors[fieldPurchaseDate] = "Дата не може бути в майбутньому"
	case bond.MaturityDate != "" && form.PurchaseDate >= bond.MaturityDate:
		errors[fieldPurchaseDate] = "Облігацію вже погашено на цю дату"
	}

	if input.Funding != FundingNewSavings && input.Funding != FundingReinvestedPayouts {
		errors[fieldFunding] = "Оберіть джерело коштів"
	}

	if utf8.RuneCountInString(form.Note) > maxNoteLength {
		errors[fieldNote] = "Не більше 500 символів"
	}
	return input, errors
}
