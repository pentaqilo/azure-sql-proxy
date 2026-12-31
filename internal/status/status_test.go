package status

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStatusAPI(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", Handler("test", []Listener{{"mysql", "127.0.0.1:3306"}}))
	for _, tc := range []struct {
		method, host string
		code         int
	}{{"GET", "localhost:9090", 200}, {"GET", "[::1]:9090", 200}, {"GET", "example.org", 403}, {"POST", "localhost", 405}} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+"/v1/status", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code)
		}
		if tc.code == 200 && !strings.Contains(w.Body.String(), `"engine":"mysql"`) {
			t.Fatal(w.Body.String())
		}
	}
}
