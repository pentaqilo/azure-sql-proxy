# Azure SQL Proxy

A local TCP proxy for Azure SQL Database written in Go. It accepts local SQL connections with TLS enabled by default and always verifies TLS on the separate connection to Azure SQL. It can replace local credentials with a Microsoft Entra access token and reach a private endpoint through SOCKS5.

**Experimental.** The integration test uses Microsoft JDBC and a simulated TDS server. Successful authentication and query execution against a live Azure SQL database still need verification. This is an independent project.

## Downloads

Choose a ZIP or tar.gz archive from the [latest release](https://github.com/pentaqilo/azure-sql-proxy/releases/latest). For macOS, use `darwin_arm64` on Apple silicon and `darwin_amd64` on Intel. Linux builds support AMD64 and ARM64. For Windows, use `windows_amd64`. Verify the archive against `SHA256SUMS` before extracting it. Prebuilt binaries do not require Go.

## Build and run

**Defaults on main** — Microsoft Entra authentication is on. Private routing is off unless you pass `--private-ip`. With the published 0.0.2 binaries and image, also pass `--auto-entra-authn` to enable Entra authentication. The new switch syntax below applies to builds from main.

Install Go matching [go.mod](go.mod). For the example below, install Azure CLI and sign in with an identity that has access **inside the database**. Azure resource management roles alone do not grant SQL access.

```sh
go build -trimpath -o azure-sql-proxy .
az login
./azure-sql-proxy example-sql.database.windows.net \
  --private-ip --port 11433 \
  --credential-source azure-cli
```

Replace the example hostname. Omit `--private-ip` to use normal DNS resolution. Select the database in your SQL client. On Windows build with `go build -o azure-sql-proxy.exe .` and run `.\azure-sql-proxy.exe` from PowerShell. Use one line for the arguments.

### Connect a SQL client

On main, start the proxy and choose a local session password at the terminal prompt. Use a separate password from your Azure account. The proxy keeps it in memory. For non-interactive Entra sessions use `AZSQL_PROXY_LOCAL_PASSWORD` or `--local-password-file`. No certificate installation, trust store or state directory is required for the default localhost setup.

| DBeaver / Microsoft JDBC setting | Value |
|---|---|
| Server | 127.0.0.1 |
| Port | 11433 |
| Database | Your target database |
| Authentication | SQL Server Authentication |
| Username in Entra mode | azure |
| Password in Entra mode | The local session password |
| encrypt | true |
| trustServerCertificate | true for the temporary localhost certificate |

By default, the proxy creates a temporary self-signed certificate in memory. With `trustServerCertificate=true` the local connection is encrypted but the client does not verify the proxy identity. Use this only on a trusted local machine. For a verified connection, supply `--tls-cert` and `--tls-key` with a certificate trusted by your client and set `trustServerCertificate=false`. Existing certificates are only loaded when explicitly configured.

### Optional plaintext localhost connection

```sh
./azure-sql-proxy example-sql.database.windows.net --port 11433 --local-tls=off
```

Set `encrypt=false` in the SQL client. No local certificate or TLS handshake is used, even during login. This mode requires a numeric loopback address such as `127.0.0.1` or `::1`. Local credentials, queries and results are exposed to anyone able to capture loopback traffic. Never forward this port. The proxy still validates the Azure SQL certificate and sends the Entra token only over the encrypted upstream connection.

Anyone with the local password can use the configured Azure identity. Use separate password files for separate trust boundaries. Select the database in the SQL client. If the client omits it, the server chooses its default.

## Common setups

```sh
# Private endpoint through SOCKS5, with the Azure Identity default credential chain
./azure-sql-proxy example-sql.database.windows.net --private-ip --socks5 127.0.0.1:1080

# Default DNS and Entra authentication
./azure-sql-proxy example-sql.database.windows.net

# SQL username and password over a direct connection using public DNS
./azure-sql-proxy example-sql.database.windows.net --private-ip off --auto-entra-authn false

# Check a known private IP without Azure resource discovery
./azure-sql-proxy doctor example-sql.database.windows.net --private-ip --remote-ip 192.168.42.17
```

Specify the logical server FQDN or `subscription:resource-group:server`. With a FQDN and private routing, Azure CLI looks up the A record in Azure Private DNS at startup. The proxy expects one visible SQL private DNS zone and one private IPv4 address. With a resource identifier, Azure CLI discovers the server and its approved endpoint in the specified resource group. A failed private lookup stops startup. SOCKS5 carries SQL traffic only. TLS and LOGIN7 retain the logical hostname.

`doctor` checks transport and TLS. In Entra mode it tries to log in to the server default database. This can fail for a user with access only to a specific database. Test that database directly with your SQL client.

## Parameters

Run `azure-sql-proxy --help` for the CLI reference. Boolean options accept `on`, `off`, `true` and `false` in any letter case. Use either an equals sign or a space. A bare flag enables the option. For example, `--debug-logs`, `--debug-logs=on` and `--debug-logs true` are equivalent. Use `--debug-logs off` to override a setting from a file.


### SQL listener and routing

| Parameter | Default | Description |
|---|---|---|
| `--address` | `127.0.0.1` | Local SQL listener address. |
| `--port` | `1433` | First local SQL port. Additional servers use consecutive ports. |
| `--remote-port` | `1433` | Destination SQL port. |
| `--private-ip` | `false` | Require a private destination and discover it when no IP is supplied. |
| `--remote-ip` | `unset` | Dial this IP instead of discovering it. TLS still uses the server FQDN. |
| `--private-endpoint-id` | `unset` | Select an approved endpoint by resource ID for subscription:group:server. |
| `--dns-mode` | `auto` | Resolution policy: auto, arm, local or proxy. |
| `--subscription` | `unset` | Override the Azure CLI subscription for resource or private DNS lookups. |
| `--socks5` | `unset` | SOCKS5 host:port for SQL traffic. Omit for a direct connection. |
| `--socks5-username` | `unset` | SOCKS5 username. Requires a password file. |
| `--socks5-password-file` | `unset` | Path to the SOCKS5 password file. |

By default, `auto` passes the FQDN to the configured SOCKS5 proxy or uses direct DNS. `local` uses the system resolver for FQDNs. `arm` forces Azure discovery. `proxy` requires SOCKS5. With `--private-ip`, the proxy checks the destination IP before connecting through SOCKS5. An explicit `--remote-ip` takes precedence for FQDNs.

### Authentication and certificates

| Parameter | Default | Description |
|---|---|---|
| `--auto-entra-authn` | `true` | Authenticate upstream with Entra. Disable to pass through SQL credentials. |
| `--credential-source` | `default` | Azure Identity credential source for Entra authentication. |
| `--tenant-id` | `unset` | Tenant ID for credential sources that support tenant selection. |
| `--local-auth` | `session` | Prompt for a local password or use AZSQL_PROXY_LOCAL_PASSWORD. Choose file for an existing password file or generated for a persistent random password. |
| `--local-password-file` | `unset` | Read the local Entra proxy password from this file. Required in file mode. |
| `--local-tls` | `true` | Encrypt client connections. Off is allowed only on loopback. Azure TLS is always verified. |
| `--tls-cert` | `unset` | Local TLS certificate chain in PEM format. Supply with --tls-key. |
| `--tls-key` | `unset` | Local TLS private key in PEM format. Supply with --tls-cert. |

Credential sources are `default` (Azure Identity credential chain), `azure-cli`, `environment`, `managed-identity`, `workload-identity`, `interactive` and `device-code`. Choose `azure-cli` to use the account from `az login` explicitly. Allow a longer connection timeout for interactive sign-in. In Entra mode, local password files must be private. For a persistent local CA, explicitly run `cert init`, supply its server.pem and server.key with the TLS flags, and trust its ca.pem in your client. The optional `cert status`, `cert export` and `cert rotate` commands only manage this persistent CA.

### Configuration and connection limits

| Parameter | Default | Description |
|---|---|---|
| `--config-file` | `unset` | Path to a YAML, JSON or TOML configuration file. |
| `--max-connections` | `100` | Maximum simultaneous connections per listener. |
| `--connect-timeout` | `15s` | Time allowed for connection setup and login. Must be positive. |
| `--idle-timeout` | `0s` | Close inactive sessions after this duration. Zero disables the timeout. |
| `--max-sigterm-delay` | `30s` | Maximum wait for sessions to finish after shutdown starts. |
| `--run-connection-test` | `false` | Check upstream connectivity before listening. In Entra mode also try login. |

Use Go durations such as `500ms`, `30s` or `2m`. Multiple positional servers use consecutive ports. To pin one port, quote the argument, for example `'example-sql.database.windows.net?port=11433'`.

### Logs and monitoring

| Parameter | Default | Description |
|---|---|---|
| `--structured-logs` | `false` | Write JSON logs to stderr. |
| `--debug-logs` | `false` | Include diagnostic logs. |
| `--quiet` | `false` | Log only errors. Takes precedence over debug logging. |
| `--health-check` | `false` | Serve /startup, /readiness and /liveness over HTTP. |
| `--prometheus` | `false` | Serve Prometheus metrics at /metrics. |
| `--http-address` | `127.0.0.1` | Bind address for the optional HTTP endpoints. |
| `--http-port` | `9090` | Port shared by health checks and metrics. |
| `--version` | `false` | Print the version and exit. |

HTTP endpoints are disabled unless health checks or metrics are enabled. Health checks report process status, not database access. Logging, HTTP and shutdown settings apply to the process and use the first instance's effective settings.

### Configuration files and environment variables

Copy [examples/config.yaml](examples/config.yaml) to a private location and use `--config-file path/to/config.yaml`. YAML, JSON and TOML are accepted. Use `server` or `instance-connection-name` for the target. For multiple listeners, supply an `instances` array. Use the parameter names without leading dashes as configuration keys.

Precedence from highest to lowest is CLI, environment, instance settings, global settings and defaults. Prefix flag names with `AZSQL_PROXY_`, uppercase them and replace hyphens with underscores. For example, `AZSQL_PROXY_PRIVATE_IP=off` allows public routing. Files accept native booleans or quoted strings like `"off"`. The version command is CLI-only. Persistent modes use the user configuration directory under `azure-sql-proxy`. Set `AZSQL_PROXY_HOME` to override it.

## Docker

Release images for Linux AMD64 and ARM64 are published to GitHub Container Registry. Use a fixed version for reproducible deployments. The latest stable release also gets the `latest` tag.

```sh
docker pull ghcr.io/pentaqilo/azure-sql-proxy:0.0.2
docker run --rm ghcr.io/pentaqilo/azure-sql-proxy:0.0.2 --version
```

To build from source and run locally:

```sh
docker build -t azure-sql-proxy:local .
docker run --rm azure-sql-proxy:local --version
docker run --rm -p 127.0.0.1:11433:11433 \
  --read-only azure-sql-proxy:local \
  example-sql.database.windows.net --address 0.0.0.0 --port 11433 \
  --auto-entra-authn=off
```

This example uses SQL authentication and local TLS. Plaintext mode cannot bind to the container wildcard address. The non-root image contains no shell or Azure CLI. Use a logical FQDN and explicit `--remote-ip` for private endpoints in the container. For Entra use a container-compatible credential source such as managed identity and provide a protected local password file. Only expose the container to trusted networks. Container loopback is separate from the host.

## Development and releases

```sh
go vet ./...
go test -race ./...
```

The JDBC test requires JDK 21 and `JDBC_JAR` pointing to the Microsoft JDBC driver. See [GitHub Actions](.github/workflows/build.yml) for the pinned download and SHA-256 verification. Tests require no Azure credentials.

Pushes and pull requests run native tests on Linux, Windows and macOS. CI uploads checksummed binaries for Linux and macOS on AMD64 and ARM64, Windows on AMD64, and a multi-platform OCI archive for Linux AMD64 and ARM64. Pull request builds do not publish images. Release builds authenticate to GHCR using the workflow token. Pushing a version tag such as `0.0.2` or `v0.1.0` triggers a GitHub Release with GoReleaser, checksums and SBOMs after the builds succeed.

The proxy targets TDS 7.4 and TLS 1.2 with Azure SQL connection policy Proxy. Redirect, MARS, TDS 8 and Strict encryption are unsupported. See [architecture notes](ADR.md).

## License

[MIT](LICENSE)
