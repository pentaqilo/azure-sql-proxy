package main

import (
	"context"
	"strings"
	"testing"
)

func TestPasswordlessConfig(t *testing.T) {
	t.Setenv("AZSQL_PROXY_LOCAL_PASSWORD", "")
	s := settings{"local-auth": "passwordless", "address": "127.0.0.1", "auto-entra-authn": true, "local-username": "me@example.com"}
	if err := validatePasswordless(s); err != nil {
		t.Fatal(err)
	}
	var session string
	if password, err := localPassword(s, &session); err != nil || password != "" {
		t.Fatal("expected no password", err)
	}
	if name, err := localUsername(context.Background(), s); err != nil || name != "me@example.com" {
		t.Fatal(name, err)
	}
	for _, addr := range []string{"0.0.0.0", "::", "192.168.10.1", "localhost"} {
		s["address"] = addr
		if err := validatePasswordless(s); err == nil {
			t.Fatal("accepted address", addr)
		}
	}
	s["address"] = "::1"
	s["local-password-file"] = "some-file"
	if err := validatePasswordless(s); err == nil {
		t.Fatal("ignored password file")
	}
}
func TestLocalUsernameLength(t *testing.T) {
	name := strings.Repeat("x", 127)
	if got := shortenLocalUsername(name + "🌍"); got != name {
		t.Fatal("split UTF-16 surrogate pair")
	}
	if _, err := localUsername(context.Background(), settings{"local-username": name + "🌍"}); err == nil {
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
