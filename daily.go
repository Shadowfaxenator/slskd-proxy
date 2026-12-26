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

// Credit the previous observed state up to this sample. Never extrapolate
// over a restart or extended loss of contact with the server.
func (d *dailyStats) observe(now time.Time, online bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if now.Before(d.last) {
		return
	}
	if d.days == nil {
		d.days = make(map[string]time.Duration)
	}
	day := now.Format(time.DateOnly)
	if _, ok := d.days[day]; !ok {
		d.days[day] = 0
		d.dirty = true
		cutoff := now.AddDate(0, 0, -29).Format(time.DateOnly)
		for date := range d.days {
			if date < cutoff || date > day {
				delete(d.days, date)
			}
		}
	}
	if d.online && now.Sub(d.last) <= 75*time.Second {
		start := d.last
		if start.Format(time.DateOnly) != day {
			midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			d.days[start.Format(time.DateOnly)] += midnight.Sub(start)
			start = midnight
		}
		d.days[day] += now.Sub(start)
		d.dirty = true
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

// One shared monitor for all dashboards. A connection event may precede
// authentication, so check again briefly without trusting the event payload.
func (g *gate) monitorSession(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var retry <-chan time.Time
	remaining := 0
	ticks := 0
	g.refreshSession()
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.sessionEvents:
			remaining = 4
		case <-retry:
			remaining--
		case <-ticker.C:
			ticks++
			if retry != nil || (ticks < 15 && g.panel.viewers.Load() == 0) {
				continue
			}
		}
		ticks = 0
		g.refreshSession()
		retry = nil
		if remaining > 0 {
			retry = time.After(500 * time.Millisecond)
		}
	}
}

func (g *gate) refreshSession() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.checkSession()
	p := &g.panel
	p.mu.Lock()
	if !p.sampled.IsZero() && p.values.Connection != state {
		p.sampled = time.Time{}
		g.notifyDashboard()
	}
	p.mu.Unlock()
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
	g.panel.mu.Lock()
	g.panel.sampled = time.Time{}
	g.panel.mu.Unlock()
	g.notifyDashboard()
	return state
}
