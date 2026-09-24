package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"finance/internal/auth"
	"finance/internal/bonds"
	"finance/internal/views"
	"finance/internal/views/pages"
)

// lotForm builds form data with the bond list for the current user.
func (h *Handlers) lotForm(r *http.Request, v pages.LotFormValues, errs map[string]string) (pages.LotFormData, error) {
	today := h.today()
	list, err := bonds.ListBonds(r.Context(), h.DB, today)
	u := auth.UserFrom(r.Context())
	return pages.LotFormData{V: v, Errors: errs, Bonds: list, GroupName: u.GroupName, Today: today}, err
}

func (h *Handlers) today() string { return time.Now().In(h.Cfg.Location).Format("2006-01-02") }

// emptyLotForm: defaults — 1 bond, bought today, new money, shared in the shared view.
func (h *Handlers) emptyLotForm(r *http.Request) (pages.LotFormData, error) {
	u := auth.UserFrom(r.Context())
	return h.lotForm(r, pages.LotFormValues{
		Quantity: "1", PurchaseDate: h.today(), Funding: bonds.FundingSavings,
		Shared: u.GroupID != 0 && views.ScopeFrom(r.Context()) == views.ScopeShared,
	}, nil)
}

// CreateLot handles the purchase form (htmx or plain POST).
func (h *Handlers) CreateLot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := auth.UserFrom(ctx)
	v := pages.LotFormValues{
		ISIN: strings.TrimSpace(r.PostFormValue("isin")), Bank: strings.TrimSpace(r.PostFormValue("bank")),
		Quantity: strings.TrimSpace(r.PostFormValue("quantity")), Price: strings.TrimSpace(r.PostFormValue("price")),
		Fee: strings.TrimSpace(r.PostFormValue("fee")), PurchaseDate: r.PostFormValue("purchase_date"),
		Funding: r.PostFormValue("funding"), Shared: r.PostFormValue("shared") != "", Note: strings.TrimSpace(r.PostFormValue("note")),
	}
	in, errs := h.validateLot(r, v)
	if len(errs) == 0 {
		_, err := bonds.CreateLot(ctx, h.DB, bonds.Viewer{UserID: u.ID, GroupID: u.GroupID}, in)
		switch {
		case errors.Is(err, bonds.ErrNoGroup):
			errs = map[string]string{"form": err.Error()}
		case err != nil:
			h.serverError(w, r, err)
			return
		default:
			h.Log.Info("lot created", "user_id", u.ID, "isin", in.ISIN, "shared", in.Shared)
			home := views.URL(ctx, "/")
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", home)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			http.Redirect(w, r, home, http.StatusSeeOther)
			return
		}
	}
	d, err := h.lotForm(r, v, errs)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		h.render(w, r, http.StatusUnprocessableEntity, pages.LotForm(d))
		return
	}
	h.render(w, r, http.StatusUnprocessableEntity, pages.LotFormPage(d))
}

// validateLot checks the input and converts it; errs is keyed by form field.
func (h *Handlers) validateLot(r *http.Request, v pages.LotFormValues) (bonds.LotInput, map[string]string) {
	errs := map[string]string{}
	in := bonds.LotInput{ISIN: v.ISIN, Bank: v.Bank, PurchaseDate: v.PurchaseDate, Funding: v.Funding, Shared: v.Shared, Note: v.Note}

	var bond bonds.Bond
	if v.ISIN == "" {
		errs["isin"] = "Оберіть облігацію"
	} else if b, err := bonds.GetBond(r.Context(), h.DB, v.ISIN); err != nil {
		errs["isin"] = "Такої ОВДП немає в переліку НБУ"
	} else {
		bond = b
	}
	if v.Bank == "" || utf8.RuneCountInString(v.Bank) > 64 {
		errs["bank"] = "Оберіть банк"
	}
	if q, err := strconv.ParseInt(v.Quantity, 10, 64); err != nil || q < 1 || q > 1_000_000 {
		errs["quantity"] = "Ціле число від 1"
	} else {
		in.Quantity = q
	}
	if p, err := views.ParseMoney(v.Price); err != nil || p == 0 {
		errs["price"] = "Вкажіть ціну, напр. 1030,50"
	} else {
		in.Price = p
	}
	if v.Fee != "" {
		if f, err := views.ParseMoney(v.Fee); err != nil {
			errs["fee"] = "Невірна сума"
		} else {
			in.Fee = f
		}
	}
	today := h.today()
	switch _, err := time.Parse("2006-01-02", v.PurchaseDate); {
	case err != nil:
		errs["purchase_date"] = "Вкажіть дату"
	case v.PurchaseDate > today:
		errs["purchase_date"] = "Дата не може бути в майбутньому"
	case bond.MaturityDate != "" && v.PurchaseDate >= bond.MaturityDate:
		errs["purchase_date"] = "Облігацію вже погашено на цю дату"
	}
	if v.Funding != bonds.FundingSavings && v.Funding != bonds.FundingPayouts {
		errs["funding"] = "Оберіть джерело коштів"
	}
	if utf8.RuneCountInString(v.Note) > 500 {
		errs["note"] = "Не більше 500 символів"
	}
	return in, errs
}
