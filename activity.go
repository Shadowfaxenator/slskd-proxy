package main

import (
	"net"
	"net/http"
	"strings"
	"time"
)

// Retain only the most recent event of each kind. Never trust forwarded
// headers or expose raw paths, query strings, usernames or user agents.
type activity struct {
	At             time.Time
	Client, Action string
}

func source(r *http.Request) activity {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	addr := net.ParseIP(ip)
	client := "Unknown client"
	if addr != nil {
		client = addr.String()
	}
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
	return activity{Client: client, Action: action}
}
