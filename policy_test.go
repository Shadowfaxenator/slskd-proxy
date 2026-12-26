package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSmartPolicy(t *testing.T) {
	g := &gate{}
	t.Setenv("ACTIVITY_MODE", "smart")
	t.Setenv("ACTIVITY_HISTORY_SIZE", "2")
	if err := g.configurePolicy(); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"GET /", "GET /favicon.ico", "GET /api/v0/options", "GET /api/v0/server", "GET /api/v0/searches", "GET /api/v0/searches/id/responses", "GET /api/v0/transfers/downloads", "GET /api/v0/users/a/browse/status", "POST /hub/negotiate", "PUT /api/v0/shares", "GET /api/v0/conversations/a", "GET /api/v0/users/a/status"} {
		m, path, _ := strings.Cut(u, " ")
		r := httptest.NewRequest(m, path, nil)
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		if g.wake(r) {
			t.Error(u)
		}
	}
	for _, u := range []string{"POST /api/v0/searches/?x=y", "POST /api/v0/transfers/downloads/a", "POST /api/v0/transfers/downloads/batches", "GET /api/v0/users/a/browse", "GET /api/v0/users/a/info", "POST /api/v0/users/a/directory", "POST /api/v0/conversations/a", "POST /api/v0/rooms/joined", "POST /api/v0/rooms/joined/name/messages"} {
		m, path, _ := strings.Cut(u, " ")
		if !g.wake(httptest.NewRequest(m, path, nil)) {
			t.Error(u)
		}
	}
	g.ui = true
	r := httptest.NewRequest("GET", "/", nil)
	if g.wake(r) {
		t.Fatal("probe woke server")
	}
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	if !g.wake(r) {
		t.Fatal("navigation")
	}
	g.mode = "observe"
	g.ui = false
	if !g.wake(r) || !g.requestActivity(r).WouldIgnore {
		t.Fatal("observe")
	}
	g.mode = "all"
	if !g.wake(r) {
		t.Fatal("all")
	}
	g.match = regexp.MustCompile("^POST ")
	t.Setenv("ACTIVITY_MODE", "")
	if g.configurePolicy() != nil || g.mode != "custom" || g.wake(r) {
		t.Fatal("legacy regex")
	}
}

func TestSmartForward(t *testing.T) {
	var puts, forwarded atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			puts.Add(1)
		}
		fmt.Fprintf(w, `{"isLoggedIn":%t}`, puts.Load() > 0)
	}))
	defer server.Close()
	g := &gate{endpoint: server.URL + "/api/v0/server", idle: time.Hour, next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Add(1); w.WriteHeader(202) })}
	t.Setenv("ACTIVITY_MODE", "smart")
	t.Setenv("ACTIVITY_HISTORY_SIZE", "2")
	if err := g.configurePolicy(); err != nil {
		t.Fatal(err)
	}
	send := func(method, path string) {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != 202 {
			t.Fatal(w.Code)
		}
	}
	send("GET", "/")
	send("GET", "/api/v0/options")
	if puts.Load() != 0 || g.timer != nil {
		t.Fatal("woke server")
	}
	send("POST", "/api/v0/searches")
	defer g.timer.Stop()
	before := g.deadline
	send("GET", "/api/v0/transfers/uploads")
	if g.deadline != before || puts.Load() != 1 || forwarded.Load() != 4 || len(g.history) != 2 || g.history[0].Decision != "Connected" || g.history[1].Decision != "Passive" {
		t.Fatal(g.history)
	}
}
