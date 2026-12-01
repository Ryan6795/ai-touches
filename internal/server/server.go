// Package server is the HTTP side: the page and its JSON API, on localhost.
package server

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"

	"ai-touch-tracker/internal/paths"
	"ai-touch-tracker/internal/tracker"
	"ai-touch-tracker/web"
)

// AppID identifies a running instance, so a second launch can reuse it.
const AppID = "ai-touch-tracker"

// New serves the page and API. Requests must be addressed to localhost or one
// of hosts (a DNS-rebinding guard); "*" in hosts allows any.
func New(tr *tracker.Tracker, hosts []string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]string{"app": AppID})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		boot, _ := json.Marshal(tr.Summary()) // escapes <, > and &, so it can't close the <script>
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(strings.Replace(web.Index, "/*BOOT*/", "window.BOOT="+string(boot)+";", 1)))
	})
	mux.HandleFunc("GET /api/summary", func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, tr.Summary())
	})
	mux.HandleFunc("GET /api/event", func(w http.ResponseWriter, r *http.Request) {
		events, _ := tr.Load()
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil || id < 0 || id >= len(events) {
			send(w, 404, map[string]string{"error": "no such event"})
			return
		}
		send(w, 200, events[id])
	})
	mux.HandleFunc("GET /api/current", func(w http.ResponseWriter, r *http.Request) {
		// Current contents of a file, only for paths the AI actually touched.
		q := r.URL.Query()
		name, path := paths.FirstNonEmpty(q.Get("src"), "local"), q.Get("path")
		src := tr.Source(name)
		if src == nil || !tr.Touched(name, path) {
			send(w, 403, map[string]string{"error": "path not in AI history"})
			return
		}
		send(w, 200, src.Current(path))
	})
	return hostGuard(mux, hosts)
}

// hostGuard answers only requests addressed to localhost or an allowed host.
func hostGuard(next http.Handler, hosts []string) http.Handler {
	allowed := map[string]bool{"127.0.0.1": true, "localhost": true, "::1": true, "[::1]": true}
	for _, h := range hosts {
		allowed[strings.ToLower(strings.TrimSpace(h))] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if allowed["*"] || allowed[strings.ToLower(host)] {
			next.ServeHTTP(w, r)
			return
		}
		send(w, 403, map[string]string{"error": "forbidden host " + host + ": add it to allowedHosts"})
	})
}

func send(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
