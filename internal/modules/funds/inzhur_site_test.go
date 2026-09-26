package funds

import (
	"errors"
	"strings"
	"testing"
)

func TestParseFundPage(t *testing.T) {
	price, err := ParseFundPage(readFixture(t, "inzhur_reit_offer.html.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if price.NAV != 116264 || price.BuyPrice != 116555 || !strings.Contains(price.Snippet, "certificateNetAssetPrice") {
		t.Fatalf("%+v", price)
	}
}

func TestParseFundPageRefusesDoubtfulPages(t *testing.T) {
	if _, err := ParseFundPage(readFixture(t, "inzhur_reit_offer_broken.html")); !errors.Is(err, ErrPageChanged) {
		t.Fatalf("broken page: %v", err)
	}
	real := string(readFixture(t, "inzhur_reit_offer.html.gz"))
	for name, page := range map[string]string{
		// the page repeats the props: the copies must agree
		"copies differ": strings.Replace(real, "&quot;11.6264&quot;", "&quot;11.7000&quot;", 1),
		"not a number":  strings.ReplaceAll(real, "&quot;11.6264&quot;", "&quot;н/д&quot;"),
		"buy below ВЧА": strings.ReplaceAll(real, "&quot;11.6555&quot;", "&quot;11.0000&quot;"),
		"empty":         "",
	} {
		if price, err := ParseFundPage([]byte(page)); err == nil {
			t.Errorf("%s: accepted %+v", name, price)
		}
	}
}
