package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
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
	viewers atomic.Int32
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
	dailyView
	Mode                   string
	History                []decision
	HistoryLimit           int
	LastConnect, LastReset *activity
	readings
	Uptime, Idle, Remaining, Since       int64
	Reason                               string
	WaitUploads, WaitDownloads, Filtered bool
}

func (g *gate) dashboardHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.URL.Path == "/proxy/connect" || r.URL.Path == "/proxy/disconnect" {
		g.dashboardAction(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return
	}
	switch r.URL.Path {
	case "/proxy", "/proxy/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	case "/proxy/events":
		g.stream(w, r)
	case "/proxy/status":
		v, _ := g.snapshot(false)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	default:
		http.NotFound(w, r)
	}
}

func (g *gate) dashboardAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	action := r.URL.Path[len("/proxy/"):]
	if r.Header.Get("X-Proxy-Action") != action || http.NewCrossOriginProtection().Check(r) != nil {
		w.WriteHeader(403)
		return
	}
	var err error
	if action == "connect" {
		err = g.ensure(r.Context(), g.requestActivity(r))
	} else {
		g.mu.Lock()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		err = g.call(ctx, "DELETE", g.endpoint, nil)
		cancel()
		if err == nil {
			if g.timer != nil {
				g.timer.Stop()
			}
			by := g.requestActivity(r)
			by.Action = "Dashboard disconnect"
			by.WouldIgnore = false
			g.record(by, "Disconnected")
			g.deadline = time.Time{}
			g.reason = ""
		}
		g.mu.Unlock()
	}
	g.panel.mu.Lock()
	g.panel.sampled = time.Time{}
	g.panel.mu.Unlock()
	g.mu.Lock()
	g.notifyDashboard()
	g.mu.Unlock()
	if err != nil {
		log.Printf("dashboard %s: %v", action, err)
		w.WriteHeader(502)
		return
	}
	w.WriteHeader(204)
}

func (g *gate) snapshot(subscribe bool) (snapshot, <-chan struct{}) {
	v := snapshot{readings: g.sample(), Idle: g.idle.Milliseconds(), Remaining: -1, Since: -1, WaitUploads: slices.Contains(g.waitFor, "uploads"), WaitDownloads: slices.Contains(g.waitFor, "downloads"), Filtered: g.mode == "smart" || g.mode == "custom", Mode: g.mode, HistoryLimit: g.limit}
	g.mu.Lock()
	// A dashboard sample can discover an external login before the next poll.
	// Verify under the session lock instead of trusting a cached reading.
	if v.Connection == "Online" && g.deadline.IsZero() {
		g.checkSession()
	}
	g.policy.mu.Lock()
	v.History = slices.Clone(g.history)
	g.policy.mu.Unlock()
	v.dailyView = g.daily.view(time.Now())
	v.Uptime = time.Since(started).Milliseconds()
	v.LastConnect, v.LastReset = g.connection, g.reset
	v.Reason = g.reason
	if !g.deadline.IsZero() {
		v.Remaining = max(0, time.Until(g.deadline).Milliseconds())
	}
	if !g.last.IsZero() {
		v.Since = time.Since(g.last).Milliseconds()
	}
	if subscribe && g.changed == nil {
		g.changed = make(chan struct{})
	}
	changed := g.changed
	g.mu.Unlock()
	return v, changed

}

// Called with g.mu held. One notification wakes all current subscribers.
func (g *gate) notifyDashboard() {
	if g.changed != nil {
		close(g.changed)
		g.changed = nil
	}
}

func (g *gate) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	if r.Method == "HEAD" {
		return
	}
	g.panel.viewers.Add(1)
	defer g.panel.viewers.Add(-1)
	ctrl := http.NewResponseController(w)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		v, changed := g.snapshot(true)
		payload, err := json.Marshal(v)
		if err != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err = fmt.Fprintf(w, "data: %s\n\n", payload); err != nil || ctrl.Flush() != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Time{})
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-changed:
			// Coalesce bursts from asset requests.
			select {
			case <-r.Context().Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
}
