package ws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestHeartbeatAndClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Accept(w, r, 128, nil)
		if err != nil {
			result <- err
			return
		}
		read := conn.CloseRead(ctx)
		result <- Ping(read, conn)
		Close(conn, websocket.StatusGoingAway, "SHUTDOWN")
	}))
	defer server.Close()
	client, _, err := websocket.Dial(ctx, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseNow()
	_, _, err = client.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("close handshake: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
