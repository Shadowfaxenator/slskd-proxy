package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionEvents(t *testing.T) {
	secret := strings.Repeat("x", 32)
	t.Setenv("WEBHOOK_SECRET", secret)
	for _, key := range []string{"SMTP_USERNAME", "SMTP_PASSWORD", "NOTIFY_EMAIL"} {
		t.Setenv(key, "")
	}
	var online atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected wake")
		}
		if r.URL.Path == "/server" {
			fmt.Fprintf(w, `{"isLoggedIn":%t}`, online.Load())
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer srv.Close()
	g := &gate{endpoint: srv.URL + "/server", idle: time.Hour, sessionEvents: make(chan struct{}, 1)}
	handler := withEmail(g)
	send := func(kind, key string, want int) {
		r := httptest.NewRequest("POST", hookPath, strings.NewReader(fmt.Sprintf(`{"type":%q,"message":"reason"}`, kind)))
		r.Header.Set("X-Webhook-Secret", key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
	send("SoulseekClientConnected", "bad", 401)
	if len(g.sessionEvents) != 0 {
		t.Fatal("unverified event")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); g.monitorSession(ctx) }()
	defer func() { cancel(); <-done }()
	_, changed := g.snapshot(true)
	send("SoulseekClientConnected", secret, 204)
	time.Sleep(100 * time.Millisecond)
	online.Store(true)
	select {
	case <-changed:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("missed delayed login")
	}
	v, changed := g.snapshot(true)
	if v.Connection != "Online" || v.Remaining < 1 {
		t.Fatal(v)
	}
	online.Store(false)
	send("SoulseekClientDisconnected", secret, 204)
	select {
	case <-changed:
	case <-time.After(400 * time.Millisecond):
		t.Fatal("missed logout")
	}
	v, _ = g.snapshot(false)
	if v.Connection != "Offline" || v.Remaining != -1 {
		t.Fatal(v)
	}
}
