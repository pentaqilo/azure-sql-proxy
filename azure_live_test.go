package main

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

func TestLiveAzureSQL(t *testing.T) {
	host := os.Getenv("AZSQL_TEST_SERVER")
	if host == "" {
		t.Skip("set AZSQL_TEST_SERVER to opt in to live Azure SQL checks")
	}
	if engine, _, err := engineForHost(host); err != nil || engine != azureSQL {
		t.Fatal("expected Azure SQL FQDN")
	}
	cred, err := credential("default", "")
	if err != nil {
		t.Fatal(err)
	}
	p := instance{engine: azureSQL, host: host, target: net.JoinHostPort(host, "1433"), dial: &net.Dialer{}, auth: &identity{cred: cred}}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c, echo, err := p.upstream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	token, err := p.auth.token(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.probe(c, token, echo); err != nil {
		t.Fatal(err)
	}
}
