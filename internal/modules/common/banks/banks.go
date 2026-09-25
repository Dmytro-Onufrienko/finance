// Package banks lists the institutions users pick in forms and gives each a
// stable badge color.
package banks

import "finance/internal/modules/common/ui"

// Other is the fallback choice in every list.
const Other = "Інший"

// BondSellers sell ОВДП: banks and brokers.
var BondSellers = []string{"Sens Bank", "ICU", "Інжур", "ПриватБанк", "monobank", "Ощадбанк", "Укргазбанк", "Райффайзен Банк", Other}

// DepositBanks take deposits: banks only, no brokers.
var DepositBanks = []string{
	"monobank", "ПриватБанк", "Ощадбанк", "ПУМБ", "Укргазбанк", "Райффайзен Банк", "Sens Bank",
	"А-Банк", "OTP Bank", "Укрсиббанк", "Кредобанк", "ТАСкомбанк", Other,
}

// Options turns a list into select options.
func Options(names []string) []ui.Option {
	options := make([]ui.Option, len(names))
	for i, name := range names {
		options[i] = ui.Option{Value: name, Label: name}
	}
	return options
}

// BadgeTone is the badge color of a bank or broker.
func BadgeTone(name string) ui.Tone {
	switch name {
	case "Sens Bank":
		return ui.ToneInfo
	case "ICU", "Інжур":
		return ui.ToneViolet
	case "ПриватБанк", "monobank":
		return ui.ToneAccent
	case "Ощадбанк":
		return ui.ToneWarning
	default:
		return ui.ToneNeutral
	}
}
