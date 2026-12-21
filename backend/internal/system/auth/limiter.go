package auth

import (
	"fmt"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
)

const (
	passwordAttempts = 10
	maxClients       = 4096
)

type attempts struct {
	count int
	reset time.Time
}

type rateLimiter struct {
	mu      sync.Mutex
	clients map[netip.Addr]attempts
	sweep   time.Time
}

func (l *rateLimiter) allow(w http.ResponseWriter, r *http.Request) bool {
	// 只采用服务端确认的对端地址，IPv6 按 /56 计数。
	addr, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := addr.Addr().Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 56).Masked().Addr()
	}
	now := time.Now()
	remaining, reset := l.attempt(ip, now)
	seconds := int((reset.Sub(now) + time.Second - 1) / time.Second)
	w.Header().Set("RateLimit", fmt.Sprintf(`"10-in-1min"; r=%d; t=%d`, max(remaining, 0), seconds))
	if remaining < 0 {
		w.Header().Set("Retry-After", fmt.Sprint(seconds))
		httpserver.Fail(w, http.StatusTooManyRequests, "AUTH_RATE_LIMITED")
		return false
	}
	return true
}

func (l *rateLimiter) attempt(ip netip.Addr, now time.Time) (int, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clients == nil {
		l.clients = make(map[netip.Addr]attempts)
	}
	if !now.Before(l.sweep) {
		for addr, client := range l.clients {
			if !now.Before(client.reset) {
				delete(l.clients, addr)
			}
		}
		l.sweep = now.Add(time.Minute)
	}
	client, known := l.clients[ip]
	if !known && len(l.clients) >= maxClients {
		return -1, l.sweep
	}
	if !now.Before(client.reset) {
		client = attempts{reset: now.Add(time.Minute)}
	}
	client.count++
	l.clients[ip] = client
	return passwordAttempts - client.count, client.reset
}
