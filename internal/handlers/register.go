package handlers

// Temporary self-registration. Everything lives in this file, pages/register.templ
// and one line in server.New — see CLAUDE.md "Видалення реєстрації".

import (
	"errors"
	"net/http"

	"finance/internal/auth"
	"finance/internal/views"
	"finance/internal/views/pages"

	"github.com/go-chi/chi/v5"
)

// MountRegister adds GET/POST /register (call only when ALLOW_REGISTRATION=true).
func (h *Handlers) MountRegister(r chi.Router) {
	r.Get("/register", h.registerForm)
	r.Post("/register", h.register)
}

func (h *Handlers) registerForm(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, http.StatusOK, pages.Register(pages.RegisterData{}))
}

func (h *Handlers) register(w http.ResponseWriter, r *http.Request) {
	key := "register:" + auth.ClientIP(r)
	data := pages.RegisterData{Username: auth.NormalizeUsername(r.PostFormValue("username")), Errors: map[string]string{}}
	password, confirm := r.PostFormValue("password"), r.PostFormValue("confirm")

	if !h.IPLimiter.Allowed(key) {
		data.Errors["form"] = "Забагато спроб. Спробуйте пізніше."
		h.render(w, r, http.StatusTooManyRequests, pages.Register(data))
		return
	}
	h.IPLimiter.Fail(key) // every attempt counts: each one costs a password hash

	if err := auth.ValidateUsername(data.Username); err != nil {
		data.Errors["username"] = err.Error()
	}
	if err := auth.ValidatePassword(password); err != nil {
		data.Errors["password"] = err.Error()
	} else if password != confirm {
		data.Errors["confirm"] = "Паролі не збігаються"
	}
	if len(data.Errors) > 0 {
		h.render(w, r, http.StatusUnprocessableEntity, pages.Register(data))
		return
	}

	id, err := auth.CreateUser(r.Context(), h.DB, data.Username, password, h.Params)
	if errors.Is(err, auth.ErrUsernameTake) {
		data.Errors["username"] = err.Error()
		h.render(w, r, http.StatusUnprocessableEntity, pages.Register(data))
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	h.Log.Info("user registered", "user_id", id, "ip", auth.ClientIP(r))
	if err := h.startSession(w, r, id); err != nil {
		h.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, views.URL(r.Context(), "/"), http.StatusSeeOther)
}
