# Azure SQL Proxy

```mermaid
flowchart LR
    Client["Local SQL client"] -->|"localhost:11433"| Proxy["Azure SQL Proxy"]
    subgraph Cloud["Azure cloud"]
        Bastion["SSH bastion"] -->|"Same VNet"| DB["Azure SQL<br/>Private Endpoint"]
    end
    Proxy ---|"SOCKS5"| Access["│"]
    Access -->|"Tailscale / VPN / SSH<br/>Optional IP allowlist"| Bastion
    style Access fill:transparent,stroke:none,color:#5396cf,font-size:48px
    style Cloud fill:transparent,stroke:#5396cf,stroke-width:2px,stroke-dasharray:2 4
```

**Prerequisites** — The bastion must reach the SQL private endpoint on TCP 1433. Keep [SOCKS5](#start-socks5) running on `127.0.0.1:1055`.

**1. Sign in with Azure CLI** · Use an account with access to the database.

```sh
az login
```

**2. Start the proxy** · Replace `example-sql` with your server name.

```sh
./azure-sql-proxy example-sql.database.windows.net \
  --private-ip \
  --socks5 127.0.0.1:1055 \
  --credential-source azure-cli \
  --port 11433 \
  --local-tls=off
```

**3. Connect with DBeaver or JDBC** · Replace `example-db` with your database name.

```text
jdbc:sqlserver://127.0.0.1:11433;databaseName=example-db;user=user@example.com;password=;encrypt=false;trustServerCertificate=false;
```

Replace `user@example.com` with **your local proxy login**. By default this is your Azure CLI sign-in email. Copy the exact `username` from the `Local client login` startup message if it differs. In DBeaver, choose **SQL Server Authentication** and leave the password blank.

The proxy checks the local username and connects to Azure SQL using the Entra identity from `az login`. Changing `user=` cannot switch the Azure identity. [MySQL and PostgreSQL use database logins](#mysql-and-postgresql-clients).

Use this example only on a trusted machine. Local traffic is plaintext. The proxy verifies TLS to Azure SQL.

[Downloads](#downloads) · [Cosmos DB](#cosmos-db-for-nosql) · [YAML example](examples/config.yaml) · [Private IP discovery](#how-private-ip-discovery-works) · [Parameters](#parameters)

### Start SOCKS5

If you need a tunnel, replace the SSH user and hostname and keep this terminal open.

```sh
ssh -N -D 127.0.0.1:1055 -o ExitOnForwardFailure=yes user@bastion.example.com
```

## Other connection paths

### Direct Azure SQL connection

Run the proxy on the same machine as your SQL client. The proxy uses its own TLS connection to Azure SQL and can authenticate upstream with Microsoft Entra.

```mermaid
flowchart LR
    Client["SQL client"] -->|"TDS over local TLS by default"| Proxy["azure-sql-proxy on localhost"]
    Proxy -->|"TDS over verified TLS"| SQL["Azure SQL Database"]
```

### Cosmos DB for NoSQL

Use [Gateway mode](https://learn.microsoft.com/en-us/azure/cosmos-db/sdk-connection-modes). The bastion needs TCP 443 to the Cosmos DB private endpoint. Start [SOCKS5](#start-socks5), run `az login` separately and replace `example-account` in both snippets.

```sh
./azure-sql-proxy example-account.documents.azure.com \
  --private-ip \
  --socks5 127.0.0.1:1055 \
  --port 18080
```

**.NET client** · Install `Microsoft.Azure.Cosmos`, `Newtonsoft.Json` and `Azure.Identity`. The client needs [Cosmos DB data access](https://learn.microsoft.com/en-us/azure/cosmos-db/reference-data-plane-security).

```csharp
using System.Net;
using Azure.Identity;
using Microsoft.Azure.Cosmos;

using var client = new CosmosClient(
    "https://example-account.documents.azure.com:443/",
    new AzureCliCredential(),
    new CosmosClientOptions {
        ConnectionMode = ConnectionMode.Gateway,
        WebProxy = new WebProxy("http://127.0.0.1:18080"),
        LimitToEndpoint = true
    });

Console.WriteLine((await client.ReadAccountAsync()).Id);
```

Keep the Azure URL as the SDK endpoint. The loopback URL is an HTTP CONNECT proxy for that exact account on port 443. The SDK handles TLS verification and authentication end to end. Only configure this proxy on the Cosmos client. SQL login and TLS flags are rejected. For containers, the client must share the proxy's loopback network.

- **Scope:** One account endpoint per listener. Direct mode, automatic regional failover and other Cosmos APIs are unsupported. The .NET SDK may probe VM metadata over plain HTTP, which the proxy rejects. Set `COSMOS_DISABLE_IMDS_ACCESS=true` in the local client process to skip that probe.
- **Discovery:** [Private DNS](https://learn.microsoft.com/en-us/azure/cosmos-db/how-to-configure-private-endpoints) uses `privatelink.documents.azure.com`. If the record is missing, discovery checks approved account endpoints and matches the exact FQDN on the NIC's `Sql` configurations. It never picks the first regional IP. Use `--private-endpoint-id` to select an endpoint, or `--remote-ip` to skip Azure discovery.
- **Diagnostics:** Add `doctor` before the account hostname to verify routing and the upstream TLS certificate. The SDK account read above checks data access. See the [YAML example](examples/cosmos.yaml).

### Azure MySQL and PostgreSQL

The proxy recognizes Azure Flexible Server hostnames and forwards each database's native protocol. Configure TLS and credentials in the client. The client's TLS session runs through the proxy to Azure.

```mermaid
flowchart LR
    Client["MySQL or PostgreSQL client"] -->|"Native protocol to localhost"| Proxy["azure-sql-proxy"]
    Proxy -->|"Direct TCP or SOCKS5"| Server["Azure Flexible Server"]
    Client -.->|"End-to-end TLS using the Azure hostname"| Server
```

## Downloads

Download the [latest release](https://github.com/pentaqilo/azure-sql-proxy/releases/latest) in `.zip` format for Windows or `.tar.gz` for macOS and Linux. For macOS, use `darwin_arm64` on Apple silicon and `darwin_amd64` on Intel. Linux builds support AMD64 and ARM64. For Windows, use `windows_amd64`. Verify the archive against `SHA256SUMS` before extracting it. Prebuilt binaries do not require Go.

## Build and run

Azure SQL uses Microsoft Entra authentication by default. Use `--private-ip` for private routing. See the [parameter table](#parameters) for all options.

Install Go matching [go.mod](go.mod). For the example below, install Azure CLI and sign in with an identity that has access **inside the database**. Azure resource management roles alone do not grant SQL access.

```sh
go build -trimpath -o azure-sql-proxy .
az login
./azure-sql-proxy example-sql.database.windows.net \
  --private-ip --port 11433 \
  --credential-source azure-cli
```

Replace the example hostname. Omit `--private-ip` to use normal DNS resolution. Select the database in your SQL client. On Windows build with `go build -o azure-sql-proxy.exe .` and run `.\azure-sql-proxy.exe` from PowerShell. Use one line for the arguments.

### Connect a SQL client with default local TLS

**Local Entra login is passwordless by default on loopback.** Run `az login` separately before using `--credential-source azure-cli`. The proxy never reads stdin for credentials or starts a sign-in flow. It requests a database token for each Entra listener before opening any listener. Missing credentials stop startup with an error. If a later refresh fails, the affected connection fails and the proxy logs the error. A valid token alone does not establish database permissions.

| DBeaver / Microsoft JDBC setting | Value |
|---|---|
| Server | 127.0.0.1 |
| Port | 11433 |
| Database | Your target database |
| Authentication | SQL Server Authentication |
| Username in Entra mode | Your Azure CLI sign-in email, or your configured local username |
| Password in Entra mode | Leave blank unless you configured a local password |
| encrypt | true |
| trustServerCertificate | true for the temporary localhost certificate |

By default, the proxy creates a temporary self-signed certificate in memory. With `trustServerCertificate=true` the local connection is encrypted but the client does not verify the proxy identity. Use this only on a trusted local machine. For a verified connection, supply `--tls-cert` and `--tls-key` with a certificate trusted by your client and set `trustServerCertificate=false`. Existing certificates are only loaded when explicitly configured.

### Local Entra login

```sh
az login
./azure-sql-proxy example-sql.database.windows.net --port 11433 \
  --credential-source azure-cli
```

In DBeaver, choose SQL Server Authentication, enter the email you use with `az login`, and leave the password blank. The same email is the default username in password-protected mode. This works with `--credential-source=azure-cli` and with the default credential chain when an Azure CLI user session is available. If the email exceeds 128 UTF-16 code units, the proxy shortens it at a character boundary. The startup log shows the exact username for each listener under `Local client login`, along with its address and whether to leave the password blank. This may expose your email in logs. Use `--quiet` to suppress startup messages. Use `--local-username` or `AZSQL_PROXY_LOCAL_USERNAME` to choose another login. Without a discoverable user, password-protected mode falls back to `azure` and passwordless mode requires an explicit username. The configured credential source determines the upstream Entra identity.

Passwordless mode requires a numeric loopback bind such as `127.0.0.1` or `::1`. The username is a local login label. Any process that can reach the listener and supply the label can use the configured Entra identity. Use passwordless mode only on a trusted machine and avoid forwarding the listener.

At startup, listeners in the same tenant reuse a successful Azure CLI username lookup. The proxy logs the upstream credential source. To see the effective login and database user for your session, run `SELECT SUSER_SNAME(), USER_NAME()` in your SQL client.

Each Entra listener allows a burst of ten failed local logins per client IP and restores one attempt per second. During throttling, even a correct login may need a retry. Clients sharing a loopback address share this limit. Once 1,024 addresses are active, additional addresses share an overflow limit.

To require a local password, provide `--local-password-file` or set `AZSQL_PROXY_LOCAL_PASSWORD` before startup. The file takes precedence when both are supplied. Explicit `--local-auth=passwordless` rejects configured secrets. Explicit `--local-auth=session` fails if neither secret is supplied. Choose `--local-auth=generated` to persist a generated password. For non-loopback Entra binds you must configure password protection.

### Optional plaintext localhost connection

```sh
./azure-sql-proxy example-sql.database.windows.net --port 11433 --local-tls=off
```

Set `encrypt=false` in the SQL client. No local certificate or TLS handshake is used, even during login. This mode requires a numeric loopback address such as `127.0.0.1` or `::1`. Local credentials, queries and results are exposed to anyone able to capture loopback traffic. Never forward this port. The proxy still validates the Azure SQL certificate and sends the Entra token only over the encrypted upstream connection.

Anyone with the local password can use the configured Azure identity. Use separate password files for separate trust boundaries. Select the database in the SQL client. If the client omits it, the server chooses its default.

## Common setups

```sh
# Default DNS and Entra authentication
./azure-sql-proxy example-sql.database.windows.net

# SQL username and password over a direct connection using public DNS
./azure-sql-proxy example-sql.database.windows.net --private-ip off --auto-entra-authn false

# Check a known private IP without Azure resource discovery
./azure-sql-proxy doctor example-sql.database.windows.net --private-ip --remote-ip 192.168.42.17
```

### How private IP discovery works

For a logical FQDN, `--private-ip` normally works without `--remote-ip`. The proxy resolves each destination once at startup. It keeps the original hostname for Azure SQL TLS verification and LOGIN7. Restart after an address change.

```sh
# Route database traffic through the bastion's SOCKS5 tunnel
./azure-sql-proxy example-sql.database.windows.net --private-ip \
  --socks5 127.0.0.1:1055 --credential-source azure-cli --port 11433
```

The following order applies to an FQDN with `--private-ip` and the default `--dns-mode auto`.

1. **Explicit address.** `--remote-ip` skips discovery. A public address fails the private IP check.
2. **Endpoint selection.** For Azure SQL and Cosmos DB, `--private-endpoint-id` skips DNS and selects an approved endpoint in step 4.
3. **Private DNS.** Azure CLI lists the engine's private zones in the selected subscription and reads the server's A record. One private IPv4 address completes discovery. Multiple zones, multiple addresses, a public address or a permissions error stop startup. Azure SQL and Cosmos DB continue to step 4 if no zone is visible, the A record is empty, or the record lookup returns exit code 3.
4. **Private Endpoint.** The proxy finds the SQL server or Cosmos DB account by name, lists its approved Private Endpoint connections, and reads the selected endpoint's network interface. It requires one matching endpoint, one interface and one matching private IPv4 address in the resource subscription. For multiple endpoints, choose one with `--private-endpoint-id`.
5. **Connection.** The proxy dials the validated address directly or sends it to SOCKS5. The SOCKS5 flag routes database traffic only. Azure CLI discovery and Entra token acquisition run locally. Failed private discovery never retries with a public destination.

| Input or option | Effect |
|---|---|
| `subscription:resource-group:server` | Azure SQL only. Reads the named server directly. For private discovery, skips DNS and restricts endpoint and NIC reads to the given group. |
| `--subscription` | Selects the Azure CLI subscription and overrides the subscription in the shortcut. |
| `--dns-mode local` with an FQDN | Uses the system resolver's first address and checks it against `--private-ip` when enabled. |
| `--dns-mode arm` | Forces Azure discovery even without `--private-ip`. An explicit IP still takes precedence. |
| `--dns-mode proxy` | Requires SOCKS5. With `--private-ip`, the proxy still resolves and validates the address before SOCKS CONNECT. |
| MySQL or PostgreSQL FQDN | Azure discovery uses the engine's private DNS zone only. For missing records, use local DNS or an explicit private IP. |

Azure discovery needs a signed-in Azure CLI with read permissions. FQDN lookup can list zones and SQL servers across the selected subscription. For a known address, use `--private-ip --remote-ip 192.168.42.17` with the FQDN to skip those reads.

`doctor` checks transport and TLS. In Entra mode it tries to log in to the server default database. This can fail for a user with access only to a specific database. Test that database directly with your SQL client.

### MySQL and PostgreSQL clients

Start the proxy, then connect your client to its local port. **Use your database login.** The proxy forwards the native connection unchanged, so the database checks your credentials.

| Engine | Username in the client | Password in the client |
|---|---|---|
| MySQL | MySQL account name or provisioned Entra alias | Account password or a [MySQL Entra access token](https://learn.microsoft.com/en-us/azure/mysql/security/security-how-to-entra) |
| PostgreSQL | PostgreSQL role name, including the exact mapped Entra user or group role when applicable | Role password or a [PostgreSQL Entra access token](https://learn.microsoft.com/azure/postgresql/flexible-server/security-entra-configure) |

The local-port workflow is similar to Google Cloud SQL Auth Proxy. Google also offers automatic IAM login for [MySQL](https://docs.cloud.google.com/sql/docs/mysql/iam-authentication) and [PostgreSQL](https://docs.cloud.google.com/sql/docs/postgres/iam-authentication). This proxy has no equivalent to `--auto-iam-authn` for these engines. Running `az login` alone does not enable a blank password. For Entra authentication, configure the client to obtain a token or supply a fresh token as the password over verified TLS.

Replace `example` in the client commands below with your database name and login as appropriate. Start the matching proxy in a separate terminal.

```sh
./azure-sql-proxy example-mysql.mysql.database.azure.com --port 13306
./azure-sql-proxy example-postgres.postgres.database.azure.com --port 15432
```

The default local and remote ports are 3306 for MySQL and 5432 for PostgreSQL. Azure SQL defaults to 1433. For Private Link, add `--private-ip`. For VNet integration with custom DNS, use `--dns-mode local --private-ip` or supply `--remote-ip`. MySQL and PostgreSQL require a logical FQDN. The `subscription:resource-group:server` shortcut applies to Azure SQL.

For PostgreSQL, `hostaddr` chooses the local dial address while `host` supplies the Azure certificate name.

```sh
psql "host=example-postgres.postgres.database.azure.com hostaddr=127.0.0.1 port=15432 dbname=example user=example sslmode=verify-full sslrootcert=/path/to/azure-root.pem"
```

For MySQL, use a driver that supports a separate TLS name and dial address, or map the logical Azure hostname to loopback in the client's hosts file. With a hosts mapping, supply `--remote-ip`, `--private-ip` with Azure Private DNS discovery, or a SOCKS5 server that resolves the original hostname when starting the proxy. This keeps the upstream connection from resolving back to the local listener.

```sh
mysql --protocol=TCP --host=example-mysql.mysql.database.azure.com \
  --port=13306 --user=example --password \
  --ssl-mode=VERIFY_IDENTITY --ssl-ca=/path/to/azure-root.pem
```

The native client manages authentication, including Entra tokens where supported. See the [PostgreSQL connection parameters](https://www.postgresql.org/docs/current/libpq-connect.html), [MySQL TLS connection options](https://dev.mysql.com/doc/refman/8.0/en/connection-options.html) and [Azure Private Link DNS zones](https://learn.microsoft.com/en-us/azure/private-link/private-endpoint-dns). The proxy's Entra, local password and local TLS options apply to Azure SQL only. In native mode `doctor` checks TCP reachability and local port availability. Use the native client to check certificate validation and database access.

### Username limits

| Engine | Username limit | Username to enter |
|---|---|---|
| Azure SQL through the Entra proxy | 128 Unicode characters in LOGIN7. The proxy uses a conservative limit of 128 UTF-16 code units. | Your Azure CLI email or explicit local alias. The proxy uses the configured token for upstream login. |
| Azure Database for MySQL | 32 characters for standard MySQL account names. MySQL enforces this limit in clients and servers. | The account configured on the server for your authentication method. |
| Azure Database for PostgreSQL | 63 bytes for role names with the standard PostgreSQL identifier limit. | The exact PostgreSQL role configured for you or your Entra group. |

For MySQL and PostgreSQL, the proxy forwards the native login unchanged. If a database username is too long, use an account or Entra role alias provisioned on the server. An arbitrary shortened email may identify a different account. See [TDS LOGIN7](https://learn.microsoft.com/en-us/openspecs/windows_protocols/MS-TDS/773a62b6-ee89-4c02-9e5e-344882630aac), [MySQL account name limits](https://dev.mysql.com/doc/refman/8.0/en/user-names.html), and [PostgreSQL identifier limits](https://www.postgresql.org/docs/current/sql-syntax-lexical.html).

## Parameters

Pass one or more server names as positional arguments. Use `--help` to print the CLI reference. Boolean flags accept `on`, `off`, `true` and `false`. A bare flag enables the option. For example, `--private-ip`, `--private-ip=on` and `--private-ip true` are equivalent. Use `--private-ip off` to override a configuration file.

An `unset` default means the proxy has no explicit value for that option. The port defaults in the table are for Azure SQL. MySQL uses 3306 and PostgreSQL uses 5432. Cosmos DB listens on 18080 and connects to 443.

| Parameter | Description | Default value |
|---|---|---|
| `--address` | Local listener address. Cosmos DB requires loopback. | `127.0.0.1` |
| `--auto-entra-authn` | Authenticate upstream with Entra. Disable to pass through SQL credentials. | `true` |
| `--config-file` | Path to a YAML, JSON or TOML configuration file. | `unset` |
| `--connect-timeout` | Time allowed for connection setup and login. Must be positive. | `15s` |
| `--credential-source` | Azure Identity credential source for Entra authentication. | `default` |
| `--debug-logs` | Include diagnostic logs. | `false` |
| `--dns-mode` | Resolution policy: auto, arm, local or proxy. | `auto` |
| `--health-check` | Serve /startup, /readiness and /liveness over HTTP. | `false` |
| `--http-address` | Bind address for the optional HTTP endpoints. | `127.0.0.1` |
| `--http-port` | Port shared by health checks and metrics. | `9090` |
| `--idle-timeout` | Close inactive sessions after this duration. Zero disables the timeout. | `0s` |
| `--local-auth` | Entra login on trusted loopback. A configured password file or environment secret enables protection automatically. Explicit modes are passwordless, session, file and generated. | `passwordless` |
| `--local-password-file` | Read the local Entra proxy password from this file. Required in file mode. | `unset` |
| `--local-username` | Override the local Entra login. Defaults to the Azure CLI user email when available. Password-protected mode falls back to azure. | `unset` |
| `--local-tls` | Encrypt client connections. Off is allowed only on loopback. Azure TLS is always verified. | `true` |
| `--max-connections` | Maximum simultaneous connections per listener. | `100` |
| `--max-sigterm-delay` | Maximum wait for sessions to finish after shutdown starts. | `30s` |
| `--port` | First local listener port. Additional servers use consecutive ports. | `1433` |
| `--private-endpoint-id` | Select an approved Azure SQL or Cosmos DB endpoint by resource ID, bypassing DNS with --private-ip. | `unset` |
| `--private-ip` | Automatically discover the private destination unless `--remote-ip` is set. Reject public IPs. | `false` |
| `--prometheus` | Serve Prometheus metrics at /metrics. | `false` |
| `--quiet` | Log only errors. Takes precedence over debug logging. | `false` |
| `--remote-ip` | Optional IP override. With a FQDN, skip discovery and keep the hostname for TLS. | `unset` |
| `--remote-port` | Destination port. Cosmos DB requires 443. | `1433` |
| `--run-connection-test` | Check upstream connectivity before listening. In Entra mode also try login. | `false` |
| `--socks5-password-file` | Path to the SOCKS5 password file. | `unset` |
| `--socks5-username` | SOCKS5 username. Requires a password file. | `unset` |
| `--socks5` | SOCKS5 host:port for database traffic. Omit for a direct connection. | `unset` |
| `--status-api` | Serve read-only JSON status at `GET /v1/status` on loopback. | `false` |
| `--structured-logs` | Write JSON logs to stderr. | `false` |
| `--subscription` | Override the Azure CLI subscription for resource or private DNS lookups. | `unset` |
| `--tenant-id` | Tenant ID for credential sources that support tenant selection. | `unset` |
| `--tls-cert` | Local TLS certificate chain in PEM format. Supply with --tls-key. | `unset` |
| `--tls-key` | Local TLS private key in PEM format. Supply with --tls-cert. | `unset` |
| `--version` | Print the version and exit. | `false` |

### Usage notes

By default, `auto` passes the FQDN to the configured SOCKS5 proxy or uses direct DNS. `local` uses the system resolver for FQDNs. `arm` forces Azure discovery. `proxy` requires SOCKS5. With `--private-ip`, the proxy checks the destination IP before connecting through SOCKS5. An explicit `--remote-ip` takes precedence for FQDNs.

Credential sources are `default` (Azure Identity credential chain), `azure-cli`, `environment`, `managed-identity`, and `workload-identity`. Choose `azure-cli` to use the account from `az login` explicitly. Interactive and device-code sources are rejected at startup. In Entra mode, local password files must be private. For a persistent local CA, explicitly run `cert init`, supply its server.pem and server.key with the TLS flags, and trust its ca.pem in your client. The optional `cert status`, `cert export` and `cert rotate` commands only manage this persistent CA.

Use Go durations such as `500ms`, `30s` or `2m`. Multiple positional servers use consecutive ports. To pin one port, quote the argument, for example `'example-sql.database.windows.net?port=11433'`.

HTTP endpoints are disabled by default. Enable `--status-api=on` to see listener addresses, database engines and aggregate connection counts at `http://127.0.0.1:9090/v1/status`. Health checks report process status, not database access. Logging, HTTP and shutdown settings apply to the process and use the first instance's effective settings.

### Configuration files and environment variables

Copy [examples/config.yaml](examples/config.yaml) to a private location and use `--config-file path/to/config.yaml`. YAML, JSON and TOML are accepted. Use `server` or `instance-connection-name` for the target. For multiple listeners, supply an `instances` array. Use the parameter names without leading dashes as configuration keys.

Precedence from highest to lowest is CLI, environment, instance settings, global settings and defaults. Prefix flag names with `AZSQL_PROXY_`, uppercase them and replace hyphens with underscores. For example, `AZSQL_PROXY_PRIVATE_IP=off` allows public routing. Files accept native booleans or quoted strings like `"off"`. The version command is CLI-only. Persistent modes use the user configuration directory under `azure-sql-proxy`. Set `AZSQL_PROXY_HOME` to override it.

## Docker

Release images for Linux AMD64 and ARM64 are published to GitHub Container Registry. Use a fixed version for reproducible deployments. The latest stable release also gets the `latest` tag.

```sh
docker pull ghcr.io/pentaqilo/azure-sql-proxy:0.4.0
docker run --rm ghcr.io/pentaqilo/azure-sql-proxy:0.4.0 --version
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

This example uses SQL authentication and local TLS. Plaintext mode cannot bind to the container wildcard address. The non-root image contains no shell or Azure CLI. Use a logical FQDN and explicit `--remote-ip` for private endpoints in the container. For Entra use a container-compatible credential source such as managed identity. Set `--local-username` for passwordless use inside the container on loopback. To publish a port with `--address 0.0.0.0`, mount a protected password file and supply `--local-password-file`. Only expose the container to trusted networks. Container loopback is separate from the host.

## Development

The root `main.go` passes the build version to `internal/cli`. See [repository structure](ADR.md#repository-structure) for package boundaries and test responsibilities.

```sh
go vet ./...
go test -race ./...
```

The JDBC test requires JDK 21 and `JDBC_JAR` pointing to the Microsoft JDBC driver. See [GitHub Actions](.github/workflows/build.yml) for the pinned download and SHA-256 verification. The default suite runs without Azure credentials.

To test the Microsoft Cosmos DB .NET SDK through a local SOCKS5 fixture and simulated HTTPS server, use .NET 8 and run the following commands. The test uses synthetic credentials and pins the fixture certificate.

```sh
dotnet build tests/cosmos --artifacts-path "$PWD/.cache/cosmos"
COSMOS_TEST_DLL="$PWD/.cache/cosmos/bin/CosmosSmoke/debug/CosmosSmoke.dll" \
  go test -count=1 -v -run '^TestCosmosGateway$' ./internal/proxy
```

To test a live Azure SQL server, use an account with access to the default database and a direct network route to port 1433. This opt-in test verifies TLS and performs an Entra login through the default credential chain. It runs no SQL statements.

```sh
AZSQL_TEST_SERVER=example-sql.database.windows.net go test -count=1 -v -run '^TestLiveAzureSQL$' ./internal/proxy
```

Azure SQL mode targets TDS 7.4 and TLS 1.2 with Azure SQL connection policy Proxy. Redirect, MARS, TDS 8 and Strict encryption are unsupported. See [architecture notes](ADR.md).

## License

[MIT](LICENSE)
