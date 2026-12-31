package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/term"
)

// A fresh, self-signed leaf is sufficient for the local TDS TLS handshake.
// No CA, key file or trust-store changes are needed.
func temporaryCertificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	leaf := &x509.Certificate{
		Subject:      pkix.Name{CommonName: "localhost"},
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		NotBefore:    now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}, nil
}

func localTLS(enabled bool, address, crt, key string) (*tls.Config, error) {
	if !enabled {
		if !net.ParseIP(address).IsLoopback() {
			return nil, fmt.Errorf("--local-tls=off requires a loopback IP such as 127.0.0.1 or ::1")
		}
		if crt != "" || key != "" {
			return nil, fmt.Errorf("cannot combine --local-tls=off with TLS files")
		}
		return nil, nil
	}
	var pair tls.Certificate
	var err error
	switch {
	case crt == "" && key == "":
		pair, err = temporaryCertificate()
	case crt == "" || key == "":
		return nil, fmt.Errorf("supply both --tls-cert and --tls-key")
	default:
		pair, err = tls.LoadX509KeyPair(crt, key)
	}
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}, nil
}

// Prompt at most once per process. Never log the password or pass it to Azure.
func localPassword(s settings, session *string) (string, error) {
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
		if *session != "" {
			return *session, nil
		}
		if value := os.Getenv("AZSQL_PROXY_LOCAL_PASSWORD"); value != "" {
			return value, nil
		}
		fd := int(os.Stdin.Fd())
		if !term.IsTerminal(fd) {
			return "", fmt.Errorf("set AZSQL_PROXY_LOCAL_PASSWORD or --local-password-file for non-interactive Entra mode")
		}
		fmt.Fprint(os.Stderr, "Choose a local proxy password for this session (not your Azure password): ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if len(b) == 0 {
			return "", fmt.Errorf("local password must not be empty")
		}
		*session = string(b)
		return *session, nil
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
	if strings.TrimSpace(name) == "" || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || len(wide(name))/2 > maxLocalUsernameUnits {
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
		return fmt.Errorf("passwordless mode requires an explicit loopback IP such as 127.0.0.1 or ::1")
	}
	if s.str("local-password-file") != "" || os.Getenv("AZSQL_PROXY_LOCAL_PASSWORD") != "" {
		return fmt.Errorf("passwordless mode cannot be combined with a local password")
	}
	return nil
}
