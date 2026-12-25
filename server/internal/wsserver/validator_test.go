package wsserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newAPI(t *testing.T, h http.HandlerFunc) *APIValidator {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	v, err := NewAPIValidator(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAPIValidatorReturnsUserID(t *testing.T) {
	v := newAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ws/auth" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected request %s auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"userId":"u1"}`))
	})
	id, err := v.Validate(context.Background(), "tok")
	if err != nil || id != "u1" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
}

func TestAPIValidatorMapsRejectionAndFailures(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		unauthorized bool
	}{
		{"unauthorized", http.StatusUnauthorized, `{"error":"x"}`, true},
		{"forbidden", http.StatusForbidden, ``, true},
		{"server error", http.StatusInternalServerError, ``, false},
		{"bad json", http.StatusOK, `nope`, false},
		{"empty user", http.StatusOK, `{"userId":""}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := newAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := v.Validate(context.Background(), "tok")
			if err == nil || errors.Is(err, ErrUnauthorized) != tc.unauthorized {
				t.Fatalf("err = %v, unauthorized want %v", err, tc.unauthorized)
			}
		})
	}
}

func TestAPIValidatorUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	v, _ := NewAPIValidator(url, nil)
	if _, err := v.Validate(context.Background(), "tok"); err == nil || errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
}
