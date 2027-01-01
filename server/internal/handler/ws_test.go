package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWSAuthHandler_UnauthorizedWithoutUser(t *testing.T) {
	handler := NewWSAuthHandler(nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ws/auth", nil)
	rec := httptest.NewRecorder()
	handler.Validate(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}
