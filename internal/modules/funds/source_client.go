package funds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// SourceClient downloads the public pages prices and dividends come from:
// polite (own User-Agent, a few attempts with pauses) and bounded (timeout,
// response size).
type SourceClient struct {
	HTTP     *http.Client
	Attempts int
	Backoff  time.Duration // pause before the 2nd attempt; doubles after
}

const (
	userAgent       = "finance-tracker/1.0 (personal asset tracker of two people)"
	maxResponseSize = 5 << 20
)

func NewSourceClient() *SourceClient {
	return &SourceClient{HTTP: &http.Client{Timeout: 15 * time.Second}, Attempts: 3, Backoff: 2 * time.Second}
}

// errPermanent: retrying won't help (e.g. 404).
var errPermanent = errors.New("permanent")

// Get returns the body of a 200 response.
func (c *SourceClient) Get(ctx context.Context, url string) ([]byte, error) {
	pause := c.Backoff
	var err error
	for attempt := 1; attempt <= c.Attempts; attempt++ {
		var body []byte
		if body, err = c.get(ctx, url); err == nil || errors.Is(err, errPermanent) {
			return body, err
		}
		if attempt == c.Attempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
		pause *= 2
	}
	return nil, err
}

func (c *SourceClient) get(ctx context.Context, url string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.Join(err, errPermanent)
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close() //nolint:errcheck // read-only
	if response.StatusCode != http.StatusOK {
		err := fmt.Errorf("%s: %s", url, response.Status)
		if response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {
			err = errors.Join(err, errPermanent)
		}
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseSize+1))
	if err == nil && len(body) > maxResponseSize {
		err = errors.Join(fmt.Errorf("%s: response larger than %d bytes", url, maxResponseSize), errPermanent)
	}
	return body, err
}
