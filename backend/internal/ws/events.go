package ws

import (
	"time"

	"github.com/google/uuid"
)

const (
	EventSyncStarted       = "mail.sync.started"
	EventSyncCompleted     = "mail.sync.completed"
	EventSyncFailed        = "mail.sync.failed"
	EventMessageNew        = "mail.message.new"
	EventMessageUpdated    = "mail.message.updated"
	EventConnectionChanged = "mail.connection.changed"
)

type Envelope struct {
	Type      string    `json:"type"`
	AccountID uuid.UUID `json:"account_id,omitempty"`
	Timestamp int64     `json:"timestamp"`
	Payload   any       `json:"payload,omitempty"`
}

// EventEmitter lets imap / smtp / account modules push realtime events without import cycles.
type EventEmitter interface {
	Emit(userID, accountID uuid.UUID, eventType string, payload any)
}

type NoopEmitter struct{}

func (NoopEmitter) Emit(uuid.UUID, uuid.UUID, string, any) {}

func newEnvelope(accountID uuid.UUID, eventType string, payload any) Envelope {
	return Envelope{
		Type:      eventType,
		AccountID: accountID,
		Timestamp: time.Now().UnixMilli(),
		Payload:   payload,
	}
}
