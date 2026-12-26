package main

import (
	"net/http"

	"strings"
	"time"
)

// Store only safe request categories. Never include client identifiers,
// headers or expose raw paths, query strings, usernames or user agents.
type activity struct {
	WouldIgnore bool
	At          time.Time
	Action      string
}

func source(r *http.Request) activity {
	action := "Proxied request"
	switch r.Method {
	case "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS":
		action = r.Method
	}
	switch {
	case r.URL.Path == "/proxy/connect":
		action = "Dashboard connect"
	case r.URL.Path == "/":
		action += " /"
	case strings.HasPrefix(r.URL.Path, "/api/v0/"):
		category, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v0/"), "/")
		switch category {
		case "searches", "transfers", "server", "options", "application", "shares", "users", "conversations", "session", "rooms":
			action += " /api/v0/" + category
		default:
			action += " · API"
		}
	case strings.EqualFold(r.Header.Get("Upgrade"), "websocket"):
		action = "WebSocket"
	default:
		action += " · Web"
	}
	return activity{Action: action}
}

func (g *gate) requestActivity(r *http.Request) activity {
	a := source(r)
	a.WouldIgnore = g.mode == "observe" && !g.smart(r) && !serverCommand(r) && r.URL.Path != "/proxy/connect"
	return a
}
