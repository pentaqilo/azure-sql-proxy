package proxy

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"azure-sql-proxy/internal/azure/discovery"
	"azure-sql-proxy/internal/azure/identity"
)

func TestLiveAzureSQL(t *testing.T) {
	host := os.Getenv("AZSQL_TEST_SERVER")
	if host == "" {
		t.Skip("set AZSQL_TEST_SERVER to opt in to live Azure SQL checks")
	}
	if engine, _, err := discovery.ForHost(host); err != nil || engine != discovery.SQL {
		t.Fatal("expected Azure SQL FQDN")
	}
	cred, err := identity.Credential("default", "")
	if err != nil {
		t.Fatal(err)
	}
	p := Instance{Engine: discovery.SQL, Host: host, Target: net.JoinHostPort(host, "1433"), Dial: &net.Dialer{}, Auth: identity.New(cred)}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c, echo, err := p.upstream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	token, err := p.Auth.Token(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.probe(c, token, echo); err != nil {
		t.Fatal(err)
	}
}
