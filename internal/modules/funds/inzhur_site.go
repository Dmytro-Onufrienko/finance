package funds

import (
	"errors"
	"fmt"
	"html"
	"regexp"

	"finance/internal/modules/common/money"
)

// SitePrice is what the fund page shows today.
type SitePrice struct {
	BuyPrice money.PriceE4 // "Ціна купівлі 1 сертифіката"
	NAV      money.PriceE4 // "ВЧА на 1 сертифікат"
	Snippet  string        // the matched text, for fetch logs
}

// The fund page (Astro) passes its figures to the page components as JSON
// props, with full precision: {"title":[0,"ВЧА на 1 сертифікат"],…,
// "value":[0,"11.6264"],"dynamicValue":[0,"certificateNetAssetPrice"]}.
// The visible text is rounded ("від 11,66 ₴"), so only the props are used.
var (
	navProp      = regexp.MustCompile(`"value":\[0,"([^"]{1,20})"\],"dynamicValue":\[0,"certificateNetAssetPrice"\]`)
	buyPriceProp = regexp.MustCompile(`"value":\[0,"([^"]{1,20})"\],"dynamicValue":\[0,"initialInvestment"\]`)
)

var ErrPageChanged = errors.New("на сторінці фонду не знайдено ВЧА або ціну купівлі — можливо, змінилась верстка")

// ParseFundPage reads the certificate prices from the fund page. Anything
// unexpected is an error: a wrong price is worse than none.
func ParseFundPage(page []byte) (SitePrice, error) {
	text := html.UnescapeString(string(page)) // props sit in an HTML attribute
	nav, navSnippet, err := uniqueProp(navProp, text)
	if err != nil {
		return SitePrice{}, err
	}
	buyPrice, buySnippet, err := uniqueProp(buyPriceProp, text)
	if err != nil {
		return SitePrice{}, err
	}
	// The purchase price is ВЧА plus a small markup (0,25% today).
	if buyPrice < nav || buyPrice > nav+nav/20 {
		return SitePrice{}, fmt.Errorf("ціна купівлі %s не узгоджується з ВЧА %s", buyPrice.Format(), nav.Format())
	}
	return SitePrice{BuyPrice: buyPrice, NAV: nav, Snippet: navSnippet + " " + buySnippet}, nil
}

// uniqueProp: the page repeats its props; every copy must agree.
func uniqueProp(pattern *regexp.Regexp, text string) (money.PriceE4, string, error) {
	matches := pattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return 0, "", ErrPageChanged
	}
	for _, match := range matches[1:] {
		if match[1] != matches[0][1] {
			return 0, "", fmt.Errorf("на сторінці різні значення: %q і %q", matches[0][1], match[1])
		}
	}
	price, err := money.ParsePriceE4(matches[0][1])
	if err != nil || price <= 0 || price > 10_000_000 { // > 1000 ₴ per certificate: not this page
		return 0, "", fmt.Errorf("незрозуміле значення %q", matches[0][1])
	}
	return price, matches[0][0], nil
}
