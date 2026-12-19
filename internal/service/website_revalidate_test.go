package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHTTPRevalidatorSendsTagsWithSecret(t *testing.T) {
	got := make(chan []string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret-0123456789abcdef" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct{ Tags []string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		got <- body.Tags
	}))
	defer srv.Close()

	NewWebsiteRevalidator(srv.URL, "secret-0123456789abcdef").Revalidate(WebsiteTagBatches)
	select {
	case tags := <-got:
		if len(tags) != 1 || tags[0] != "site-batches" {
			t.Errorf("tags = %v, want [site-batches]", tags)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("website was not called")
	}
}

func TestWebsiteRevalidatorOffWithoutConfig(t *testing.T) {
	if _, ok := NewWebsiteRevalidator("", "x").(NoopRevalidator); !ok {
		t.Error("want a no-op without a URL")
	}
	if _, ok := NewWebsiteRevalidator("https://example.com/api/revalidate", "").(NoopRevalidator); !ok {
		t.Error("want a no-op without a secret")
	}
}
