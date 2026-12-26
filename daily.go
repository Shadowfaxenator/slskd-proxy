package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"
	_ "time/tzdata"
)

type dailyStats struct {
	mu     sync.Mutex
	days   map[string]time.Duration
	last   time.Time
	online bool
	file   string
	dirty  bool
	saved  time.Time
}

type dailyView struct {
	TodayMS, AverageMS int64
	DaysObserved       int
	TimeZone           string
}

func (d *dailyStats) load(path string) {
	d.file = path
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil || json.Unmarshal(raw, &d.days) != nil {
		log.Print("Cannot load daily totals. Tracking in memory only.")
		d.file = ""
		d.days = nil
	}
}

// Accumulate elapsed time between confirmed transitions. A local checkpoint
// advances a running session without network requests or crediting downtime.
func (d *dailyStats) observe(now time.Time, online bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.advance(now, online)
}

func (d *dailyStats) checkpoint(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.last.IsZero() {
		d.advance(now, d.online)
	}
}

func (d *dailyStats) advance(now time.Time, online bool) {
	if now.Before(d.last) {
		return
	}
	if d.days == nil {
		d.days = make(map[string]time.Duration)
	}
	day := now.Format(time.DateOnly)
	cutoff := now.AddDate(0, 0, -29)
	first := time.Date(cutoff.Year(), cutoff.Month(), cutoff.Day(), 0, 0, 0, 0, now.Location())
	if !d.last.IsZero() {
		start := d.last
		if start.Before(first) {
			start = first
		}
		for start.Before(now) {
			next := time.Date(start.Year(), start.Month(), start.Day()+1, 0, 0, 0, 0, start.Location())
			if next.After(now) || !next.After(start) {
				next = now
			}
			key := start.Format(time.DateOnly)
			if d.online {
				d.days[key] += next.Sub(start)
				d.dirty = true
			} else if _, ok := d.days[key]; !ok {
				d.days[key] = 0
				d.dirty = true
			}
			start = next
		}
	}
	if _, ok := d.days[day]; !ok {
		d.days[day] = 0
		d.dirty = true
		oldest := first.Format(time.DateOnly)
		for date := range d.days {
			if date < oldest || date > day {
				delete(d.days, date)
			}
		}
	}
	changed := online != d.online
	d.last, d.online = now, online
	if d.file != "" && d.dirty && (changed || now.Sub(d.saved) >= 5*time.Minute) {
		raw, err := json.Marshal(d.days)
		if err == nil {
			err = os.WriteFile(d.file+".tmp", raw, 0600)
		}
		if err == nil {
			err = os.Rename(d.file+".tmp", d.file)
		}
		if err != nil {
			log.Print("Cannot persist daily totals. Check volume permissions.")
		}
		d.saved = now
		d.dirty = err != nil
	}
}

func (d *dailyStats) view(now time.Time) dailyView {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.last.IsZero() {
		d.advance(now, d.online)
	}
	v := dailyView{TimeZone: now.Location().String()}
	day := now.Format(time.DateOnly)
	cutoff := now.AddDate(0, 0, -29).Format(time.DateOnly)
	var total time.Duration
	for key, n := range d.days {
		if key < cutoff || key > day {
			continue
		}
		total += n
		v.DaysObserved++
		if key == day {
			v.TodayMS = n.Milliseconds()
		}
	}
	if v.DaysObserved > 0 {
		v.AverageMS = total.Milliseconds() / int64(v.DaysObserved)
	}
	return v
}

// A nil fallback channel disables periodic network checks.
func (g *gate) monitorSession(ctx context.Context) {
	var fallback <-chan time.Time
	if g.pollInterval > 0 {
		ticker := time.NewTicker(g.pollInterval)
		defer ticker.Stop()
		fallback = ticker.C
	}
	save := time.NewTicker(5 * time.Minute)
	defer save.Stop()
	var retry <-chan time.Time
	target := ""
	remaining := 0
	g.refreshSession()
	for {
		select {
		case <-ctx.Done():
			return
		case <-save.C:
			g.daily.checkpoint(time.Now())
			continue
		case event := <-g.sessionEvents:
			target = "Offline"
			if event == "SoulseekClientConnected" {
				target = "Online"
			}
			remaining = 4
		case <-retry:
			remaining--
		case <-fallback:
		}
		state := g.refreshSession()
		retry = nil
		if remaining > 0 && state != target {
			retry = time.After(500 * time.Millisecond)
		} else {
			remaining = 0
		}
	}
}

func (g *gate) refreshSession() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.checkSession()
	p := &g.panel

	if !p.sampled.IsZero() && p.values.Connection != state {
		p.sampled = time.Time{}
		g.notifyDashboard()
	}

	return state
}

// Caller holds g.mu so only a fresh, real login state can change the timer.
// Repeated observations must leave existing idle and transfer deadlines alone.
func (g *gate) checkSession() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var s status
	if g.call(ctx, http.MethodGet, g.endpoint, &s) != nil {
		return "Unavailable"
	}
	state := "Offline"
	if *s.IsLoggedIn {
		state = "Online"
		if !g.deadline.IsZero() {
			return state
		}
		by := activity{At: time.Now(), Action: "Existing login detected"}
		g.connection = &by
		g.reason = ""
		g.resetIdle(by)
		g.record(by, "Timer started")
	} else {
		if s.IsConnected || s.IsConnecting || s.IsLoggingIn || s.IsTransitioning {
			return "Connecting"
		}
		if g.deadline.IsZero() {
			return state
		}
		if g.timer != nil {
			g.timer.Stop()
		}
		g.deadline = time.Time{}
		g.reason = ""
		g.record(activity{Action: "Logout detected"}, "Timer stopped")
	}
	g.panel.sampled = time.Time{}
	g.notifyDashboard()
	return state
}
