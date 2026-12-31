package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// A configured secret must never silently become passwordless.
func defaultLocalAuth(s settings, entra bool) string {
	switch {
	case !entra:
		return "session"
	case s.str("local-password-file") != "":
		return "file"
	case os.Getenv("AZSQL_PROXY_LOCAL_PASSWORD") != "":
		return "session"
	default:
		return "passwordless"
	}
}

func localPassword(s settings) (string, error) {
	if err := validateLocalAuth(s); err != nil {
		return "", err
	}
	if s.str("local-auth") == "passwordless" {
		return "", nil
	}
	if path := s.str("local-password-file"); path != "" {
		return secret(path), nil
	}
	switch s.str("local-auth") {
	case "generated":
		state()
		return secret(""), nil
	case "session":
		if value := os.Getenv("AZSQL_PROXY_LOCAL_PASSWORD"); value != "" {
			return value, nil
		}
		return "", fmt.Errorf("--local-auth=session requires AZSQL_PROXY_LOCAL_PASSWORD or --local-password-file")
	default:
		return "", fmt.Errorf("unknown local authentication mode")
	}
}

const maxLocalUsernameUnits = 128

func shortenLocalUsername(name string) string {
	units := 0
	for i, r := range name {
		units += utf16.RuneLen(r)
		if units > maxLocalUsernameUnits {
			return name[:i]
		}
	}
	return name
}

type usernameLookup func(context.Context, string) (string, error)

// Listener setup is sequential. Cache successful lookups only during startup.
func startupLookup(lookup usernameLookup) usernameLookup {
	users := make(map[string]string)
	return func(ctx context.Context, tenant string) (string, error) {
		key := strings.ToLower(tenant)
		if name, ok := users[key]; ok {
			return name, nil
		}
		name, err := lookup(ctx, tenant)
		if err == nil && strings.TrimSpace(name) != "" {
			users[key] = name
		}
		return name, err
	}
}

func resolveLocalUsername(ctx context.Context, s settings, lookup usernameLookup) (string, error) {
	name := s.str("local-username")
	if name == "" {
		passwordless := s.str("local-auth") == "passwordless"
		source := s.str("credential-source")
		if source == "azure-cli" || source == "default" {
			discovered, err := lookup(ctx, s.str("tenant-id"))
			if err == nil && strings.TrimSpace(discovered) != "" {
				name = shortenLocalUsername(strings.TrimSpace(discovered))
			} else if passwordless {
				if err != nil {
					return "", fmt.Errorf("discover local username: %w; run az login or set --local-username", err)
				}
				return "", fmt.Errorf("Azure CLI did not report a username; set --local-username")
			}
		} else if passwordless {
			return "", fmt.Errorf("set --local-username to use passwordless mode with --credential-source=%s", source)
		}
		if name == "" {
			name = "azure"
		}
	}
	if strings.TrimSpace(name) == "" || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || len(utf16.Encode([]rune(name))) > maxLocalUsernameUnits {
		return "", fmt.Errorf("local username must contain between 1 and %d UTF-16 code units without line breaks or control separators", maxLocalUsernameUnits)
	}
	return name, nil
}

func azureCLIUserName(ctx context.Context, tenant string) (string, error) {
	output, err := exec.CommandContext(ctx, "az", "account", "show", "--query", "{name:user.name, kind:user.type, tenant:tenantId}", "--output", "json", "--only-show-errors").Output()
	if err != nil {
		return "", fmt.Errorf("read Azure CLI account: %w", err)
	}
	var account struct{ Name, Kind, Tenant string }
	if err := json.Unmarshal(output, &account); err != nil {
		return "", fmt.Errorf("read Azure CLI account: %w", err)
	}
	if account.Kind != "user" {
		return "", fmt.Errorf("Azure CLI is not signed in as a user")
	}
	if tenant != "" && !strings.EqualFold(tenant, account.Tenant) {
		return "", fmt.Errorf("Azure CLI account is in a different tenant")
	}
	return account.Name, nil
}

func validateLocalAuth(s settings) error {
	switch s.str("local-auth") {
	case "session":
		return nil
	case "generated":
		if s.str("local-password-file") != "" {
			return fmt.Errorf("--local-auth=generated cannot be combined with --local-password-file")
		}
		return nil
	case "file":
		if s.str("local-password-file") == "" {
			return fmt.Errorf("--local-auth=file requires --local-password-file")
		}
		return nil
	case "passwordless":
	default:
		return fmt.Errorf("unknown local authentication mode %q", s.str("local-auth"))
	}
	if !s.yes("auto-entra-authn") {
		return fmt.Errorf("passwordless mode requires --auto-entra-authn")
	}
	if !net.ParseIP(s.str("address")).IsLoopback() {
		return fmt.Errorf("passwordless mode requires a loopback IP (127.0.0.1 or ::1). For other binds supply --local-password-file or AZSQL_PROXY_LOCAL_PASSWORD")
	}
	if s.str("local-password-file") != "" || os.Getenv("AZSQL_PROXY_LOCAL_PASSWORD") != "" {
		return fmt.Errorf("passwordless mode cannot be combined with a local password")
	}
	return nil
}
