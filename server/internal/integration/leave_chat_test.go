//go:build integration

package integration

import (
	"net/http"
	"sync"
	"testing"
)

func TestGoldenPath_LeaveChat(t *testing.T) {
	h := newHarness(t)

	alice := registerUser(t, h, "alice")
	bob := registerUser(t, h, "bob")
	carol := registerUser(t, h, "carol")

	chat, err := createChat(h, alice, "Trio", []*user{alice, bob, carol}, randomUUID(t))
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}

	// Leaving is the existing member-removal route with the caller as the target.
	leavePathOf := func(u *user) string { return "/api/v1/chat/" + chat.ID + "/members/" + u.ID }
	bobConn := dialWS(t, h, bob)

	// A plain member leaves; their rows are gone and the others are untouched.
	if resp := h.do(http.MethodDelete, leavePathOf(bob), nil, bob, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE own membership as bob: status %d, want 204", resp.StatusCode)
	}
	var event struct {
		Type   string `json:"type"`
		ChatID string `json:"chatId"`
	}
	readWSEvent(t, bobConn, &event)
	if event.Type != "chat.removed" || event.ChatID != chat.ID {
		t.Fatalf("ws event = %+v, want chat.removed for %q", event, chat.ID)
	}
	if _, status := listMembers(t, h, chat.ID, bob); status != http.StatusForbidden {
		t.Fatalf("GET members as departed bob: status %d, want 403", status)
	}
	var rows int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM user_chat_key_wraps WHERE chat_id = $1 AND user_id = $2`, localIDOf(chat.ID), localIDOf(bob.ID)).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("bob key wraps rows = %d (err %v), want 0", rows, err)
	}
	if members, status := listMembers(t, h, chat.ID, alice); status != http.StatusOK || len(members) != 2 {
		t.Fatalf("GET members after leave: status %d, members %+v", status, members)
	}

	// Leaving again is denied: bob is no longer a member.
	if resp := h.do(http.MethodDelete, leavePathOf(bob), nil, bob, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("DELETE own membership as departed bob: status %d, want 403", resp.StatusCode)
	}

	// The sole admin cannot leave while carol remains; nothing changes.
	if resp := h.do(http.MethodDelete, leavePathOf(alice), nil, alice, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE own membership as last admin: status %d, want 400", resp.StatusCode)
	}
	if members, status := listMembers(t, h, chat.ID, alice); status != http.StatusOK || len(members) != 2 {
		t.Fatalf("GET members after rejected leave: status %d, members %+v", status, members)
	}

	// Once carol is an admin too (no promote endpoint yet), alice may leave.
	if _, err := h.db.Exec(`INSERT INTO chat_admins (chat_id, user_id) VALUES ($1, $2)`, localIDOf(chat.ID), localIDOf(carol.ID)); err != nil {
		t.Fatalf("promote carol: %v", err)
	}
	if resp := h.do(http.MethodDelete, leavePathOf(alice), nil, alice, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE own membership as alice after promotion: status %d, want 204", resp.StatusCode)
	}

	// The last remaining member cannot leave.
	if resp := h.do(http.MethodDelete, leavePathOf(carol), nil, carol, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE own membership as sole member: status %d, want 400", resp.StatusCode)
	}
	if members, status := listMembers(t, h, chat.ID, carol); status != http.StatusOK || len(members) != 1 {
		t.Fatalf("GET members as carol: status %d, members %+v", status, members)
	}
}

// Two admins who are the only members leave at the same moment: exactly one may succeed, so the chat is never emptied.
func TestGoldenPath_LeaveChatConcurrentAdmins(t *testing.T) {
	h := newHarness(t)

	alice := registerUser(t, h, "alice")
	bob := registerUser(t, h, "bob")

	chat, err := createChat(h, alice, "Duo", []*user{alice, bob}, randomUUID(t))
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if _, err := h.db.Exec(`INSERT INTO chat_admins (chat_id, user_id) VALUES ($1, $2)`, localIDOf(chat.ID), localIDOf(bob.ID)); err != nil {
		t.Fatalf("promote bob: %v", err)
	}

	statuses := make([]int, 2)
	var wg sync.WaitGroup
	for i, u := range []*user{alice, bob} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = h.do(http.MethodDelete, "/api/v1/chat/"+chat.ID+"/members/"+u.ID, nil, u, nil).StatusCode
		}()
	}
	wg.Wait()

	noContent, rejected := 0, 0
	for _, status := range statuses {
		switch status {
		case http.StatusNoContent:
			noContent++
		case http.StatusBadRequest, http.StatusForbidden:
			rejected++
		}
	}
	if noContent != 1 || rejected != 1 {
		t.Fatalf("statuses = %v, want one 204 and one rejection", statuses)
	}
	var members int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM user_chats WHERE chat_id = $1`, localIDOf(chat.ID)).Scan(&members); err != nil || members != 1 {
		t.Fatalf("members left = %d (err %v), want 1", members, err)
	}
}
