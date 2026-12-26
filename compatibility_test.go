package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
)

func TestClientStatusAndGrouping(t *testing.T) {
	const offline = `{"isConnected":false,"isLoggedIn":false,"state":"Disconnected","isTransitioning":false}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected connection attempt")
		}
		if r.URL.Query().Has("unauthorized") {
			w.WriteHeader(401)
		}
		if r.URL.Path == "/api/v0/application" {
			fmt.Fprintf(w, `{"server":%s,"version":"x","id":9999999999999999999}`, offline)
			return
		}
		fmt.Fprint(w, offline)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	g := &gate{endpoint: upstream.URL + "/api/v0/server"}
	t.Setenv("ACTIVITY_MODE", "smart")
	t.Setenv("REPORT_CONNECTED", "true")
	t.Setenv("ACTIVITY_HISTORY_SIZE", "2")
	if err := g.configurePolicy(); err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ModifyResponse = g.serverResponse
	g.next = proxy
	get := func(path string, code int) string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("User-Agent", "SECRET")
		r.RemoteAddr = "10.1.1.1:123"
		g.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	for _, path := range []string{"/api/v0/application", "/api/v0/server", "/api/v0/application"} {
		body := get(path, 200)
		for _, want := range []string{`"isConnected":true`, `"isLoggedIn":true`, `"isTransitioning":false`, `"Connected, LoggedIn"`} {
			if !strings.Contains(body, want) {
				t.Fatal(body)
			}
		}
		if path == "/api/v0/application" && !strings.Contains(body, "9999999999999999999") {
			t.Fatal(body)
		}
	}
	if g.timer != nil || len(g.history) != 2 || g.history[1].Count != 2 || g.history[0].Count != 1 {
		t.Fatal(g.history)
	}
	real := get("/proxy/status", 200)
	if !strings.Contains(real, `"Connection":"Offline"`) || strings.Contains(real, "10.1.1.1") || strings.Contains(real, "SECRET") {
		t.Fatal(real)
	}
	if get("/api/v0/server?unauthorized", 401) != offline || get("/api/v0/options", 200) != offline {
		t.Fatal("unrelated response modified")
	}
	g.reportConnected = false
	if get("/api/v0/server", 200) != offline {
		t.Fatal("opt out ignored")
	}
	g.record(activity{Action: "GET /api/v0/server"}, "Timer reset")
	if len(g.history) != 2 || g.history[1].Count != 1 {
		t.Fatal("decisions merged")
	}
}
