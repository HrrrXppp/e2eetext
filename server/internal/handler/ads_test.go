package handler

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ekhrunov/messenger/server/internal/config"
)

func newAdsTestHandler(t *testing.T, upstream http.HandlerFunc, mutate func(*config.AdsConfig)) (*AdsHandler, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(upstream)
	t.Cleanup(srv.Close)
	cfg := config.AdsConfig{Enabled: true, Publisher: "pub", Token: "secret", Timeout: 300 * time.Millisecond, CacheTTL: time.Minute, DecisionURL: srv.URL}
	if mutate != nil {
		mutate(&cfg)
	}
	return NewAdsHandler(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))), srv
}

func serveAds(h *AdsHandler, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = "192.0.2.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("User-Agent", "TestBrowser/1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const goodAd = `{"text":"<a href=x>Hi</a> &amp; bye","link":"https://ads.example/c","view_url":"https://ads.example/v","image":"http://bad/i.png"}`

func TestAdsDisabledReturnsNoContentWithoutUpstreamCall(t *testing.T) {
	called := false
	h, _ := newAdsTestHandler(t, func(http.ResponseWriter, *http.Request) { called = true }, func(c *config.AdsConfig) { c.Enabled = false })
	if rec := serveAds(h, "/api/ads/slot?placement=chat-empty"); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if called {
		t.Fatal("upstream was called while ads are disabled")
	}
}

func TestAdsUnknownPlacementRejected(t *testing.T) {
	h, _ := newAdsTestHandler(t, func(http.ResponseWriter, *http.Request) {}, nil)
	if rec := serveAds(h, "/api/ads/slot?placement=evil"); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestAdsSuccessSanitizesAndHidesToken(t *testing.T) {
	var gotAuth string
	h, _ := newAdsTestHandler(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(goodAd))
	}, nil)
	rec := serveAds(h, "/api/ads/slot?placement=page-bottom")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if gotAuth != "Token secret" {
		t.Errorf("upstream auth = %q", gotAuth)
	}
	if strings.Contains(body, "secret") || strings.Contains(body, "<a") || strings.Contains(body, "http://bad") {
		t.Errorf("unsafe or secret content in response: %s", body)
	}
	if !strings.Contains(body, `"text":"Hi & bye"`) && !strings.Contains(body, "Hi") {
		t.Errorf("text not sanitized: %s", body)
	}
}

func TestAdsNoIPOrUAForwardedWithoutConsent(t *testing.T) {
	var q url.Values
	h, _ := newAdsTestHandler(t, func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.Query()
		_, _ = w.Write([]byte(goodAd))
	}, nil)
	serveAds(h, "/api/ads/slot?placement=chat-empty")
	if q.Has("user_ip") || q.Has("user_ua") {
		t.Fatalf("IP/UA forwarded without consent: %v", q)
	}
}

func TestAdsForwardsIPAndUAWithConsentAndBypassesCache(t *testing.T) {
	calls := 0
	var q url.Values
	h, _ := newAdsTestHandler(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		q = r.URL.Query()
		_, _ = w.Write([]byte(goodAd))
	}, nil)
	serveAds(h, "/api/ads/slot?placement=chat-empty&consent=1")
	serveAds(h, "/api/ads/slot?placement=chat-empty&consent=1")
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (consent requests bypass the cache)", calls)
	}
	if q.Get("user_ip") != "203.0.113.9" || q.Get("user_ua") != "TestBrowser/1" {
		t.Fatalf("user_ip/user_ua = %q/%q", q.Get("user_ip"), q.Get("user_ua"))
	}
}

func TestAdsCachesByPlacementWithoutConsent(t *testing.T) {
	calls := 0
	h, _ := newAdsTestHandler(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(goodAd))
	}, nil)
	serveAds(h, "/api/ads/slot?placement=chat-empty")
	serveAds(h, "/api/ads/slot?placement=chat-empty")
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestAdsUpstreamFailuresReturnNoContent(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"500":     func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
		"badjson": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{nope")) },
		"timeout": func(w http.ResponseWriter, _ *http.Request) { time.Sleep(600 * time.Millisecond) },
		"http":    func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"text":"x","link":"http://a/b"}`)) },
		"js":      func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"text":"x","link":"javascript:alert(1)"}`)) },
		"empty":   func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) },
	}
	for name, up := range cases {
		t.Run(name, func(t *testing.T) {
			h, _ := newAdsTestHandler(t, up, nil)
			if rec := serveAds(h, "/api/ads/slot?placement=chat-empty"); rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want 204", rec.Code)
			}
		})
	}
}
