package handler

import (
	"errors"
	"net/http"

	"github.com/ekhrunov/messenger/server/internal/repository"
	"github.com/ekhrunov/messenger/server/internal/service"
)

// WSAuthHandler lets the separate WebSocket service ask who a token belongs
// to. The WS service has no database, so it forwards the client's token here
// instead of verifying it itself.
type WSAuthHandler struct {
	userRepo         repository.UserRepository
	oidcProviderRepo repository.OIDCProviderRepository
}

func NewWSAuthHandler(
	userRepo repository.UserRepository,
	oidcProviderRepo repository.OIDCProviderRepository,
) *WSAuthHandler {
	return &WSAuthHandler{userRepo: userRepo, oidcProviderRepo: oidcProviderRepo}
}

type wsAuthResponse struct {
	UserID string `json:"userId"`
}

// Validate runs behind RequireAuth, so a request only gets here with a valid
// token. It answers with the local user id the token resolves to.
func (h *WSAuthHandler) Validate(w http.ResponseWriter, r *http.Request) {
	tokenUser, ok := service.TokenUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
		return
	}

	userID, err := service.ResolveCurrentUserID(r.Context(), tokenUser, h.userRepo, h.oidcProviderRepo)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, wsAuthResponse{UserID: userID})
}
