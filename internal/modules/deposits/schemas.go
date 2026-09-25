package deposits

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"finance/internal/modules/common/banks"
	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/money"
	"finance/internal/modules/common/web"
)

func formValue(r *http.Request, name string) string { return strings.TrimSpace(r.PostFormValue(name)) }

// --- deposit form (create and edit) -------------------------------------------

// DepositForm is the raw deposit form, kept as typed so it can be shown again.
type DepositForm struct {
	Bank             string
	Name             string
	Rate             string
	OpenDate         string
	EndDate          string
	OpeningAmount    string
	InterestMode     string
	HasAutoTopUp     bool
	AutoTopUpAmount  string
	AutoTopUpDay     string
	IncomeTaxRate    string
	MilitaryLevyRate string
	Shared           bool
	Note             string
}

// Deposit form field names (the HTML name attributes).
const (
	fieldBank             = "bank"
	fieldName             = "name"
	fieldRate             = "rate"
	fieldOpenDate         = "open_date"
	fieldEndDate          = "end_date"
	fieldOpeningAmount    = "amount"
	fieldInterestMode     = "mode"
	fieldHasAutoTopUp     = "auto"
	fieldAutoTopUpAmount  = "auto_amount"
	fieldAutoTopUpDay     = "auto_day"
	fieldIncomeTaxRate    = "tax"
	fieldMilitaryLevyRate = "levy"
	fieldShared           = "shared"
	fieldNote             = "note"
)

// NewDepositForm has the defaults: opened today for a year, interest to the
// card, 18% income tax and 5% military levy.
func NewDepositForm(now time.Time, shared bool) DepositForm {
	return DepositForm{
		OpenDate: now.Format(dates.Layout), EndDate: now.AddDate(1, 0, 0).Format(dates.Layout),
		InterestMode: string(InterestPaidMonthly), AutoTopUpDay: "1", IncomeTaxRate: "18", MilitaryLevyRate: "5", Shared: shared,
	}
}

// DepositFormOf fills the edit form from a stored deposit.
func DepositFormOf(deposit Deposit) DepositForm {
	form := DepositForm{
		Bank: deposit.Bank, Name: deposit.Name, Rate: deposit.Rate.InputValue(),
		OpenDate: deposit.OpenDate, EndDate: deposit.EndDate, InterestMode: string(deposit.InterestMode),
		HasAutoTopUp: deposit.HasAutoTopUp(), AutoTopUpDay: "1",
		IncomeTaxRate: deposit.IncomeTaxRate.InputValue(), MilitaryLevyRate: deposit.MilitaryLevyRate.InputValue(),
		Shared: deposit.GroupID != 0, Note: deposit.Note,
	}
	if len(deposit.Operations) > 0 {
		form.OpeningAmount = deposit.Operations[0].Amount.InputValue()
	}
	if deposit.HasAutoTopUp() {
		form.AutoTopUpAmount, form.AutoTopUpDay = deposit.AutoTopUpAmount.InputValue(), strconv.Itoa(deposit.AutoTopUpDay)
	}
	return form
}

// ReadDepositForm takes the submitted values.
func ReadDepositForm(r *http.Request) DepositForm {
	return DepositForm{
		Bank: formValue(r, fieldBank), Name: formValue(r, fieldName), Rate: formValue(r, fieldRate),
		OpenDate: formValue(r, fieldOpenDate), EndDate: formValue(r, fieldEndDate), OpeningAmount: formValue(r, fieldOpeningAmount),
		InterestMode: formValue(r, fieldInterestMode), HasAutoTopUp: formValue(r, fieldHasAutoTopUp) != "",
		AutoTopUpAmount: formValue(r, fieldAutoTopUpAmount), AutoTopUpDay: formValue(r, fieldAutoTopUpDay),
		IncomeTaxRate: formValue(r, fieldIncomeTaxRate), MilitaryLevyRate: formValue(r, fieldMilitaryLevyRate),
		Shared: formValue(r, fieldShared) != "", Note: formValue(r, fieldNote),
	}
}

// Validate checks the form and converts it; errors are keyed by field name.
func (form DepositForm) Validate() (DepositInput, web.FieldErrors) {
	errors := web.FieldErrors{}
	input := DepositInput{
		Bank: form.Bank, Name: form.Name, OpenDate: form.OpenDate, EndDate: form.EndDate,
		InterestMode: InterestMode(form.InterestMode), Shared: form.Shared, Note: form.Note,
	}
	if !slices.Contains(banks.DepositBanks, form.Bank) {
		errors[fieldBank] = "Оберіть банк зі списку"
	}
	if utf8.RuneCountInString(form.Name) > 100 {
		errors[fieldName] = "Не більше 100 символів"
	}
	if rate, err := money.ParseBasisPoints(form.Rate); err != nil || rate == 0 {
		errors[fieldRate] = "Ставка у відсотках, напр. 16 або 15,5"
	} else {
		input.Rate = rate
	}
	if amount, err := money.Parse(form.OpeningAmount); err != nil || amount == 0 {
		errors[fieldOpeningAmount] = "Вкажіть суму"
	} else {
		input.OpeningAmount = amount
	}
	if !dates.Valid(form.OpenDate) {
		errors[fieldOpenDate] = "Вкажіть дату"
	}
	switch {
	case !dates.Valid(form.EndDate):
		errors[fieldEndDate] = "Вкажіть дату"
	case form.EndDate <= form.OpenDate:
		errors[fieldEndDate] = "Має бути пізніше дати відкриття"
	}
	switch input.InterestMode {
	case InterestPaidMonthly, InterestCapitalized, InterestAtEnd:
	default:
		errors[fieldInterestMode] = "Оберіть, як виплачуються проценти"
	}
	if form.HasAutoTopUp {
		if amount, err := money.Parse(form.AutoTopUpAmount); err != nil || amount == 0 {
			errors[fieldAutoTopUpAmount] = "Вкажіть суму автопоповнення"
		} else {
			input.AutoTopUpAmount = amount
		}
		if day, err := strconv.Atoi(form.AutoTopUpDay); err != nil || day < 1 || day > 31 {
			errors[fieldAutoTopUpDay] = "Число від 1 до 31"
		} else {
			input.AutoTopUpDay, input.AutoTopUpFrom = day, form.OpenDate
		}
	}
	if rate, err := money.ParseBasisPoints(form.IncomeTaxRate); err != nil {
		errors[fieldIncomeTaxRate] = "Відсоток, напр. 18"
	} else {
		input.IncomeTaxRate = rate
	}
	if rate, err := money.ParseBasisPoints(form.MilitaryLevyRate); err != nil {
		errors[fieldMilitaryLevyRate] = "Відсоток, напр. 5"
	} else {
		input.MilitaryLevyRate = rate
	}
	if utf8.RuneCountInString(form.Note) > 500 {
		errors[fieldNote] = "Не більше 500 символів"
	}
	return input, errors
}

// --- top-up / withdrawal --------------------------------------------------------

// OperationKind is the choice in the operation form.
type OperationKind string

const (
	OperationTopUp      OperationKind = "topup"
	OperationWithdrawal OperationKind = "withdraw"
)

// OperationForm adds a top-up or a withdrawal.
type OperationForm struct {
	Kind   string
	Date   string
	Amount string
}

// Operation form errors are keyed separately from the deposit form's.
const (
	fieldOperationDate   = "op_date"
	fieldOperationAmount = "op_amount"
)

func ReadOperationForm(r *http.Request) OperationForm {
	return OperationForm{Kind: formValue(r, "kind"), Date: formValue(r, "date"), Amount: formValue(r, "amount")}
}

// Validate returns the signed amount (negative for a withdrawal).
func (form OperationForm) Validate(deposit Deposit, today string) (money.Kopecks, web.FieldErrors) {
	errors := web.FieldErrors{}
	amount, err := money.Parse(form.Amount)
	if err != nil || amount == 0 {
		errors[fieldOperationAmount] = "Вкажіть суму"
	}
	switch {
	case !dates.Valid(form.Date):
		errors[fieldOperationDate] = "Вкажіть дату"
	case form.Date > today:
		errors[fieldOperationDate] = "Дата не може бути в майбутньому"
	case form.Date < deposit.OpenDate:
		errors[fieldOperationDate] = "Раніше дати відкриття (" + dates.Format(deposit.OpenDate) + "). Якщо депозит відкрили раніше — виправте дату в «Редагувати»"
	case form.Date > deposit.EndDate:
		errors[fieldOperationDate] = "Після закінчення строку депозиту (" + dates.Format(deposit.EndDate) + ")"
	}
	if OperationKind(form.Kind) == OperationWithdrawal {
		amount = -amount
	}
	return amount, errors
}

// --- early closing --------------------------------------------------------------

// EarlyClosingForm records closing before the end date with the amount received.
type EarlyClosingForm struct {
	Date   string
	Amount string
}

const (
	fieldClosingDate   = "close_date"
	fieldClosingAmount = "close_amount"
)

func ReadEarlyClosingForm(r *http.Request) EarlyClosingForm {
	return EarlyClosingForm{Date: formValue(r, "date"), Amount: formValue(r, "amount")}
}

func (form EarlyClosingForm) Validate(deposit Deposit) (money.Kopecks, web.FieldErrors) {
	errors := web.FieldErrors{}
	amount, err := money.Parse(form.Amount)
	if err != nil {
		errors[fieldClosingAmount] = "Вкажіть отриману суму"
	}
	switch {
	case !dates.Valid(form.Date):
		errors[fieldClosingDate] = "Вкажіть дату"
	case form.Date <= deposit.OpenDate || form.Date >= deposit.EndDate:
		errors[fieldClosingDate] = "Між відкриттям і закінченням строку"
	}
	return amount, errors
}
