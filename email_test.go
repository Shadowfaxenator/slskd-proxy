package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const sample = `{"id":"abc","type":"PrivateMessageReceived","message":{"username":"Alice","message":"Hello","timestamp":"2026-01-01T10:00:00Z"}}`

func TestEmailHook(t *testing.T) {
	calls := 0
	h := &emailHook{secret: "test", seen: map[string]bool{}, send: func(e pmEvent) error {
		calls++
		if e.Message.Username != "Alice" || e.Message.Message != "Hello" {
			t.Fatal("incorrect payload")
		}
		if calls == 1 {
			return errors.New("temporary failure")
		}
		return nil
	}}
	check := func(method, key, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, hookPath, strings.NewReader(body))
		r.Header.Set("X-Webhook-Secret", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
	}
	check("GET", "test", sample, 405)
	check("POST", "", sample, 401)
	check("POST", "test", "{}", 400)
	check("POST", "test", strings.Replace(sample, "PrivateMessageReceived", "RoomMessageReceived", 1), 400)
	check("POST", "test", sample, 502)
	check("POST", "test", sample, 204)
	check("POST", "test", sample, 204)
	if calls != 2 {
		t.Fatal("duplicate delivery")
	}
}

func TestHookBypassesGate(t *testing.T) {
	t.Setenv("WEBHOOK_SECRET", "")
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("hook reached proxy") })
	for _, want := range []int{404, 401} {
		if want == 401 {
			t.Setenv("WEBHOOK_SECRET", strings.Repeat("x", 32))
			t.Setenv("SMTP_USERNAME", "test@example.org")
			t.Setenv("SMTP_PASSWORD", "test")
			t.Setenv("NOTIFY_EMAIL", "test@example.org")
		}
		w := httptest.NewRecorder()
		withEmail(next).ServeHTTP(w, httptest.NewRequest("POST", hookPath, nil))
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
}
