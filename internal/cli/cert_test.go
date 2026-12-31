package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"azure-sql-proxy/internal/localtls"
)

func TestAutomaticTLS(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("AZSQL_PROXY_HOME", home)
	t.Setenv("AZSQL_PROXY_LOCAL_PASSWORD", "local-test")
	s := settings{"local-tls": true, "server": "example-sql.database.windows.net", "address": "127.0.0.1", "port": 11433, "remote-port": 1433, "max-connections": 1, "dns-mode": "auto", "private-ip": false, "connect-timeout": "5s", "idle-timeout": "0s", "local-auth": "session", "auto-entra-authn": true, "credential-source": "azure-cli"}
	first := setup(t.Context(), s).Local.Certificates[0]
	if first.Leaf.IsCA {
		t.Fatal("expected a leaf only")
	}
	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		if err := first.Leaf.VerifyHostname(host); err != nil {
			t.Fatal(err)
		}
	}
	second := setup(t.Context(), s).Local.Certificates[0]
	if bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Fatal("reused temporary certificate")
	}

	if password, err := localPassword(s); err != nil || password != "local-test" {
		t.Fatal("session authentication failed", err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("unexpected state directory", err)
	}
	if _, err := localtls.Config(true, "127.0.0.1", "cert.pem", ""); err == nil {
		t.Fatal("accepted incomplete TLS configuration")
	}
}

func TestLocalPlaintextRestrictions(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "::1"} {
		cfg, err := localtls.Config(false, addr, "", "")
		if err != nil || cfg != nil {
			t.Fatal(addr, err)
		}
	}
	for _, addr := range []string{"", "0.0.0.0", "::", "192.168.42.17", "example.org"} {
		if _, err := localtls.Config(false, addr, "", ""); err == nil {
			t.Fatal("unsafe plaintext bind", addr)
		}
	}
	if _, err := localtls.Config(false, "127.0.0.1", "server.pem", "server.key"); err == nil {
		t.Fatal("ignored TLS configuration")
	}
}
