package ws

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestHub_TicketSingleUse(t *testing.T) {
	hub := NewHub([]string{"http://localhost:5180"}, nil)
	uid := uuid.New()

	ticket, err := hub.IssueTicket(uid)
	if err != nil || ticket == "" {
		t.Fatalf("IssueTicket failed: %v", err)
	}

	got, ok := hub.consumeTicket(ticket)
	if !ok || got != uid {
		t.Fatalf("first consume failed: ok=%v got=%v want=%v", ok, got, uid)
	}

	// A second consume must be rejected.
	if _, ok := hub.consumeTicket(ticket); ok {
		t.Fatal("expected ticket to be single-use")
	}
}

func TestHub_EmitPerUserIsolation(t *testing.T) {
	hub := NewHub(nil, nil)
	userA := uuid.New()
	userB := uuid.New()
	accID := uuid.New()

	clientA := &client{hub: hub, userID: userA, send: make(chan []byte, 4)}
	clientB := &client{hub: hub, userID: userB, send: make(chan []byte, 4)}
	hub.register(clientA)
	hub.register(clientB)

	hub.Emit(userA, accID, EventSyncCompleted, map[string]any{"folder": "INBOX"})

	select {
	case raw := <-clientA.send:
		var env Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		if env.Type != EventSyncCompleted || env.AccountID != accID {
			t.Fatalf("unexpected envelope: %+v", env)
		}
	default:
		t.Fatal("expected userA to receive event")
	}

	select {
	case <-clientB.send:
		t.Fatal("userB must not receive userA's event")
	default:
	}
}
