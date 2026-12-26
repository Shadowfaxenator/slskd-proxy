package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Retain only the most recent event of each kind. Never trust forwarded
// headers or expose raw paths, query strings, usernames or user agents.
type activity struct {
	WouldIgnore          bool
	At                   time.Time
	Client, Name, Action string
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

func parseClientNames(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	invalid := errors.New("invalid CLIENT_NAMES: use a JSON object mapping IPs to short public names")
	var entries map[string]string
	if json.Unmarshal([]byte(raw), &entries) != nil || entries == nil {
		return nil, invalid
	}
	labels := make(map[string]string)
	valid := regexp.MustCompile(`^[\pL\pN][\pL\pN ._()-]{0,31}$`)
	for ip, label := range entries {
		addr := net.ParseIP(ip)
		label = strings.TrimSpace(label)
		if addr == nil || !valid.MatchString(label) {
			return nil, invalid
		}
		labels[addr.String()] = label
	}
	return labels, nil
}

// Only fixed labels may be inferred from untrusted client input.
var knownClients = []struct{ marker, label string }{
	{"soularr", "Soularr"}, {"lidarr", "Lidarr"}, {"slskd-python", "slskd Python"}, {"slskd-api", "slskd API"},
	{"homeassistant", "Home Assistant"}, {"home assistant", "Home Assistant"}, {"home-assistant", "Home Assistant"},
	{"uptime-kuma", "Uptime Kuma"}, {"postmanruntime", "Postman"}, {"curl/", "curl"}, {"wget/", "Wget"},
	{"edg/", "Edge"}, {"edgios/", "Edge"}, {"opr/", "Opera"}, {"firefox/", "Firefox"}, {"fxios/", "Firefox"},
	{"crios/", "Chrome"}, {"chrome/", "Chrome"}, {"safari/", "Safari"},
	{"python-requests/", "Python Requests"}, {"python-httpx/", "Python HTTPX"}, {"aiohttp/", "Python aiohttp"},
	{"go-http-client/", "Go HTTP client"}, {"axios/", "Axios"}, {"undici", "Node.js"}, {"node-fetch", "Node.js"},
	{"okhttp/", "OkHttp"},
}

func (g *gate) namedSource(r *http.Request) activity {
	a := source(r)
	a.WouldIgnore = g.mode == "observe" && !g.smart(r) && !serverCommand(r) && r.URL.Path != "/proxy/connect"
	if name := g.clientNames[a.Client]; name != "" {
		a.Name = name
		return a
	}
	ua := strings.ToLower(r.UserAgent())
	a.Name = "Unknown app"
	if ua == "node" {
		a.Name = "Node.js"
	}
	for _, app := range knownClients {
		if strings.Contains(ua, app.marker) {
			a.Name = app.label
			break
		}
	}
	return a
}
