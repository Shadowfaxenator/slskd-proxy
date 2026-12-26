package main

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDashboardStream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected login")
		}
		fmt.Fprint(w, `{"isLoggedIn":false}`)
	}))
	defer upstream.Close()
	g := &gate{endpoint: upstream.URL + "/server", idle: time.Hour}
	server := httptest.NewServer(g)
	defer server.Close()
	client := http.Client{Timeout: 4 * time.Second}
	res, err := client.Get(server.URL + "/proxy/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	reader := bufio.NewReader(res.Body)
	read := func(want string) {
		line, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "data: ") || !strings.Contains(line, want) {
			t.Fatal(line, err)
		}
		if line, _ = reader.ReadString('\n'); line != "\n" {
			t.Fatal("missing separator")
		}
	}
	read(`"Remaining":-1`)
	g.mu.Lock()
	g.resetIdle(activity{Action: "GET /api/v0/options"})
	g.mu.Unlock()
	defer g.timer.Stop()
	read("GET /api/v0/options")
}
