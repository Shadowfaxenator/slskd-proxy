package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

type gate struct {
	pollInterval  time.Duration
	sessionEvents chan string
	daily         dailyStats
	policy
	changed chan struct{}

	connection, reset *activity
	last              time.Time
	reason            string
	panel             dashboard
	waitFor           []string
	mu                sync.Mutex
	endpoint, key     string
	idle              time.Duration
	timer             *time.Timer
	deadline          time.Time
	match             *regexp.Regexp
	next              http.Handler
}

var control = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type status struct {
	IsLoggedIn                                              *bool
	IsConnected, IsConnecting, IsLoggingIn, IsTransitioning bool
}

func (g *gate) call(ctx context.Context, method, endpoint string, out any) error {
	var body io.Reader
	if method == "DELETE" {
		body = strings.NewReader(`""`)
	}
	r, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	r.Header.Set("X-API-Key", g.key)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := control.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s", method, r.URL.Path, resp.Status)
	}
	if out != nil {
		if err = json.NewDecoder(resp.Body).Decode(out); err != nil {
			return err
		}
		if s, ok := out.(*status); ok && s.IsLoggedIn == nil {
			return fmt.Errorf("missing isLoggedIn")
		}
	}
	if s, ok := out.(*status); ok {
		g.daily.observe(time.Now(), *s.IsLoggedIn)
	} else if method == "DELETE" && endpoint == g.endpoint {
		g.daily.observe(time.Now(), false)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

// Serialize transitions only. Never hold the lock while proxying traffic.
func (g *gate) ensure(parent context.Context, by activity) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last = time.Now()
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	sent := false
	for {
		var s status
		if err := g.call(ctx, "GET", g.endpoint, &s); err != nil {
			return err
		}
		if *s.IsLoggedIn {
			if sent {
				g.panel.sampled = time.Time{}
			}
			g.reason = ""
			g.resetIdle(by)
			label := "Timer reset"
			if sent {
				label = "Connected"
			}
			if by.Action == "Dashboard connect" {
				label = "Manual connect"
			}
			g.record(by, label)
			return nil
		}
		if !sent && !s.IsConnected && !s.IsConnecting && !s.IsLoggingIn && !s.IsTransitioning {
			g.reason = ""
			event := by
			event.At = time.Now()
			g.connection = &event
			g.resetIdle(by) // A cancelled PUT may still complete upstream.
			if err := g.call(ctx, "PUT", g.endpoint, nil); err != nil {
				return err
			}
			sent = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Automatic retry timers must preserve the last user activity.
func (g *gate) resetIdle(by activity) {
	by.At = time.Now()
	g.reset = &by
	g.arm(g.idle)
}

func (g *gate) arm(d time.Duration) {
	g.notifyDashboard()
	g.deadline = time.Now().Add(d)
	if g.timer == nil {
		g.timer = time.AfterFunc(d, g.expire)
	} else {
		g.timer.Reset(d)
	}
}
func (g *gate) expire() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.deadline.IsZero() || time.Now().Before(g.deadline) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, direction := range g.waitFor {
		busy, err := g.transferring(ctx, direction)
		if err != nil || busy {
			g.reason = "Waiting for " + direction
			if err != nil {
				g.reason = "Could not check " + direction
				log.Printf("cannot check %s: %v, retrying in 30s", direction, err)
			}
			g.arm(30 * time.Second)
			return
		}
	}
	if err := g.call(ctx, "DELETE", g.endpoint, nil); err != nil {
		g.reason = "Disconnect failed"
		log.Printf("disconnect failed: %v, retrying in 30s", err)
		g.arm(30 * time.Second)
		return
	}
	g.reason = ""
	g.deadline = time.Time{}
	g.panel.sampled = time.Time{}
	g.notifyDashboard()
	log.Print("idle timeout: disconnected")
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/proxy" || strings.HasPrefix(r.URL.Path, "/proxy/") {
		g.dashboardHTTP(w, r)
		return
	}
	if serverCommand(r) {
		g.next.ServeHTTP(w, r)
		return
	}
	if !g.wake(r) {
		g.record(g.requestActivity(r), "Passive")
	} else {
		if err := g.ensure(r.Context(), g.requestActivity(r)); err != nil {
			g.record(g.requestActivity(r), "Login failed")
			log.Printf("login check: %v", err)
			http.Error(w, "slskd login unavailable", http.StatusBadGateway)
			return
		}
	}
	g.next.ServeHTTP(w, r)
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func main() {
	u, err := url.Parse(env("SLSKD_URL", "http://127.0.0.1:5030"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		log.Fatal("invalid SLSKD_URL")
	}
	idle, err := time.ParseDuration(env("IDLE_TIMEOUT", "60m"))
	if err != nil || idle <= 0 {
		log.Fatal("invalid IDLE_TIMEOUT")
	}
	g := &gate{endpoint: strings.TrimRight(u.String(), "/") + "/api/v0/server", key: os.Getenv("SLSKD_API_KEY"), idle: idle}
	g.waitFor = transferChecks()
	if g.key == "" {
		log.Fatal("set SLSKD_API_KEY")
	}
	if pattern := os.Getenv("ACTIVITY_REGEX"); pattern != "" {
		g.match, err = regexp.Compile(pattern)
		if err != nil {
			log.Fatal(err)
		}
	}
	if err := g.configurePolicy(); err != nil {
		log.Fatal(err)
	}
	g.next = &httputil.ReverseProxy{ModifyResponse: g.serverResponse, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(u)
		p.SetXForwarded()
		if g.compatPath(p.In) != "" {
			p.Out.Header.Set("Accept-Encoding", "identity")
			p.Out.Header.Del("If-None-Match")
			p.Out.Header.Del("If-Modified-Since")
		}
	}}
	g.pollInterval, err = time.ParseDuration(env("STATUS_POLL_INTERVAL", "15m"))
	if err != nil || g.pollInterval < 0 {
		log.Fatal("invalid STATUS_POLL_INTERVAL")
	}
	g.sessionEvents = make(chan string, 1)
	s := http.Server{Addr: env("LISTEN", "127.0.0.1:8080"), Handler: withEmail(g), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	if zone := os.Getenv("TZ"); zone != "" {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			log.Fatal("invalid TZ")
		}
		time.Local = loc
	}
	g.daily.load(os.Getenv("STATS_FILE"))
	go g.monitorSession(context.Background())
	log.Print("listening on ", s.Addr)
	log.Fatal(s.ListenAndServe())
}
