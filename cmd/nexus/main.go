package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/0honus0/nexus-terminal/backend"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("APP_FAILED", "error", err.Error())
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func healthURL(host, port string) string {
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "::1"
		if ip.To4() != nil {
			host = "127.0.0.1"
		}
	}
	return (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, port), Path: "/healthz"}).String()
}

func healthcheck(host, port string) error {
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}
	resp, err := client.Get(healthURL(host, port))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		return errors.New("HTTP_NOT_READY")
	}
	return nil
}

func run() error {
	port, err := strconv.ParseUint(env("PORT", "9999"), 10, 16)
	if err != nil {
		return errors.New("HTTP_PORT_INVALID")
	}
	address, service := env("HOST", "127.0.0.1"), strconv.Itoa(int(port))
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "healthcheck" {
			return errors.New("ARGUMENT_INVALID")
		}
		return healthcheck(address, service)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	host := backend.Host{Directory: env("DATA_DIRECTORY", ".data"), PublicOrigin: os.Getenv("PUBLIC_ORIGIN"), StaticFiles: backend.StaticFiles()}
	var cfg net.ListenConfig
	listener, err := cfg.Listen(ctx, "tcp", net.JoinHostPort(address, service))
	if err != nil {
		return err
	}
	return host.Serve(ctx, listener)
}
