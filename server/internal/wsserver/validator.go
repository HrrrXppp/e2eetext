package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUnauthorized means the main service rejected the token.
var ErrUnauthorized = errors.New("token rejected")

// TokenValidator resolves a client token to a user id.
type TokenValidator interface {
	Validate(ctx context.Context, token string) (userID string, err error)
}

// APIValidator validates tokens by asking the main service
// (GET /api/v1/ws/auth with the token as a bearer credential). A rejected
// token yields ErrUnauthorized; any other error means the main service could
// not answer.
type APIValidator struct {
	endpoint string
	client   *http.Client
}

// NewAPIValidator targets the main service at baseURL (for example
// http://api:8080). A nil client gets a 5 second timeout.
func NewAPIValidator(baseURL string, client *http.Client) (*APIValidator, error) {
	endpoint, err := url.JoinPath(strings.TrimSpace(baseURL), "/api/v1/ws/auth")
	if err != nil {
		return nil, fmt.Errorf("invalid main service url: %w", err)
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &APIValidator{endpoint: endpoint, client: client}, nil
}

func (v *APIValidator) Validate(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := v.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("main service request failed: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", ErrUnauthorized
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("main service answered %d", resp.StatusCode)
	}

	var body struct {
		UserID string `json:"userId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4096)).Decode(&body); err != nil {
		return "", fmt.Errorf("decode main service response: %w", err)
	}
	if body.UserID == "" {
		return "", errors.New("main service returned no user id")
	}
	return body.UserID, nil
}
