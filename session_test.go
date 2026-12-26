package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestExternalSession(t *testing.T) {
	var state atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("monitor tried to change connection")
		}
		if r.URL.Path != "/api/v0/server" {
			fmt.Fprint(w, "[]")
			return
		}
		if state.Load() == 2 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, `{"isLoggedIn":%t,"isConnecting":%t}`, state.Load() == 1, state.Load() == 3)
	}))
	defer srv.Close()
	g := gate{idle: time.Hour, endpoint: srv.URL + "/api/v0/server"}
	defer func() {
		if g.timer != nil {
			g.timer.Stop()
		}
	}()
	poll := func() { g.mu.Lock(); defer g.mu.Unlock(); g.checkSession() }
	state.Store(1)
	poll()
	first := g.deadline
	if time.Until(first) < 59*time.Minute || g.timer == nil || !g.last.IsZero() {
		t.Fatal("missing startup timer or invented request")
	}
	poll()
	if g.deadline != first {
		t.Fatal("poll extended deadline")
	}
	g.mu.Lock()
	g.reason = "Waiting for uploads"
	g.arm(30 * time.Second)
	retry := g.deadline
	g.mu.Unlock()
	for _, s := range []int32{1, 2, 3} {
		state.Store(s)
		poll()
		if g.deadline != retry || g.reason == "" {
			t.Fatal("lost transfer retry")
		}
	}
	state.Store(0)
	poll()
	if !g.deadline.IsZero() || g.reason != "" || g.timer.Stop() {
		t.Fatal("logout did not stop timer")
	}
	state.Store(1)
	v, _ := g.snapshot(false)
	if v.Remaining <= 0 || v.Connection != "Online" || v.LastReset.Action != "Existing login detected" {
		t.Fatal(v)
	}
}
