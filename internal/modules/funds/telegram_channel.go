package funds

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"finance/internal/modules/common/money"
)

// ChannelPost is one post of a public Telegram channel (t.me/s/<channel>).
type ChannelPost struct {
	ID   int64
	URL  string // https://t.me/<channel>/<id>
	Time time.Time
	Text string // plain text, tags removed
}

var (
	postIDPattern   = regexp.MustCompile(`data-post="([A-Za-z0-9_]+)/(\d+)"`)
	postTimePattern = regexp.MustCompile(`<time datetime="([^"]+)"`)
	lineBreak       = regexp.MustCompile(`(?i)<br\s*/?>`)
	anyTag          = regexp.MustCompile(`<[^>]*>`)
)

const messageTextStart = `class="tgme_widget_message_text js-message_text"` // not the quoted reply text

// ParseChannelPage returns the posts of one page of the channel's web view,
// oldest first. Posts without text (photos only) are skipped.
func ParseChannelPage(page []byte) []ChannelPost {
	var posts []ChannelPost
	for _, block := range strings.Split(string(page), `class="tgme_widget_message_wrap`)[1:] {
		id := postIDPattern.FindStringSubmatch(block)
		postTime := postTimePattern.FindStringSubmatch(block)
		textStart := strings.Index(block, messageTextStart)
		if id == nil || postTime == nil || textStart < 0 {
			continue
		}
		body := block[textStart:]
		body = body[strings.Index(body, ">")+1:]
		if end := strings.Index(body, "</div>"); end >= 0 {
			body = body[:end]
		}
		parsedTime, err := time.Parse(time.RFC3339, postTime[1])
		if err != nil {
			continue
		}
		number, _ := strconv.ParseInt(id[2], 10, 64)
		text := html.UnescapeString(anyTag.ReplaceAllString(lineBreak.ReplaceAllString(body, "\n"), ""))
		posts = append(posts, ChannelPost{ID: number, URL: "https://t.me/" + id[1] + "/" + id[2], Time: parsedTime, Text: text})
	}
	return posts
}

// DividendAnnouncement is a fund's monthly dividend per certificate.
type DividendAnnouncement struct {
	Period              string // "2026-08"
	GrossPerCertificate money.PriceE4
	NetPerCertificate   money.PriceE4 // 0 = not in the post
	PostURL             string
}

var monthNames = map[string]int{
	"січень": 1, "січня": 1, "лютий": 2, "лютого": 2, "березень": 3, "березня": 3,
	"квітень": 4, "квітня": 4, "травень": 5, "травня": 5, "червень": 6, "червня": 6,
	"липень": 7, "липня": 7, "серпень": 8, "серпня": 8, "вересень": 9, "вересня": 9,
	"жовтень": 10, "жовтня": 10, "листопад": 11, "листопада": 11, "грудень": 12, "грудня": 12,
}

var (
	// "за серпень 2026 року", "за січень"
	periodPattern = regexp.MustCompile(`за\s+(\p{L}+)(?:\s+(\d{4}))?`)
	// The per-certificate part: "на 1 сертифікат", "на 1 інвестиційний сертифікат".
	perCertificatePattern = regexp.MustCompile(`на\s+1\s+(?:інвестиційний\s+)?сертифікат`)
	// An amount in hryvnias: "₴0,0930" or "0,0847 грн".
	hryvniaAmount = regexp.MustCompile(`₴\s*(\d+[.,]\d+)|(\d+[.,]\d+)\s*грн`)
)

// ParseDividendPost reads a dividend announcement of the fund. isDividend is
// false for other posts. A post that looks like an announcement but can't be
// read with confidence is an error — nothing is saved from it.
//
// Formats seen:
//
//	2026-09: "Дивіденди на 1 сертифікат — за серпень: • ₴0,0930 | $0,00208 — до податків. • ₴0,0800 | $0,0018 — після податків."
//	2026-04: "Дивідендів на 1 інвестиційний сертифікат — 0,0847 грн до податків (або 0,0728 грн після)."
//	2025-11: "Дивіденди на 1 сертифікат склали — 0,0852 грн (0,00203$)." — no tax label: an error.
func ParseDividendPost(post ChannelPost, fundName string, taxRate money.BasisPoints, location *time.Location) (announcement DividendAnnouncement, isDividend bool, err error) {
	text := strings.ToLower(post.Text)
	perCertificate := perCertificatePattern.FindAllStringIndex(text, 2)
	if !strings.Contains(text, strings.ToLower(fundName)) || !strings.Contains(text, "дивіденд") || perCertificate == nil {
		return DividendAnnouncement{}, false, nil
	}
	announcement.PostURL = post.URL
	announcement.Period, err = announcedPeriod(text, post.Time.In(location))
	if err != nil {
		return announcement, true, err
	}

	// The amounts of the month follow the first "на 1 сертифікат", up to the
	// next one (e.g. "…за останні 12 місяців").
	section := text[perCertificate[0][1]:]
	if len(perCertificate) > 1 {
		section = text[perCertificate[0][1]:perCertificate[1][0]]
	}
	for _, clause := range strings.FieldsFunc(section, func(r rune) bool { return r == '\n' || r == '•' || r == '(' }) {
		amount := hryvniaAmount.FindStringSubmatch(clause)
		if amount == nil {
			continue
		}
		value, err := money.ParsePriceE4(amount[1] + amount[2])
		if err != nil {
			continue
		}
		switch {
		case strings.Contains(clause, "після") && announcement.NetPerCertificate == 0:
			announcement.NetPerCertificate = value
		case strings.Contains(clause, "до подат") && announcement.GrossPerCertificate == 0:
			announcement.GrossPerCertificate = value
		}
	}
	return announcement, true, checkAnnouncement(announcement, taxRate)
}

// announcedPeriod: the month named in the post. Without a year it is the
// latest such month before the post (December in a January post → last year).
func announcedPeriod(text string, posted time.Time) (string, error) {
	for _, match := range periodPattern.FindAllStringSubmatch(text, -1) {
		month, isMonth := monthNames[match[1]]
		if !isMonth {
			continue
		}
		year := posted.Year()
		if match[2] != "" {
			year, _ = strconv.Atoi(match[2])
		} else if month >= int(posted.Month()) {
			year--
		}
		return fmt.Sprintf("%04d-%02d", year, month), nil
	}
	return "", errors.New("не знайдено місяць дивіденду")
}

// checkAnnouncement: a gross amount must be there and plausible; a published
// net amount must match the gross minus tax.
func checkAnnouncement(announcement DividendAnnouncement, taxRate money.BasisPoints) error {
	gross, net := announcement.GrossPerCertificate, announcement.NetPerCertificate
	switch {
	case gross == 0:
		return errors.New("не знайдено суму до податків")
	case gross >= 10000:
		return fmt.Errorf("неправдоподібний дивіденд %s на сертифікат", gross.Format())
	case net == 0:
		return nil
	}
	expectedNet := int64(gross) * (10000 - int64(taxRate)) / 10000
	if net >= gross || int64(net) < expectedNet-5 || int64(net) > expectedNet+5 {
		return fmt.Errorf("сума після податків %s не відповідає %s до податків", net.Format(), gross.Format())
	}
	return nil
}
