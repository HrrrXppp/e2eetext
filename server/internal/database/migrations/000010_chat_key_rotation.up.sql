-- Set when a member leaves or is removed; the next key version added to the chat clears it. While set, the next
-- sender must add a fresh key version (wrapped only for the remaining members) before sending.
ALTER TABLE chats
    ADD COLUMN key_rotation_needed boolean NOT NULL DEFAULT false;
