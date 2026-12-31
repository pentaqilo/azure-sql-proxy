package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAutomaticTLS(t *testing.T) {
	old := dir
	t.Cleanup(func() { dir = old })
	t.Setenv("AZSQL_PROXY_HOME", filepath.Join(t.TempDir(), "state"))
	// Use the ordinary server startup path without connecting to Azure.
	s := settings{"server": "example-sql.database.windows.net", "address": "127.0.0.1", "port": 11433, "remote-port": 1433, "max-connections": 1, "dns-mode": "auto", "private-ip": false, "connect-timeout": "5s", "idle-timeout": "0s", "local-auth": "generated", "auto-entra-authn": false}
	state()
	first := setup(s).local.Certificates[0]
	if err := first.Leaf.VerifyHostname("localhost"); err != nil {
		t.Fatal(err)
	}
	state()
	second := setup(s).local.Certificates[0]
	if !bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Fatal("restart replaced certificate")
	}
	// An explicit key pair must not generate a second CA.
	s["tls-cert"] = filepath.Join(dir, "server.pem")
	s["tls-key"] = filepath.Join(dir, "server.key")
	t.Setenv("AZSQL_PROXY_HOME", filepath.Join(t.TempDir(), "custom"))
	state()
	setup(s)
	if _, err := os.Stat(filepath.Join(dir, "ca.pem")); !os.IsNotExist(err) {
		t.Fatal("unexpected managed CA with custom TLS", err)
	}
}
