package main

import (
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"sync"
	"time"
)

const hookPath = "/hooks/slskd"

type pmEvent struct {
	ID, Type, Timestamp string
	Message             struct{ Username, Message, Timestamp string }
}

type emailHook struct {
	events chan<- string
	secret string
	send   func(pmEvent) error
	mu     sync.Mutex
	seen   map[string]bool
	order  []string
}

func withEmail(next http.Handler) http.Handler {
	secret := os.Getenv("WEBHOOK_SECRET")
	var hook *emailHook
	if secret != "" {
		cfg := smtpConfig{env("SMTP_HOST", "smtp.gmail.com"), env("SMTP_PORT", "587"), os.Getenv("SMTP_USERNAME"), os.Getenv("SMTP_PASSWORD"), os.Getenv("NOTIFY_EMAIL")}
		if len(secret) < 32 || strings.TrimSpace(secret) != secret || secret == os.Getenv("SLSKD_API_KEY") {
			log.Fatal("set a separate WEBHOOK_SECRET (32+ characters)")
		}
		hook = &emailHook{secret: secret, seen: make(map[string]bool)}
		if g, ok := next.(*gate); ok {
			hook.events = g.sessionEvents
		}
		if cfg.from != "" || cfg.to != "" || cfg.password != "" {
			if cfg.password == "" {
				log.Fatal("set SMTP_PASSWORD for email alerts")
			}
			for _, addr := range []string{cfg.from, cfg.to} {
				if a, err := mail.ParseAddress(addr); err != nil || a.Address != addr || strings.ContainsAny(addr, "\r\n") {
					log.Fatal("SMTP_USERNAME and NOTIFY_EMAIL must be plain email addresses")
				}
			}
			hook.send = cfg.send
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == hookPath {
			if hook == nil {
				http.NotFound(w, r)
				return
			}
			hook.ServeHTTP(w, r)
			return
		}
		r.Header.Del("X-Webhook-Secret")
		next.ServeHTTP(w, r)
	})
}

func (h *emailHook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if subtle.ConstantTimeCompare([]byte(h.secret), []byte(r.Header.Get("X-Webhook-Secret"))) != 1 {
		w.WriteHeader(401)
		return
	}
	var envelope struct {
		Type          string
		Message       json.RawMessage
		ID, Timestamp string
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	if d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	switch envelope.Type {
	case "SoulseekClientConnected", "SoulseekClientDisconnected":
		select {
		case h.events <- envelope.Type:
		default:
		}
		w.WriteHeader(204)
		return
	case "PrivateMessageReceived":
		if h.send == nil {
			w.WriteHeader(404)
			return
		}
	default:
		w.WriteHeader(400)
		return
	}
	e := pmEvent{ID: envelope.ID, Timestamp: envelope.Timestamp, Type: envelope.Type}
	if json.Unmarshal(envelope.Message, &e.Message) != nil || e.ID == "" || len(e.ID) > 128 || e.Message.Username == "" || e.Message.Message == "" {
		w.WriteHeader(400)
		return
	}
	h.mu.Lock()
	if h.seen[e.ID] {
		h.mu.Unlock()
		w.WriteHeader(204)
		return
	}
	if _, busy := h.seen[e.ID]; busy {
		h.mu.Unlock()
		w.WriteHeader(503)
		return
	}
	h.seen[e.ID] = false
	h.mu.Unlock()
	err := h.send(e)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		delete(h.seen, e.ID)
		log.Print("SMTP delivery failed; check server, TLS and credentials")
		w.WriteHeader(502)
		return
	}
	h.seen[e.ID] = true
	h.order = append(h.order, e.ID)
	if len(h.order) > 1024 {
		delete(h.seen, h.order[0])
		h.order = h.order[1:]
	}
	w.WriteHeader(204)
}

type smtpConfig struct{ host, port, from, password, to string }

func (c smtpConfig) send(e pmEvent) error {
	deadline := time.Now().Add(15 * time.Second)
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(c.host, c.port), 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	cfg := &tls.Config{ServerName: c.host, MinVersion: tls.VersionTLS12}
	if c.port == "465" {
		conn = tls.Client(conn, cfg)
	}
	client, err := smtp.NewClient(conn, c.host)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.port != "465" {
		if err = client.StartTLS(cfg); err != nil {
			return err
		}
	}
	if err = client.Auth(smtp.PlainAuth("", c.from, c.password, c.host)); err != nil {
		return err
	}
	if err = client.Mail(c.from); err != nil {
		return err
	}
	if err = client.Rcpt(c.to); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(data, "From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: Soulseek private message\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", c.from, c.to, time.Now().Format(time.RFC1123Z)); err != nil {
		return err
	}
	timestamp := e.Message.Timestamp
	if timestamp == "" {
		timestamp = e.Timestamp
	}
	body := quotedprintable.NewWriter(data)
	if _, err = fmt.Fprintf(body, "From: %s\nTime: %s\n\n%s\n", e.Message.Username, timestamp, e.Message.Message); err != nil {
		return err
	}
	if err = body.Close(); err != nil {
		return err
	}
	if err = data.Close(); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}
