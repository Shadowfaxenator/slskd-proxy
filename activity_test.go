package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestActivitySources(t *testing.T) {
	var online atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			online.Store(true)
		}
		if r.URL.Path == "/api/v0/server" {
			fmt.Fprintf(w, `{"isLoggedIn":%t}`, online.Load())
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer srv.Close()
	g := gate{idle: time.Hour, endpoint: srv.URL + "/api/v0/server", next: http.NotFoundHandler()}
	defer func() {
		if g.timer != nil {
			g.timer.Stop()
		}
	}()
	request := func(addr, path string) string {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = addr
		r.Header.Set("X-Forwarded-For", "fake-client")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w.Body.String()
	}
	request("10.0.0.1:5000", "/api/v0/options")
	request("[::1]:4000", "/api/v0/users/private-name?token=private-key")
	g.mu.Lock()
	g.arm(30 * time.Second)
	g.mu.Unlock()
	body := request("10.0.0.3:8000", "/proxy/status")
	var v snapshot
	if json.Unmarshal([]byte(body), &v) != nil || v.LastConnect == nil || v.LastReset == nil {
		t.Fatal(body)
	}
	if v.LastConnect.Action != "GET /api/v0/options" || strings.Contains(body, "10.0.0.") || strings.Contains(body, "::1") || strings.Contains(body, "Client") || strings.Contains(body, "Name") || v.LastReset.Action != "GET /api/v0/users" || v.LastReset.At.Before(v.LastConnect.At) || strings.Contains(body, "private-") || strings.Contains(body, "fake-client") {
		t.Fatal(body)
	}
	if source(httptest.NewRequest("POST", "/proxy/connect", nil)).Action != "Dashboard connect" {
		t.Fatal("manual action")
	}
}
