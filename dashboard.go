package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"
)

//go:embed dashboard.html
var page []byte

var started = time.Now()

type readings struct {
	Connection         string
	Uploads, Downloads *int
}

type dashboard struct {
	mu      sync.Mutex
	sampled time.Time
	values  readings
}

// Share upstream reads across tabs. No login, timer changes or background polling.
func (g *gate) sample() readings {
	p := &g.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.sampled) < 15*time.Second {
		return p.values
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v := readings{Connection: "Unavailable"}
	var s status
	if g.call(ctx, "GET", g.endpoint, &s) == nil {
		switch {
		case *s.IsLoggedIn:
			v.Connection = "Online"
			if n, e := g.activeCount(ctx, "uploads"); e == nil {
				v.Uploads = &n
			}
			if n, e := g.activeCount(ctx, "downloads"); e == nil {
				v.Downloads = &n
			}
		case s.IsConnected || s.IsConnecting || s.IsLoggingIn || s.IsTransitioning:
			v.Connection = "Connecting"
		default:
			v.Connection = "Offline"
		}
	}
	p.values = v
	p.sampled = time.Now()
	return v
}

type snapshot struct {
	readings
	Uptime, Idle, Remaining, Since       int64
	Reason                               string
	WaitUploads, WaitDownloads, Filtered bool
}

func (g *gate) dashboardHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return
	}
	switch r.URL.Path {
	case "/proxy", "/proxy/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	case "/proxy/status":
		v := snapshot{readings: g.sample(), Idle: g.idle.Milliseconds(), Remaining: -1, Since: -1, WaitUploads: slices.Contains(g.waitFor, "uploads"), WaitDownloads: slices.Contains(g.waitFor, "downloads"), Filtered: g.match != nil}
		g.mu.Lock()
		v.Uptime = time.Since(started).Milliseconds()
		v.Reason = g.reason
		if !g.deadline.IsZero() {
			v.Remaining = max(0, time.Until(g.deadline).Milliseconds())
		}
		if !g.last.IsZero() {
			v.Since = time.Since(g.last).Milliseconds()
		}
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	default:
		http.NotFound(w, r)
	}
}
