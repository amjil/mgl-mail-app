package ws

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/amjil/mgl-mail/backend/internal/auth"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = 25 * time.Second
	maxMessageSize = 4096
	sendBufferSize = 64
	ticketTTL      = 30 * time.Second
)

type ticketEntry struct {
	userID    uuid.UUID
	expiresAt time.Time
}

type client struct {
	hub    *Hub
	userID uuid.UUID
	conn   *websocket.Conn
	send   chan []byte
}

type Hub struct {
	allowedOrigins map[string]struct{}
	authSvc        *auth.Service
	upgrader       websocket.Upgrader

	mu      sync.RWMutex
	clients map[uuid.UUID]map[*client]struct{}

	ticketMu sync.Mutex
	tickets  map[string]ticketEntry
}

func NewHub(allowedOrigins []string, authSvc *auth.Service) *Hub {
	origins := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		origins[strings.ToLower(strings.TrimRight(o, "/"))] = struct{}{}
	}
	h := &Hub{
		allowedOrigins: origins,
		authSvc:        authSvc,
		clients:        make(map[uuid.UUID]map[*client]struct{}),
		tickets:        make(map[string]ticketEntry),
	}
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:  2048,
		WriteBufferSize: 4096,
		CheckOrigin:     h.checkOrigin,
	}
	return h
}

func (h *Hub) checkOrigin(r *http.Request) bool {
	origin := strings.ToLower(strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/"))
	if origin == "" {
		// Non-browser clients (CLI / health probes) omit the Origin header.
		return true
	}
	_, ok := h.allowedOrigins[origin]
	return ok
}

// StartCleaner periodically removes unused expired WS tickets.
func (h *Hub) StartCleaner(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				h.CloseAll()
				return
			case <-ticker.C:
				h.pruneTickets()
			}
		}
	}()
}

func (h *Hub) pruneTickets() {
	now := time.Now()
	h.ticketMu.Lock()
	for k, v := range h.tickets {
		if now.After(v.expiresAt) {
			delete(h.tickets, k)
		}
	}
	h.ticketMu.Unlock()
}

// IssueTicket creates a single-use WebSocket handshake ticket valid for 30 seconds.
func (h *Hub) IssueTicket(userID uuid.UUID) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	h.ticketMu.Lock()
	h.tickets[code] = ticketEntry{
		userID:    userID,
		expiresAt: time.Now().Add(ticketTTL),
	}
	h.ticketMu.Unlock()
	return code, nil
}

func (h *Hub) consumeTicket(code string) (uuid.UUID, bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return uuid.Nil, false
	}
	h.ticketMu.Lock()
	entry, ok := h.tickets[code]
	if ok {
		delete(h.tickets, code)
	}
	h.ticketMu.Unlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return uuid.Nil, false
	}
	return entry.userID, true
}

// HandleIssueTicket serves POST /api/ws/ticket (Bearer auth required).
func (h *Hub) HandleIssueTicket(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	ticket, err := h.IssueTicket(u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "failed to issue ws ticket")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":         true,
		"ticket":     ticket,
		"expires_in": int(ticketTTL.Seconds()),
	})
}

// HandleServeWS serves GET /ws?ticket=... and also accepts Authorization: Bearer for non-browser clients.
func (h *Hub) HandleServeWS(w http.ResponseWriter, r *http.Request) {
	var userID uuid.UUID

	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		uid, ok := h.consumeTicket(ticket)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "invalid_ticket", "invalid or expired ws ticket")
			return
		}
		userID = uid
	} else if hdr := strings.TrimSpace(r.Header.Get("Authorization")); len(hdr) >= 8 && strings.EqualFold(hdr[:7], "Bearer ") && h.authSvc != nil {
		u, err := h.authSvc.AuthenticateBearer(r.Context(), strings.TrimSpace(hdr[7:]))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "invalid bearer token")
			return
		}
		userID = u.ID
	} else {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "missing ws ticket")
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	// Clear default http.Server deadlines; heartbeat logic takes over.
	_ = conn.SetWriteDeadline(time.Time{})
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))

	c := &client{
		hub:    h,
		userID: userID,
		conn:   conn,
		send:   make(chan []byte, sendBufferSize),
	}
	h.register(c)
	go c.writePump()
	go c.readPump()
}

func (h *Hub) register(c *client) {
	h.mu.Lock()
	set, ok := h.clients[c.userID]
	if !ok {
		set = make(map[*client]struct{})
		h.clients[c.userID] = set
	}
	set[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) unregister(c *client) {
	h.mu.Lock()
	if set, ok := h.clients[c.userID]; ok {
		if _, exists := set[c]; exists {
			delete(set, c)
			close(c.send)
		}
		if len(set) == 0 {
			delete(h.clients, c.userID)
		}
	}
	h.mu.Unlock()
}

// Emit broadcasts an event to all active tabs of the given user without blocking IMAP/SMTP.
func (h *Hub) Emit(userID, accountID uuid.UUID, eventType string, payload any) {
	data, err := json.Marshal(newEnvelope(accountID, eventType, payload))
	if err != nil {
		return
	}

	h.mu.RLock()
	set := h.clients[userID]
	for c := range set {
		select {
		case c.send <- data:
		default:
			// Drop the event if the client is too slow so core sync is not blocked.
		}
	}
	h.mu.RUnlock()
}

func (h *Hub) CloseAll() {
	h.mu.Lock()
	all := make([]*client, 0)
	for _, set := range h.clients {
		for c := range set {
			all = append(all, c)
		}
	}
	h.clients = make(map[uuid.UUID]map[*client]struct{})
	h.mu.Unlock()

	for _, c := range all {
		close(c.send)
		_ = c.conn.Close()
	}
}

func (c *client) readPump() {
	defer func() {
		c.hub.unregister(c)
		_ = c.conn.Close()
	}()
	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		// Accept application-level ping from clients.
		if strings.TrimSpace(string(msg)) == "ping" {
			select {
			case c.send <- []byte(`{"type":"pong"}`):
			default:
			}
		}
	}
}

func (c *client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":    false,
		"code":  code,
		"error": msg,
	})
}
