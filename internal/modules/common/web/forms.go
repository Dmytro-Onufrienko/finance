package web

// FieldErrors are form validation messages keyed by field name; the key
// "form" holds a message for the whole form.
type FieldErrors map[string]string

// FormError is the key for errors not tied to one field.
const FormError = "form"

// Has reports whether the field has an error.
func (e FieldErrors) Has(field string) bool { return e[field] != "" }

// Empty reports whether the form is valid.
func (e FieldErrors) Empty() bool { return len(e) == 0 }
