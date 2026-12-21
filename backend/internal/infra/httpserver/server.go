package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// Serve cancels request contexts and drains accepted connections on either
// shutdown or listener failure. Resource owners remain alive until it returns.
func Serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	return serve(ctx, listener, handler, 8*time.Second)
}

func serve(ctx context.Context, listener net.Listener, handler http.Handler, grace time.Duration) (err error) {
	requests, stop := context.WithCancel(ctx)
	defer stop()
	// Serve reports StateNew synchronously before dispatching each connection.
	// Close interrupts I/O but StateClosed comes only after the handler returns.
	// Upgraded connections are drained separately by their owners.
	var connections sync.WaitGroup
	srv := &http.Server{
		ConnState: func(_ net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				connections.Add(1)
			case http.StateClosed, http.StateHijacked:
				connections.Done()
			}
		},
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       90 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 << 10,
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
	ready := make(chan error, 1)
	go func() { ready <- srv.Serve(listener) }()
	select {
	case err = <-ready:
		ready = nil
	case <-ctx.Done():
	}
	// A listener failure leaves accepted connections alive. Signal the
	// handlers and drain them before closing any of their dependencies.
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if e := srv.Shutdown(shutdown); e != nil {
		err = errors.Join(err, e, srv.Close())
	}
	if ready != nil {
		if e := <-ready; !errors.Is(e, http.ErrServerClosed) {
			err = errors.Join(err, e)
		}
	}
	// No StateNew callbacks can race Wait once Serve has returned.
	connections.Wait()
	return err
}
