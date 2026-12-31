package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/pflag"
)

type cliOption struct {
	name        string
	initial     any
	description string
}

var options = []cliOption{
	{"address", "127.0.0.1", "Local listener address. Cosmos DB requires loopback."},
	{"port", "1433", "First local listener port. Additional servers use consecutive ports."},
	{"remote-port", "1433", "Destination port. Cosmos DB requires 443."},
	{"private-ip", false, "Require a private destination and discover it when no IP is supplied."},
	{"remote-ip", "", "Dial this IP instead of discovering it. TLS still uses the server FQDN."},
	{"private-endpoint-id", "", "Select an approved Azure SQL or Cosmos DB endpoint by resource ID, bypassing DNS with --private-ip."},
	{"dns-mode", "auto", "Resolution policy: auto, arm, local or proxy."},
	{"subscription", "", "Override the Azure CLI subscription for resource or private DNS lookups."},
	{"socks5", "", "SOCKS5 host:port for database traffic. Omit for a direct connection."},
	{"socks5-username", "", "SOCKS5 username. Requires a password file."},
	{"socks5-password-file", "", "Path to the SOCKS5 password file."},
	{"auto-entra-authn", true, "Authenticate upstream with Entra. Disable to pass through SQL credentials."},
	{"credential-source", "default", "Azure Identity credential source for Entra authentication."},
	{"tenant-id", "", "Tenant ID for credential sources that support tenant selection."},
	{"local-auth", "passwordless", "Entra login: passwordless (loopback), session (environment), file or generated. Configured secrets enable password protection."},
	{"local-username", "", "Override the local Entra login. Defaults to the Azure CLI user when available."},
	{"local-password-file", "", "Read the local Entra proxy password from this file. Required in file mode."},
	{"local-tls", true, "Encrypt client connections. Off is allowed only on loopback. Azure TLS is always verified."},
	{"tls-cert", "", "Local TLS certificate chain in PEM format. Supply with --tls-key."},
	{"tls-key", "", "Local TLS private key in PEM format. Supply with --tls-cert."},
	{"config-file", "", "Path to a YAML, JSON or TOML configuration file."},
	{"max-connections", "100", "Maximum simultaneous connections per listener."},
	{"connect-timeout", "15s", "Time allowed for connection setup and login. Must be positive."},
	{"idle-timeout", "0s", "Close inactive sessions after this duration. Zero disables the timeout."},
	{"max-sigterm-delay", "30s", "Maximum wait for sessions to finish after shutdown starts."},
	{"run-connection-test", false, "Check upstream connectivity before listening. In Entra mode also try login."},
	{"structured-logs", false, "Write JSON logs to stderr."},
	{"debug-logs", false, "Include diagnostic logs."},
	{"quiet", false, "Log only errors. Takes precedence over debug logging."},
	{"status-api", false, "Serve read-only JSON status at GET /v1/status on loopback."},
	{"health-check", false, "Serve /startup, /readiness and /liveness over HTTP."},
	{"prometheus", false, "Serve Prometheus metrics at /metrics."},
	{"http-address", "127.0.0.1", "Bind address for the optional HTTP endpoints."},
	{"http-port", "9090", "Port shared by health checks and metrics."},
	{"version", false, "Print the version and exit."},
}

func registerOptions(fs *pflag.FlagSet) settings {
	defaults := settings{}
	for _, o := range options {
		defaults[o.name] = o.initial
		switch v := o.initial.(type) {
		case bool:
			fs.Bool(o.name, v, o.description)
		case string:
			fs.String(o.name, v, o.description)
		}
	}
	return defaults
}

func parseSwitch(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	b, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("expected on, off, true or false")
	}
	return b, nil
}

// pflag accepts a bare bool or --flag=value. Also allow --flag value,
// preserving positional arguments, string option values and the -- delimiter.
func switchArgs(fs *pflag.FlagSet, args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(out, args[i:]...)
		}
		name, value, explicit := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		f := fs.Lookup(name)
		if !strings.HasPrefix(arg, "--") || f == nil {
			out = append(out, arg)
			continue
		}
		if f.Value.Type() != "bool" {
			out = append(out, arg)
			if !explicit && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		}
		if !explicit && i+1 < len(args) {
			if _, err := parseSwitch(args[i+1]); err == nil {
				i++
				value = args[i]
				explicit = true
			}
		}
		if explicit {
			if b, err := parseSwitch(value); err == nil {
				arg = "--" + name + "=" + strconv.FormatBool(b)
			}
		}
		out = append(out, arg)
	}
	return out
}
