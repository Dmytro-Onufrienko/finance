package funds

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/money"
)

// Collector fetches certificate prices (fund page) and dividends (Telegram
// channel) of the active funds. Every run is logged in fetch_runs; a failure
// is logged and never stores a doubtful number.
type Collector struct {
	Repository *Repository
	Client     *SourceClient
	Log        *slog.Logger
	Location   *time.Location // Europe/Kyiv: what "today" is
	Now        func() time.Time
	PagePause  time.Duration // between channel pages in a backfill
}

func NewCollector(repository *Repository, log *slog.Logger, location *time.Location) *Collector {
	return &Collector{
		Repository: repository, Client: NewSourceClient(), Log: log, Location: location,
		Now: time.Now, PagePause: 3 * time.Second,
	}
}

const (
	// A price that moved more than this from the previous one waits for a person.
	maxPriceJumpPercent = 15
	// Dividends of month M are announced from the 10th of M+1: look daily until the 25th.
	dividendSearchFirstDay = 10
	dividendSearchLastDay  = 25
	// Backfill safety: the channel has ~20 posts per page.
	maxBackfillPages = 300
)

func (c *Collector) today() string { return c.Now().In(c.Location).Format(dates.Layout) }

// Scheduled is the daily run (10:15): today's price, and the last month's
// dividend while it is due.
func (c *Collector) Scheduled(ctx context.Context) {
	c.forEachFund(ctx, func(fund Fund) {
		c.CollectPrice(ctx, fund)
		if c.dividendDue(ctx, fund) {
			c.CollectDividends(ctx, fund)
		}
	})
}

// AtStartup catches up what the scheduled run would have done.
func (c *Collector) AtStartup(ctx context.Context) {
	c.forEachFund(ctx, func(fund Fund) {
		if !c.hasPriceToday(ctx, fund) {
			c.CollectPrice(ctx, fund)
		}
		if c.dividendDue(ctx, fund) {
			c.CollectDividends(ctx, fund)
		}
	})
}

func (c *Collector) hasPriceToday(ctx context.Context, fund Fund) bool {
	price, err := c.Repository.LatestPrice(ctx, fund.ID, c.today())
	return err == nil && price.Date == c.today()
}

// dividendDue: between the 10th and the 25th, while last month's dividend is unknown.
func (c *Collector) dividendDue(ctx context.Context, fund Fund) bool {
	today := c.today()
	day, _ := strconv.Atoi(today[8:])
	if !fund.HasDividends || fund.DividendSourceURL == "" || day < dividendSearchFirstDay || day > dividendSearchLastDay {
		return false
	}
	known, err := c.Repository.HasDividend(ctx, fund.ID, previousPeriod(today[:7]))
	return err == nil && !known
}

// Run is the manual command: kind "price", "dividend" or "backfill". Each
// run is logged; the error says whether any of them failed.
func (c *Collector) Run(ctx context.Context, kind string) error {
	funds, err := c.Repository.ActiveFunds(ctx)
	if err != nil {
		return err
	}
	var failed []string
	for _, fund := range funds {
		var run FetchRun
		switch kind {
		case "price":
			run = c.CollectPrice(ctx, fund)
		case "dividend":
			if !fund.HasDividends {
				continue
			}
			run = c.CollectDividends(ctx, fund)
		case "backfill":
			if !fund.HasDividends {
				continue
			}
			run = c.BackfillDividends(ctx, fund)
		default:
			return fmt.Errorf("unknown kind %q: price, dividend or backfill", kind)
		}
		if run.Status == FetchParseError || run.Status == FetchHTTPError || run.Status == FetchSuspicious {
			failed = append(failed, fund.Name+": "+string(run.Status))
		}
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, ", "))
	}
	return nil
}

// CollectPrice fetches today's price of the fund.
func (c *Collector) CollectPrice(ctx context.Context, fund Fund) FetchRun {
	run := c.startRun(fund, FetchPrice)
	page, err := c.Client.Get(ctx, fund.PriceSourceURL)
	if err != nil {
		return c.finish(ctx, run, FetchHTTPError, err.Error())
	}
	price, err := ParseFundPage(page)
	if err != nil {
		return c.finish(ctx, run, FetchParseError, err.Error())
	}
	today := c.today()
	previous, err := c.Repository.LatestPrice(ctx, fund.ID, previousDay(today))
	switch {
	case err == nil && jumped(previous.NAV, price.NAV):
		run.Suspicious = price
		return c.finish(ctx, run, FetchSuspicious, fmt.Sprintf("ВЧА %s → %s (%s): більше ніж на %d%%",
			previous.NAV.Format(), price.NAV.Format(), dates.Format(previous.Date), maxPriceJumpPercent))
	case err != nil && !errors.Is(err, ErrNotFound):
		return c.finish(ctx, run, FetchParseError, err.Error())
	}
	changed, err := c.Repository.SaveCollectedPrice(ctx, fund.ID, today, price)
	switch {
	case err != nil:
		return c.finish(ctx, run, FetchParseError, err.Error())
	case !changed:
		return c.finish(ctx, run, FetchNoChange, "ВЧА "+price.NAV.Format()+": без змін або введено вручну")
	}
	return c.finish(ctx, run, FetchOK, "ВЧА "+price.NAV.Format()+", купівля "+price.BuyPrice.Format())
}

// jumped: moved more than maxPriceJumpPercent (exact integer arithmetic).
func jumped(previous, current money.PriceE4) bool {
	difference := int64(current - previous)
	if difference < 0 {
		difference = -difference
	}
	return difference*100 > int64(previous)*maxPriceJumpPercent
}

// CollectDividends reads the channel's latest page and stores every
// announcement on it.
func (c *Collector) CollectDividends(ctx context.Context, fund Fund) FetchRun {
	run := c.startRun(fund, FetchDividend)
	page, err := c.Client.Get(ctx, fund.DividendSourceURL)
	if err != nil {
		return c.finish(ctx, run, FetchHTTPError, err.Error())
	}
	result := c.storeAnnouncements(ctx, fund, ParseChannelPage(page))
	return c.finish(ctx, run, result.status(), result.message())
}

// BackfillDividends walks the channel back to the earliest deposit of any
// user, pausing between pages, and stores the announcements found.
func (c *Collector) BackfillDividends(ctx context.Context, fund Fund) FetchRun {
	run := c.startRun(fund, FetchDividend)
	since, err := c.Repository.EarliestDepositDate(ctx, fund.ID)
	if err != nil {
		return c.finish(ctx, run, FetchParseError, err.Error())
	}
	if since == "" {
		return c.finish(ctx, run, FetchNoChange, "поповнень ще немає — історія не потрібна")
	}
	var total announcementResult
	url := fund.DividendSourceURL
	for page := 0; page < maxBackfillPages; page++ {
		body, err := c.Client.Get(ctx, url)
		if err != nil {
			total.errors = append(total.errors, err.Error())
			break
		}
		posts := ParseChannelPage(body)
		if len(posts) == 0 {
			break
		}
		total.add(c.storeAnnouncements(ctx, fund, posts))
		// The dividend of the deposit's month is announced a month later:
		// posts older than the deposit date aren't needed.
		oldest := posts[0]
		if oldest.Time.In(c.Location).Format(dates.Layout) < since {
			break
		}
		url = fund.DividendSourceURL + "?before=" + strconv.FormatInt(oldest.ID, 10)
		select {
		case <-ctx.Done():
			return c.finish(ctx, run, FetchHTTPError, ctx.Err().Error())
		case <-time.After(c.PagePause):
		}
	}
	return c.finish(ctx, run, total.status(), "історія з "+dates.Format(since)+": "+total.message())
}

// announcementResult sums up what a page (or a backfill) gave.
type announcementResult struct {
	saved     []string // periods written
	unchanged int
	errors    []string // announcements that couldn't be read, with the post
}

func (r *announcementResult) add(other announcementResult) {
	r.saved = append(r.saved, other.saved...)
	r.unchanged += other.unchanged
	r.errors = append(r.errors, other.errors...)
}

func (r announcementResult) status() FetchStatus {
	switch {
	case len(r.errors) > 0 && len(r.saved) == 0:
		return FetchParseError
	case len(r.saved) > 0:
		return FetchOK
	}
	return FetchNoChange
}

func (r announcementResult) message() string {
	parts := []string{fmt.Sprintf("збережено %d, без змін %d", len(r.saved), r.unchanged)}
	if len(r.saved) > 0 {
		parts = append(parts, "місяці: "+strings.Join(r.saved, ", "))
	}
	if len(r.errors) > 0 {
		parts = append(parts, "не розпізнано: "+strings.Join(r.errors, " | "))
	}
	return strings.Join(parts, "; ")
}

func (c *Collector) storeAnnouncements(ctx context.Context, fund Fund, posts []ChannelPost) announcementResult {
	var result announcementResult
	for _, post := range posts {
		announcement, isDividend, err := ParseDividendPost(post, fund.Name, fund.DividendTaxRate, c.Location)
		if !isDividend {
			continue
		}
		if err != nil {
			c.Log.Warn("dividend post not understood", "fund", fund.Code, "post", post.URL, "err", err)
			result.errors = append(result.errors, post.URL+": "+err.Error()+": "+truncate(post.Text, 300))
			continue
		}
		changed, err := c.Repository.SaveCollectedDividend(ctx, fund, announcement)
		switch {
		case err != nil:
			result.errors = append(result.errors, post.URL+": "+err.Error())
		case changed:
			result.saved = append(result.saved, announcement.Period)
		default:
			result.unchanged++
		}
	}
	return result
}

func (c *Collector) forEachFund(ctx context.Context, collect func(Fund)) {
	funds, err := c.Repository.ActiveFunds(ctx)
	if err != nil {
		c.Log.Error("funds collector", "err", err)
		return
	}
	for _, fund := range funds {
		collect(fund)
	}
}

func (c *Collector) startRun(fund Fund, kind FetchKind) FetchRun {
	return FetchRun{FundID: fund.ID, Kind: kind, StartedAt: c.Now()}
}

// finish logs the run and stores it in fetch_runs.
func (c *Collector) finish(ctx context.Context, run FetchRun, status FetchStatus, message string) FetchRun {
	run.FinishedAt, run.Status, run.Message = c.Now(), status, message
	level := slog.LevelInfo
	if status == FetchParseError || status == FetchHTTPError || status == FetchSuspicious {
		level = slog.LevelWarn
	}
	c.Log.Log(ctx, level, "funds collector", "fund_id", run.FundID, "kind", run.Kind, "status", status, "message", truncate(message, 500))
	if err := c.Repository.RecordRun(ctx, run); err != nil {
		c.Log.Error("record fetch run", "err", err)
	}
	return run
}

func previousDay(date string) string { return dates.Parse(date).AddDate(0, 0, -1).Format(dates.Layout) }
