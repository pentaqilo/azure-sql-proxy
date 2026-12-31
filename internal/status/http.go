package status

import (
	"fmt"
	"net/http"
	"sync/atomic"

	"azure-sql-proxy/internal/metrics"
)

func Routes(version string, endpoints []Listener, rest, health, prometheus bool) http.Handler {
	mux := http.NewServeMux()
	if rest {
		mux.HandleFunc("GET /v1/status", Handler(version, endpoints))
	}
	if health {
		for _, k := range []string{"/startup", "/readiness", "/liveness"} {
			mux.HandleFunc(k, func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
		}
	}
	if prometheus {
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "azure_sql_proxy_connection_duration_seconds_sum %g\nazure_sql_proxy_connect_latency_seconds_sum %g\n", float64(metrics.DurationNS.Load())/1e9, float64(metrics.LatencyNS.Load())/1e9)
			for k, v := range map[string]*atomic.Int64{"token_refresh_total": &metrics.Refreshes, "token_refresh_errors_total": &metrics.RefreshErrors, "socks5_errors_total": &metrics.SocksErrors, "tls_errors_total": &metrics.TlsErrors, "connections_active": &metrics.Active, "connections_total": &metrics.Total, "connections_failed_total": &metrics.Failed, "bytes_sent_total": &metrics.Sent, "bytes_received_total": &metrics.Received} {
				fmt.Fprintf(w, "azure_sql_proxy_%s %d\n", k, v.Load())
			}
		})
	}
	return mux
}
