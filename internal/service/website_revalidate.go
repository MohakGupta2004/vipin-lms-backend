package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Cache tags the website uses for data read from this API (vipin-website lib/data/*-source.ts).
const (
	WebsiteTagBatches = "site-batches"
	WebsiteTagBanner  = "site-banner"
)

// WebsiteRevalidator tells the public website that its copy of some data is out of date, so it refetches on
// the next page load instead of waiting for its hourly refresh.
type WebsiteRevalidator interface {
	Revalidate(tags ...string)
}

// NoopRevalidator is used when the website URL or secret is not configured.
type NoopRevalidator struct{}

func (NoopRevalidator) Revalidate(...string) {}

// HTTPRevalidator calls the website's POST /api/revalidate with a shared secret.
type HTTPRevalidator struct {
	URL    string // e.g. https://www.vipingarg.com/api/revalidate
	Secret string
	Client *http.Client
}

// NewWebsiteRevalidator returns a no-op when url or secret is empty.
func NewWebsiteRevalidator(url, secret string) WebsiteRevalidator {
	if url == "" || secret == "" {
		slog.Info("website revalidation off: set WEBSITE_REVALIDATE_URL and WEBSITE_REVALIDATE_SECRET; the website refreshes hourly")
		return NoopRevalidator{}
	}
	return &HTTPRevalidator{URL: url, Secret: secret, Client: &http.Client{Timeout: 10 * time.Second}}
}

// Revalidate sends the request in the background: a save never waits on, or fails because of, the website.
// One retry covers a cold start; if both fail the website still catches up within the hour.
func (r *HTTPRevalidator) Revalidate(tags ...string) {
	go func() {
		for attempt := 1; attempt <= 2; attempt++ {
			err := r.send(tags)
			if err == nil {
				return
			}
			slog.Warn("website revalidate failed", "tags", tags, "attempt", attempt, "err", err)
			time.Sleep(2 * time.Second)
		}
	}()
}

func (r *HTTPRevalidator) send(tags []string) error {
	body, _ := json.Marshal(map[string][]string{"tags": tags})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.Secret)
	res, err := r.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("website answered %s", res.Status)
	}
	return nil
}
