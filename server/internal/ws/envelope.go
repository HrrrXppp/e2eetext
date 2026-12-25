package ws

import (
	"encoding/json"
	"time"
)

// EnvelopeVersion is the schema version of the SNS message body.
const EnvelopeVersion = 1

// Envelope is the SNS message body: one per target user and event. Data is
// exactly the frame the socket carries, so the WS service forwards it unchanged.
// It holds IDs and counts only, never message text or keys.
type Envelope struct {
	V       int             `json:"v"`
	Type    string          `json:"type"`
	UserID  string          `json:"userId"`
	EventID string          `json:"eventId"`
	TS      time.Time       `json:"ts"`
	Data    json.RawMessage `json:"data"`
}
