package main

import (
	"net"
	"net/http"
	"testing"
)

func TestHealthURL(t *testing.T) {
	for host, want := range map[string]string{
		"0.0.0.0": "127.0.0.1", "::": "[::1]", "::1": "[::1]", "0:0:0:0:0:0:0:0": "[::1]",
		"127.0.0.2": "127.0.0.2", "localhost": "localhost", "fe80::1%eth0": "[fe80::1%25eth0]",
	} {
		if got := healthURL(host, "1234"); got != "http://"+want+":1234/healthz" {
			t.Errorf("host %q got %s", host, got)
		}
	}
}

func TestIPv6Healthcheck(t *testing.T) {
	l, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 unavailable: %v", err)
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go srv.Serve(l)
	defer srv.Close()
	_, port, err := net.SplitHostPort(l.Addr().String())
	must(t, err)
	for _, host := range []string{"::1", "::"} {
		must(t, healthcheck(host, port))
	}
}
