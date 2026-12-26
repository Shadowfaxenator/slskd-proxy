package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestTransferDeferral(t *testing.T) {
	for _, tc := range []struct {
		name, up, down, uploads, downloads string
		wait                               bool
	}{
		{"active upload", "", "", "InProgress", "Completed", true},
		{"starting download", "", "", "Queued, Locally", "Initializing", true},
		{"active download", "", "", "Completed, Succeeded", "InProgress", true},
		{"queue only", "", "", "Requested", "Queued, Remotely", false},
		{"ignore uploads", "false", "", "InProgress", "Completed, Cancelled", false},
		{"ignore downloads", "", "false", "Completed, Errored", "Initializing", false},
		{"disabled", "false", "false", "InProgress", "InProgress", false},
		{"unavailable", "", "", "error", "Completed", true},
		{"invalid response", "", "", "Completed", "null", true},
		{"unknown state", "", "", "Unknown", "Completed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WAIT_FOR_UPLOADS", tc.up)
			t.Setenv("WAIT_FOR_DOWNLOADS", tc.down)
			var clear atomic.Bool
			var deleted atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-API-Key") != "key" {
					t.Error("missing key")
				}
				var state string
				switch r.Method + " " + r.URL.Path {
				case "DELETE /api/v0/server":
					deleted.Add(1)
					return
				case "GET /api/v0/transfers/uploads":
					state = tc.uploads
					if tc.up == "false" {
						t.Error("checked disabled uploads")
					}
				case "GET /api/v0/transfers/downloads":
					state = tc.downloads
					if tc.down == "false" {
						t.Error("checked disabled downloads")
					}
				default:
					t.Error("unexpected call")
					w.WriteHeader(404)
					return
				}
				if clear.Load() {
					fmt.Fprint(w, "[]")
					return
				}
				switch state {
				case "error":
					w.WriteHeader(503)
				case "null":
					fmt.Fprint(w, "null")
				default:
					fmt.Fprintf(w, `[{"directories":[{"files":[{"state":"Completed, Succeeded"},{"state":%q}]}]}]`, state)
				}
			}))
			defer server.Close()
			g := gate{endpoint: server.URL + "/api/v0/server", key: "key", waitFor: transferChecks(), deadline: time.Now().Add(-time.Second)}
			g.expire()
			if tc.wait {
				if deleted.Load() != 0 || g.timer == nil {
					t.Fatal("expected deferral")
				}
				g.timer.Stop()
				if remaining := time.Until(g.deadline); remaining < 28*time.Second || remaining > 30*time.Second {
					t.Fatal(remaining)
				}
				clear.Store(true)
				g.deadline = time.Now().Add(-time.Second)
				g.expire()
			}
			if deleted.Load() != 1 || !g.deadline.IsZero() {
				t.Fatal("expected one disconnect")
			}
		})
	}
}
