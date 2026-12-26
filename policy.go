package main

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type policy struct {
	reportConnected                       bool
	mode                                  string
	ui, search, download, browse, message bool
	limit                                 int
	mu                                    sync.Mutex
	history                               []decision
}
type decision struct {
	activity
	Decision string
	Count    uint64
}

func (g *gate) configurePolicy() error {
	p := &g.policy
	enabled, err := strconv.ParseBool(env("REPORT_CONNECTED", "true"))
	if err != nil {
		return fmt.Errorf("invalid REPORT_CONNECTED")
	}
	p.reportConnected = enabled
	p.mode = os.Getenv("ACTIVITY_MODE")
	if p.mode == "" {
		p.mode = "smart"
		if g.match != nil {
			p.mode = "custom"
		}
	}
	switch p.mode {
	case "smart", "all", "observe":
	case "custom":
		if g.match == nil {
			return fmt.Errorf("custom mode requires ACTIVITY_REGEX")
		}
	default:
		return fmt.Errorf("invalid ACTIVITY_MODE")
	}
	for k, v := range map[string]*bool{"WEB_UI": &p.ui, "SEARCH": &p.search, "DOWNLOAD": &p.download, "BROWSE": &p.browse, "MESSAGE": &p.message} {
		key := "WAKE_ON_" + k
		b, err := strconv.ParseBool(env(key, strconv.FormatBool(k != "WEB_UI")))
		if err != nil {
			return fmt.Errorf("invalid %s", key)
		}
		*v = b
	}
	n, err := strconv.Atoi(env("ACTIVITY_HISTORY_SIZE", "50"))
	if err != nil || n < 0 || n > 500 {
		return fmt.Errorf("ACTIVITY_HISTORY_SIZE must be 0 to 500")
	}
	p.limit = n
	return nil
}

func (p *policy) smart(r *http.Request) bool {
	path := strings.ToLower(strings.TrimSuffix(r.URL.EscapedPath(), "/"))
	if path == "" {
		return p.ui && r.Method == "GET" && strings.EqualFold(r.Header.Get("Sec-Fetch-Mode"), "navigate")
	}
	if !strings.HasPrefix(path, "/api/v0/") {
		return false
	}
	a := strings.Split(strings.TrimPrefix(path, "/api/v0/"), "/")
	post := r.Method == "POST"
	switch a[0] {
	case "searches":
		return p.search && post && len(a) == 1
	case "transfers":
		return p.download && post && len(a) == 3 && a[1] == "downloads" && a[2] != ""
	case "users":
		return p.browse && len(a) == 3 && a[1] != "" && ((r.Method == "GET" && (a[2] == "browse" || a[2] == "info")) || (post && a[2] == "directory"))
	case "conversations":
		return p.message && post && len(a) == 2 && a[1] != ""
	case "rooms":
		return p.message && post && len(a) >= 2 && a[1] == "joined" && (len(a) == 2 || (len(a) == 4 && a[3] == "messages"))
	}
	return false
}

func (g *gate) wake(r *http.Request) bool {
	switch g.mode {
	case "smart":
		return g.smart(r)
	case "all", "observe":
		return true
	default:
		return g.match == nil || g.match.MatchString(r.Method+" "+r.URL.Path)
	}
}

func (p *policy) record(a activity, label string) {
	if p.limit == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	a.At = time.Now()
	entry := decision{activity: a, Decision: label, Count: 1}
	for i, old := range p.history {
		if old.Action == a.Action && old.Decision == label && old.WouldIgnore == a.WouldIgnore {
			entry.Count += old.Count
			copy(p.history[i:], p.history[i+1:])
			p.history[len(p.history)-1] = entry
			return
		}
	}
	if len(p.history) == p.limit {
		copy(p.history, p.history[1:])
		p.history[len(p.history)-1] = entry
		return
	}
	p.history = append(p.history, entry)
}

// Let slskd authenticate explicit server commands before tracking their outcome.
func serverCommand(r *http.Request) bool {
	return (r.Method == "PUT" || r.Method == "DELETE") && strings.EqualFold(strings.TrimSuffix(r.URL.Path, "/"), "/api/v0/server")
}
func (g *gate) serverResponse(resp *http.Response) error {
	r := resp.Request
	if path := g.compatPath(r); path != "" && resp.StatusCode == http.StatusOK {
		return connectedResponse(resp, path)
	}
	if !serverCommand(r) || resp.StatusCode/100 != 2 {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	by := g.requestActivity(r)
	g.reason = ""
	if r.Method == "PUT" {
		by.At = time.Now()
		g.last = by.At
		g.connection = &by
		g.resetIdle(by)
		g.record(by, "Connect requested")
	} else {
		if g.timer != nil {
			g.timer.Stop()
		}
		g.deadline = time.Time{}
		g.daily.observe(time.Now(), false)
		g.record(by, "Disconnected")
	}
	g.panel.mu.Lock()
	g.panel.sampled = time.Time{}
	g.panel.mu.Unlock()
	g.notifyDashboard()
	return nil
}
