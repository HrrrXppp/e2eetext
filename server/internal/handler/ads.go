package handler

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekhrunov/messenger/server/internal/config"
	"github.com/ekhrunov/messenger/server/internal/requestorigin"
)

const (
	adsMaxResponseBytes = 64 << 10
	adsMaxTextRunes     = 300
)

// adsPlacements maps a client-visible placement name to the fixed EthicalAds
// keywords and ad type the server sends. The client cannot choose either, so
// nothing about the page, user or chat reaches the network.
var adsPlacements = map[string]struct {
	keywords string
	adType   string
}{
	"chat-empty":   {keywords: "privacy|encryption|security", adType: "text-v1"},
	"chat-sidebar": {keywords: "privacy|encryption|security", adType: "text-v1"},
	"page-bottom":  {keywords: "privacy|encryption|security", adType: "text-v1"},
	"page-inline":  {keywords: "privacy|encryption|security", adType: "text-v1"},
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// AdSlotResponse is the minimal JSON the browser receives. Every field is plain
// text or an https URL.
type AdSlotResponse struct {
	Text    string `json:"text"`
	Link    string `json:"link"`
	Image   string `json:"image,omitempty"`
	ViewURL string `json:"view_url,omitempty"`
	Label   string `json:"label"`
}

// AdsHandler serves GET /api/ads/slot. It asks EthicalAds for one ad on behalf
// of the visitor and answers 204 on any problem so the client shows its house
// ad. No cookie, user or chat data is read.
type AdsHandler struct {
	cfg    config.AdsConfig
	client *http.Client
	logger *slog.Logger
	now    func() time.Time

	mu    sync.Mutex
	cache map[string]cachedAd

	fills, empties, errors atomic.Int64
}

type cachedAd struct {
	ad      *AdSlotResponse
	expires time.Time
}

func NewAdsHandler(cfg config.AdsConfig, logger *slog.Logger) *AdsHandler {
	return &AdsHandler{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.Timeout},
		logger: logger,
		now:    time.Now,
		cache:  make(map[string]cachedAd),
	}
}

func (h *AdsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	placement, ok := adsPlacements[r.URL.Query().Get("placement")]
	if !ok {
		writeError(w, http.StatusBadRequest, errBadPlacement)
		return
	}
	if !h.cfg.Active() {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	consent := r.URL.Query().Get("consent") == "1"
	key := r.URL.Query().Get("placement")
	if !consent {
		if ad, hit := h.cached(key); hit {
			h.respond(w, ad)
			return
		}
	}

	ad, err := h.fetch(r, placement.keywords, placement.adType, consent)
	if err != nil {
		h.errors.Add(1)
		h.logger.Warn("ads: upstream failed", "placement", key, "error", err.Error(), "errors_total", h.errors.Load())
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if ad == nil {
		h.empties.Add(1)
	} else {
		h.fills.Add(1)
	}
	h.logger.Info("ads: decision", "placement", key, "filled", ad != nil, "fills_total", h.fills.Load(), "empties_total", h.empties.Load(), "errors_total", h.errors.Load())
	if !consent {
		h.store(key, ad)
	}
	h.respond(w, ad)
}

func (h *AdsHandler) respond(w http.ResponseWriter, ad *AdSlotResponse) {
	if ad == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, ad)
}

func (h *AdsHandler) cached(key string) (*AdSlotResponse, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.cache[key]
	if !ok || !h.now().Before(c.expires) {
		return nil, false
	}
	return c.ad, true
}

func (h *AdsHandler) store(key string, ad *AdSlotResponse) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cache[key] = cachedAd{ad: ad, expires: h.now().Add(h.cfg.CacheTTL)}
}

type decisionResponse struct {
	Text    string `json:"text"`
	Link    string `json:"link"`
	Image   string `json:"image"`
	ViewURL string `json:"view_url"`
	Copy    struct {
		Headline string `json:"headline"`
		Content  string `json:"content"`
		CTA      string `json:"cta"`
	} `json:"copy"`
}

func (h *AdsHandler) fetch(r *http.Request, keywords, adType string, consent bool) (*AdSlotResponse, error) {
	q := url.Values{}
	q.Set("publisher", h.cfg.Publisher)
	q.Set("ad_types", adType)
	q.Set("keywords", keywords)
	q.Set("div_ids", "ad")
	if consent {
		q.Set("user_ip", requestorigin.ClientIP(r))
		q.Set("user_ua", r.UserAgent())
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.cfg.DecisionURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Token "+h.cfg.Token)
	req.Header.Set("Accept", "application/json")

	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, adsMaxResponseBytes))
		return nil, errUpstreamStatus
	}

	dec := json.NewDecoder(io.LimitReader(resp.Body, adsMaxResponseBytes))
	var d decisionResponse
	if err := dec.Decode(&d); err != nil {
		return nil, err
	}
	return sanitizeAd(d), nil
}

// sanitizeAd turns the network response into a safe payload, or nil when the
// ad is unusable (empty text or a non-https link).
func sanitizeAd(d decisionResponse) *AdSlotResponse {
	link, ok := httpsURL(d.Link)
	if !ok {
		return nil
	}
	text := strings.TrimSpace(d.Copy.Headline + " " + d.Copy.Content + " " + d.Copy.CTA)
	if text == "" {
		text = d.Text
	}
	text = strings.Join(strings.Fields(html.UnescapeString(htmlTag.ReplaceAllString(text, " "))), " ")
	if text == "" {
		return nil
	}
	if r := []rune(text); len(r) > adsMaxTextRunes {
		text = string(r[:adsMaxTextRunes])
	}
	ad := &AdSlotResponse{Text: text, Link: link, Label: "Advertisement"}
	if img, ok := httpsURL(d.Image); ok {
		ad.Image = img
	}
	if view, ok := httpsURL(d.ViewURL); ok {
		ad.ViewURL = view
	}
	return ad
}

func httpsURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}

type adsError string

func (e adsError) Error() string { return string(e) }

const (
	errBadPlacement   adsError = "unknown placement"
	errUpstreamStatus adsError = "ad network returned a non-200 status"
)
