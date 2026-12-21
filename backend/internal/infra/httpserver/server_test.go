package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
)

func TestForceCloseWaitsForHandlerAfterSocketClose(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, listener, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-release
		}), 0)
	}()
	client := make(chan error, 1)
	go func() {
		res, err := http.Get("http://" + listener.Addr().String())
		if res != nil {
			res.Body.Close()
		}
		client <- err
	}()
	select {
	case <-entered:
	case err := <-client:
		t.Fatalf("request failed before handler: %v", err)
	}
	cancel()
	if err := <-client; err == nil {
		t.Fatal("socket was not closed")
	}
	select {
	case <-done:
		t.Fatal("returned with handler still running")
	default:
	}
	finish()
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown: %v", err)
	}
}
