package main

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
)

type listenerStatus struct {
	Engine  string `json:"engine"`
	Address string `json:"address"`
}

func statusHandler(listeners []listenerStatus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		if !strings.EqualFold(host, "localhost") && !net.ParseIP(strings.Trim(host, "[]")).IsLoopback() {
			http.Error(w, "loopback host required", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Version   string           `json:"version"`
			Listeners []listenerStatus `json:"listeners"`
			Active    int64            `json:"active_connections"`
			Total     int64            `json:"total_connections"`
			Failed    int64            `json:"failed_connections"`
		}{version, listeners, active.Load(), total.Load(), failed.Load()})
	}
}
