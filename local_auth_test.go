package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestPasswordlessConfig(t *testing.T) {
	t.Setenv("AZSQL_PROXY_LOCAL_PASSWORD", "")
	s := settings{"local-auth": "passwordless", "address": "127.0.0.1", "auto-entra-authn": true, "local-username": "me@example.com"}
	if err := validateLocalAuth(s); err != nil {
		t.Fatal(err)
	}
	var session string
	if password, err := localPassword(s, &session); err != nil || password != "" {
		t.Fatal("expected no password", err)
	}
	if name, err := resolveLocalUsername(context.Background(), s, nil); err != nil || name != "me@example.com" {
		t.Fatal(name, err)
	}
	for _, addr := range []string{"0.0.0.0", "::", "192.168.10.1", "localhost"} {
		s["address"] = addr
		if err := validateLocalAuth(s); err == nil {
			t.Fatal("accepted address", addr)
		}
	}
	s["address"] = "::1"
	s["local-password-file"] = "some-file"
	if err := validateLocalAuth(s); err == nil {
		t.Fatal("ignored password file")
	}
}
func TestLocalUsernameLength(t *testing.T) {
	name := strings.Repeat("x", 127)
	if got := shortenLocalUsername(name + "🌍"); got != name {
		t.Fatal("split UTF-16 surrogate pair")
	}
	if _, err := resolveLocalUsername(context.Background(), settings{"local-username": name + "🌍"}, nil); err == nil {
		t.Fatal("accepted oversized override")
	}
}
func TestLocalLoginCredentials(t *testing.T) {
	login := func(user, password string) []byte {
		b := make([]byte, 94)
		for i, s := range map[int]string{40: user, 44: password} {
			v := wide(s)
			if i == 44 {
				for j, c := range v {
					v[j] = (c<<4 | c>>4) ^ 0xa5
				}
			}
			le.PutUint16(b[i:], uint16(len(b)))
			le.PutUint16(b[i+2:], uint16(len(v)/2))
			b = append(b, v...)
		}
		return b
	}
	local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}
	client := login("me@example.com", "")
	p := instance{username: "me@example.com"}
	if p.authorizeLocal(client, local) {
		t.Fatal("missing password accepted in protected mode")
	}
	p.passwordless = true
	if !p.authorizeLocal(client, local) || p.authorizeLocal(client, remote) || p.authorizeLocal(client, nil) {
		t.Fatal("incorrect peer validation")
	}
	now := time.Now()
	for range 10 {
		if p.checkLogin(nil, local, now) {
			t.Fatal("invalid login accepted")
		}
	}
	if p.checkLogin(client, local, now) {
		t.Fatal("burst not limited")
	}
	other := &net.TCPAddr{IP: net.IPv6loopback}
	if !p.checkLogin(client, other, now) || !p.checkLogin(client, local, now.Add(time.Second)) {
		t.Fatal("unrelated or recovered peer blocked")
	}
	p.password = "something"
	if p.authorizeLocal(login(p.username, p.password), local) {
		t.Fatal("inconsistent passwordless state accepted")
	}
	if !authorize(login("me@example.com", ""), "me@example.com", "") ||
		authorize(login("different", ""), "me@example.com", "") ||
		authorize(login("me@example.com", "something"), "me@example.com", "") ||
		!authorize(login("local-admin", "something"), "local-admin", "something") {
		t.Fatal("incorrect local credential check")
	}
}

func TestEmailIsDefaultLocalUsername(t *testing.T) {
	lookup := func(_ context.Context, tenant string) (string, error) {
		if tenant != "expected" {
			t.Fatalf("unexpected tenant %q", tenant)
		}
		return "signed-in@example.com", nil
	}
	for _, source := range []string{"azure-cli", "default"} {
		for _, mode := range []string{"session", "file", "generated", "passwordless"} {
			s := settings{"local-auth": mode, "credential-source": source, "tenant-id": "expected"}
			if got, err := resolveLocalUsername(context.Background(), s, lookup); err != nil || got != "signed-in@example.com" {
				t.Fatal(source, mode, got, err)
			}
		}
	}
	s := settings{"local-auth": "session", "credential-source": "environment"}
	if got, err := resolveLocalUsername(context.Background(), s, lookup); err != nil || got != "azure" {
		t.Fatal(got, err)
	}
	s["local-username"] = "custom"
	if got, err := resolveLocalUsername(context.Background(), s, lookup); err != nil || got != "custom" {
		t.Fatal(got, err)
	}
}

func TestLocalAuthValidation(t *testing.T) {
	t.Setenv("AZSQL_PROXY_LOCAL_PASSWORD", "secret")
	for _, s := range []settings{
		{"local-auth": "typo", "local-password-file": "unused"},
		{"local-auth": "generated", "local-password-file": "unused"},
		{"local-auth": "file"},
		{"local-auth": "passwordless", "address": "::1", "auto-entra-authn": true},
		{"local-auth": "passwordless", "address": "::1", "auto-entra-authn": false},
	} {
		if validateLocalAuth(s) == nil {
			t.Errorf("accepted %v", s)
		}
	}
	for _, name := range []string{"   ", "user\x1b", "user\x7f"} {
		if _, err := resolveLocalUsername(context.Background(), settings{"local-username": name}, nil); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestStartupLookup(t *testing.T) {
	calls := 0
	lookup := startupLookup(func(_ context.Context, tenant string) (string, error) {
		calls++
		if calls == 1 {
			return "", context.DeadlineExceeded
		}
		return tenant, nil
	})
	ctx := context.Background()
	if _, err := lookup(ctx, "one"); err == nil {
		t.Fatal("missing error")
	}
	for _, tenant := range []string{"one", "ONE", "two"} {
		got, err := lookup(ctx, tenant)
		if err != nil || got != strings.ToLower(tenant) {
			t.Fatal(got, err)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}
