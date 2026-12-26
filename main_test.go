package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxy(t *testing.T) {
	var checks, puts, deletes atomic.Int32
	var online atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v0/server" {
			if r.Header.Get("X-API-Key") != "secret" {
				w.WriteHeader(401)
				return
			}
			switch r.Method {
			case "GET":
				checks.Add(1)
				fmt.Fprintf(w, `{"isLoggedIn":%t}`, online.Load())
			case "PUT":
				puts.Add(1)
				online.Store(true)
			case "DELETE":
				deletes.Add(1)
				online.Store(false)
			}
			return
		}
		b, _ := io.ReadAll(r.Body)
		if !online.Load() || r.Header.Get("X-API-Key") != "caller" || string(b) != "query" || r.URL.RawQuery != "x=1" {
			t.Error("incorrect forwarding")
		}
		w.WriteHeader(201)
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	g := &gate{endpoint: s.URL + "/api/v0/server", key: "bad", idle: time.Minute, next: httputil.NewSingleHostReverseProxy(u)}
	request := func(want int) {
		r := httptest.NewRequest("POST", "/api/v0/searches?x=1", strings.NewReader("query"))
		r.Header.Set("X-API-Key", "caller")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("got %d want %d", w.Code, want)
		}
	}
	request(502)
	g.key = "secret"
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { request(201) })
	}
	wg.Wait()
	g.expire()
	if puts.Load() != 1 || checks.Load() != 9 || deletes.Load() != 0 {
		t.Fatal("unexpected control calls")
	}
	g.match = regexp.MustCompile("^GET ")
	request(201)
	if checks.Load() != 9 {
		t.Fatal("filter ignored")
	}
	g.mu.Lock()
	g.arm(20 * time.Millisecond)
	g.mu.Unlock()
	limit := time.Now().Add(2 * time.Second)
	for online.Load() && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	if deletes.Load() != 1 {
		t.Fatal("timer failed")
	}
	g.mu.Lock()
	g.mu.Unlock()
}
