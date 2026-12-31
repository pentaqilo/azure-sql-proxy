package cli

import (
	"context"
	"strings"
	"testing"
)

func TestPasswordlessConfig(t *testing.T) {
	t.Setenv("AZSQL_PROXY_LOCAL_PASSWORD", "")
	s := settings{"local-auth": "passwordless", "address": "127.0.0.1", "auto-entra-authn": true, "local-username": "me@example.com"}
	if err := validateLocalAuth(s); err != nil {
		t.Fatal(err)
	}

	if password, err := localPassword(s); err != nil || password != "" {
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
