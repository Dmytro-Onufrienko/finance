package funds

import (
	"testing"
	"time"
)

var kyiv = mustLoadLocation("Europe/Kyiv")

func mustLoadLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return location
}

// dividendPosts parses a saved channel page and returns the dividend posts
// it found, keyed by post URL, and the errors.
func dividendPosts(t *testing.T, fixture string) (map[string]DividendAnnouncement, map[string]error) {
	t.Helper()
	posts := ParseChannelPage(readFixture(t, fixture))
	if len(posts) < 5 {
		t.Fatalf("%s: %d posts", fixture, len(posts))
	}
	for i := 1; i < len(posts); i++ {
		if posts[i].ID <= posts[i-1].ID {
			t.Fatalf("%s: posts not oldest first", fixture)
		}
	}
	found, failed := map[string]DividendAnnouncement{}, map[string]error{}
	for _, post := range posts {
		announcement, isDividend, err := ParseDividendPost(post, "Inzhur REIT", 1400, kyiv)
		switch {
		case err != nil:
			failed[post.URL] = err
		case isDividend:
			found[post.URL] = announcement
		}
	}
	return found, failed
}

func TestDividendPostSeptember2026(t *testing.T) {
	found, failed := dividendPosts(t, "telegram_2026-09.html.gz")
	want := DividendAnnouncement{Period: "2026-08", GrossPerCertificate: 930, NetPerCertificate: 800, PostURL: "https://t.me/InzhurREIT/1457"}
	if len(found) != 1 || found[want.PostURL] != want || len(failed) != 0 {
		t.Fatalf("found %+v, failed %v", found, failed)
	}
}

func TestDividendPostApril2026(t *testing.T) {
	found, failed := dividendPosts(t, "telegram_2026-04.html.gz")
	want := DividendAnnouncement{Period: "2026-03", GrossPerCertificate: 847, NetPerCertificate: 728, PostURL: "https://t.me/InzhurREIT/1260"}
	if len(found) != 1 || found[want.PostURL] != want || len(failed) != 0 {
		t.Fatalf("found %+v, failed %v", found, failed)
	}
}

// In 2025 the posts gave one amount without saying before or after tax:
// not saved, reported.
func TestDividendPostWithoutTaxLabelIsAnError(t *testing.T) {
	found, failed := dividendPosts(t, "telegram_2025-11.html.gz")
	if len(found) != 0 || len(failed) != 1 || failed["https://t.me/InzhurREIT/1041"] == nil {
		t.Fatalf("found %+v, failed %v", found, failed)
	}
}

func TestDividendPostVariants(t *testing.T) {
	january := time.Date(2026, 1, 12, 9, 0, 0, 0, kyiv)
	february := time.Date(2026, 2, 10, 9, 0, 0, 0, kyiv)
	for _, tc := range []struct {
		text   string
		posted time.Time
		want   DividendAnnouncement
	}{
		{
			"Дивідендів за січень на 1 інвестиційний сертифікат фонду Inzhur REIT — 0.0833 грн до податків (або 0.0716 грн після)",
			february,
			DividendAnnouncement{Period: "2026-01", GrossPerCertificate: 833, NetPerCertificate: 716},
		},
		{ // December announced in January: last year
			"Дивіденди фонду Inzhur REIT за грудень\nДивіденди на 1 сертифікат:\n• ₴0,0900 — до податків.",
			january,
			DividendAnnouncement{Period: "2025-12", GrossPerCertificate: 900},
		},
	} {
		got, isDividend, err := ParseDividendPost(ChannelPost{Text: tc.text, Time: tc.posted}, "Inzhur REIT", 1400, kyiv)
		if err != nil || !isDividend || got != tc.want {
			t.Errorf("%q: %+v %v %v", tc.text, got, isDividend, err)
		}
	}

	for name, text := range map[string]string{
		"net doesn't match gross": "Дивіденди за січень фонду Inzhur REIT на 1 сертифікат — 0,0833 грн до податків (або 0,0800 грн після)",
		"no month":                "Дивіденди фонду Inzhur REIT на 1 сертифікат — 0,0833 грн до податків",
		"implausible":             "Дивіденди за січень фонду Inzhur REIT на 1 сертифікат — 12,50 грн до податків",
	} {
		if got, isDividend, err := ParseDividendPost(ChannelPost{Text: text, Time: january}, "Inzhur REIT", 1400, kyiv); err == nil || !isDividend {
			t.Errorf("%s: accepted %+v", name, got)
		}
	}
	// Another fund's post is not ours.
	other := "Дивіденди фонду Inzhur Energy за січень на 1 сертифікат — 0,05 грн до податків"
	if _, isDividend, _ := ParseDividendPost(ChannelPost{Text: other, Time: january}, "Inzhur REIT", 1400, kyiv); isDividend {
		t.Error("another fund's post taken")
	}
}
