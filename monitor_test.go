package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestMonitorTraffic(t *testing.T) {
	for _, interval := range []time.Duration{0, 40 * time.Millisecond} {
		var reads atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reads.Add(1)
			fmt.Fprint(w, `{"isLoggedIn":false}`)
		}))
		g := gate{endpoint: srv.URL + "/server", pollInterval: interval}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); g.monitorSession(ctx) }()
		time.Sleep(200 * time.Millisecond)
		cancel()
		<-done
		if interval == 0 && reads.Load() != 1 || interval != 0 && reads.Load() < 2 {
			t.Fatal(interval, reads.Load())
		}
		g.snapshotWithRefresh(true, true)
		n := reads.Load()
		g.panel.sampled = time.Now().Add(-time.Hour)
		for range 5 {
			g.snapshot(true)
		}
		if reads.Load() != n {
			t.Fatal("stream heartbeat made network requests")
		}
		g.snapshotWithRefresh(false, true)
		if reads.Load() != n+1 {
			t.Fatal("refresh did not verify session")
		}
		srv.Close()
	}
}

func TestMultiDaySession(t *testing.T) {
	var d dailyStats
	start := time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC)
	d.observe(start, true)
	d.checkpoint(start.Add(2 * time.Hour))
	v := d.view(start.Add(26 * time.Hour))
	if v.TodayMS != 3600000 || v.DaysObserved != 3 || v.AverageMS != 31200000 {
		t.Fatal(v)
	}
	d.observe(start.Add(27*time.Hour), false)
	if v = d.view(start.Add(28 * time.Hour)); v.TodayMS != 7200000 {
		t.Fatal(v)
	}
}
