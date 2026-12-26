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

func TestDashboard(t *testing.T) {
	for _, online := range []bool{false, true} {
		var reads atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.Header.Get("X-API-Key") != "private-key" {
				t.Error("unexpected control request")
			}
			reads.Add(1)
			if r.URL.Path == "/api/v0/server" {
				fmt.Fprintf(w, `{"isLoggedIn":%t}`, online)
				return
			}
			fmt.Fprint(w, `[{"username":"private-user","directories":[{"files":[{"state":"InProgress"},{"state":"Initializing"},{"state":"Queued, Locally"}]}]}]`)
		}))
		g := gate{endpoint: server.URL + "/api/v0/server", key: "private-key", idle: time.Hour, waitFor: []string{"uploads"}}
		if online {
			g.deadline = time.Now().Add(25 * time.Second)
			g.reason = "Waiting for uploads"
		}
		before := g.deadline
		for _, path := range []string{"/proxy", "/proxy/", "/proxy/status", "/proxy/status"} {
			w := httptest.NewRecorder()
			g.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != 200 || strings.Contains(w.Body.String(), "private-") {
				t.Fatal("unexpected dashboard response")
			}
			if path != "/proxy/status" {
				continue
			}
			var v snapshot
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
			if online {
				if v.Uploads == nil || *v.Uploads != 2 || v.Remaining <= 0 || v.Reason != g.reason || !v.WaitUploads || v.WaitDownloads {
					t.Fatal(v)
				}
			} else if v.Connection != "Offline" || v.Remaining != -1 {
				t.Fatal(v)
			}
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("POST", "/proxy/status", nil))
		if w.Code != 405 || g.deadline != before || !g.last.IsZero() || g.timer != nil {
			t.Fatal("dashboard changed session")
		}
		if online && reads.Load() != 3 || !online && reads.Load() != 1 {
			t.Fatal("unexpected polling")
		}
		server.Close()
	}
}

func TestDashboardActions(t *testing.T) {
	var online, fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/server" {
			fmt.Fprint(w, "[]")
			return
		}
		switch r.Method {
		case "GET":
			fmt.Fprintf(w, `{"isLoggedIn":%t}`, online.Load())
		case "PUT":
			online.Store(true)
		case "DELETE":
			if fail.Load() {
				w.WriteHeader(500)
				return
			}
			online.Store(false)
		}
	}))
	defer server.Close()
	g := gate{endpoint: server.URL + "/api/v0/server", idle: time.Hour}
	call := func(method, name, header, origin string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, "http://nas:5032/proxy/"+name, nil)
		r.Header.Set("X-Proxy-Action", header)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", name, w.Code, want)
		}
	}
	local := "http://nas:5032"
	call("GET", "connect", "connect", local, 405)
	call("POST", "connect", "", local, 403)
	call("POST", "connect", "connect", "http://other", 403)
	if g.sample().Connection != "Offline" {
		t.Fatal("unexpected login")
	}
	call("POST", "connect", "connect", local, 204)
	if g.sample().Connection != "Online" || g.deadline.IsZero() {
		t.Fatal("connect failed")
	}
	before := g.deadline
	fail.Store(true)
	call("POST", "disconnect", "disconnect", local, 502)
	if g.deadline != before {
		t.Fatal("failed disconnect lost timer")
	}
	fail.Store(false)
	call("POST", "disconnect", "disconnect", local, 204)
	if g.sample().Connection != "Offline" || !g.deadline.IsZero() || g.timer.Stop() {
		t.Fatal("disconnect failed")
	}
}
