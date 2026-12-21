// Package ws handles the shared WebSocket transport. Callers own admission,
// message formats, queueing, and the lifetime of each upgraded connection.
package ws

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

const (
	PingInterval = 15 * time.Second
	WriteTimeout = 5 * time.Second
)

// Accept requires a request that has passed the HTTP origin and access policy.
// Keep the library's own origin validation enabled as well.
func Accept(w http.ResponseWriter, r *http.Request, limit int64, options *websocket.AcceptOptions) (*websocket.Conn, error) {
	conn, err := websocket.Accept(w, r, options)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(limit)
	return conn, nil
}

// Ping runs while a separate reader handles the peer's pong.
func Ping(ctx context.Context, conn *websocket.Conn) error {
	deadline, cancel := context.WithTimeout(ctx, WriteTimeout)
	defer cancel()
	return conn.Ping(deadline)
}

// Close never sends a reserved abnormal-closure code to the peer.
func Close(conn *websocket.Conn, code websocket.StatusCode, reason string) {
	if code != websocket.StatusAbnormalClosure {
		conn.Close(code, reason)
	}
	conn.CloseNow()
}
