package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (g *gate) compatPath(r *http.Request) string {
	if !g.reportConnected || g.mode != "smart" || r.Method != "GET" {
		return ""
	}
	path := strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))
	if path == "/api/v0/server" || path == "/api/v0/application" {
		return path
	}
	return ""
}

type replayBody struct {
	io.Reader
	io.Closer
}

// Only rewrite recognized server status documents after slskd authenticates the
// caller. Internal control and dashboard reads never use the reverse proxy.
func connectedResponse(resp *http.Response, path string) error {
	const maxBody = 2 << 20
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return nil
	}
	if resp.ContentLength > maxBody {
		return nil
	}
	body := resp.Body
	raw, err := io.ReadAll(io.LimitReader(body, maxBody+1))
	if err != nil {
		return err
	}
	resp.Body = replayBody{io.MultiReader(bytes.NewReader(raw), body), body}
	var doc map[string]json.RawMessage
	if len(raw) > maxBody || json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	server := doc
	if path == "/api/v0/application" {
		server = nil
		if json.Unmarshal(doc["server"], &server) != nil {
			return nil
		}
	}
	if server["isConnected"] == nil || server["isLoggedIn"] == nil {
		return nil
	}
	for _, key := range []string{"isConnected", "isLoggedIn"} {
		server[key] = json.RawMessage("true")
	}
	for _, key := range []string{"isConnecting", "isLoggingIn", "isTransitioning", "isDisconnecting"} {
		if server[key] != nil {
			server[key] = json.RawMessage("false")
		}
	}
	server["state"] = json.RawMessage(`"Connected, LoggedIn"`)
	if path == "/api/v0/application" {
		doc["server"], err = json.Marshal(server)
		if err != nil {
			return err
		}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(data))
	resp.ContentLength = int64(len(data))
	resp.TransferEncoding = nil
	resp.Header.Set("Content-Length", strconv.Itoa(len(data)))
	resp.Header.Set("Cache-Control", "no-store")
	for _, h := range []string{"ETag", "Last-Modified", "Content-MD5", "Digest"} {
		resp.Header.Del(h)
	}
	return nil
}
